package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"andromeda.usb/internal/usb"
	"golang.org/x/sys/windows"
)

// Only the writer runs with administrator rights. The UI remains an ordinary
// user process. A local one-time pipe is paired with the process returned by
// ShellExecuteEx, and the writer verifies its peer independently.
const pipePrefix = `\\.\pipe\AndromedaUSB-`

type notice struct {
	update
	Error string
}

func nonce() string {
	var b [24]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type shellInfo struct {
	Size, Mask              uint32
	Owner                   windows.HWND
	Verb, File, Params, Dir *uint16
	Show                    int32
	Instance                windows.Handle
	IDList                  uintptr
	Class                   *uint16
	ClassKey                windows.Handle
	Hotkey                  uint32
	Icon, Process           windows.Handle
}

func elevate(owner windows.HWND, token string) (windows.Handle, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	s := shellInfo{Mask: 0x40 | 0x100 | 0x400, Owner: owner, Verb: wide("runas"), File: wide(exe),
		Params: wide("--grabar " + token), Dir: wide(filepath.Dir(exe)), Show: 1}
	s.Size = uint32(unsafe.Sizeof(s))
	r, _, e := shell.NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 || s.Process == 0 {
		if errors.Is(e, windows.ERROR_CANCELLED) {
			return 0, errCancel
		}
		return 0, fmt.Errorf("Windows no pudo iniciar el asistente de grabación: %w", e)
	}
	return s.Process, nil
}

func launchWriter(owner windows.HWND, j job, progress func(string, int64, int64)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == windows.Errno(1) {
		defer windows.CoUninitialize()
	}
	token := nonce()
	h, err := windows.CreateNamedPipe(wide(pipePrefix+token), windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_NOWAIT|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 65536, 65536, 0, nil)
	if err != nil {
		return err
	}
	conn := os.NewFile(uintptr(h), "AndromedaUSB")
	defer conn.Close()
	child, err := elevate(owner, token)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(child)
	pid, err := windows.GetProcessId(child)
	if err != nil {
		return err
	}
	limit := time.Now().Add(25 * time.Second)
	for {
		err = windows.ConnectNamedPipe(h, nil)
		// With PIPE_NOWAIT, a successful first call can also mean "listening".
		var peer uint32
		if windows.GetNamedPipeClientProcessId(h, &peer) == nil && peer != 0 {
			if peer != pid {
				return errors.New("no se pudo identificar al asistente de grabación")
			}
			break
		}
		if err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) && !errors.Is(err, windows.ERROR_PIPE_LISTENING) {
			return fmt.Errorf("falló la conexión con el asistente: %w", err)
		}
		state, waitErr := windows.WaitForSingleObject(child, 40)
		if waitErr != nil || state == windows.WAIT_OBJECT_0 || time.Now().After(limit) {
			return errors.New("no se pudo conectar con el asistente de grabación. Usa una cuenta de administrador de este PC")
		}
	}
	mode := uint32(windows.PIPE_WAIT)
	if err := windows.SetNamedPipeHandleState(h, &mode, nil, nil); err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(j); err != nil {
		return err
	}
	dec := json.NewDecoder(conn)
	for {
		var msg notice
		if err := dec.Decode(&msg); err != nil {
			return errors.New("se perdió la comunicación con el asistente. No uses la memoria hasta que se verifique la grabación")
		}
		switch msg.Phase {
		case "complete":
			return nil
		case "cancelled":
			return errCancel
		case "error":
			return errors.New(msg.Error)
		case "confirm", "check", "write", "verify":
			progress(msg.Phase, msg.Done, msg.Total)
		}
	}
}

func sameExecutable(h windows.Handle) bool {
	var pid uint32
	if windows.GetNamedPipeServerProcessId(h, &pid) != nil {
		return false
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(p)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(p, 0, &b[0], &n) != nil {
		return false
	}
	self, err := os.Executable()
	return err == nil && strings.EqualFold(self, windows.UTF16ToString(b[:n]))
}

func validJob(j job) bool {
	return regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(j.ID) &&
		regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(j.Hash) &&
		regexp.MustCompile(`^andromeda-linux-[0-9]+(\.[0-9]+){1,3}-x86_64\.iso$`).MatchString(filepath.Base(j.Path)) &&
		filepath.Clean(j.Path) == j.Path && fixedPath(j.Path) && j.Size > 0 && j.Size <= 128<<30 && j.Size%512 == 0
}

func worker(token string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if !regexp.MustCompile(`^[a-f0-9]{48}$`).MatchString(token) || !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("se requieren permisos de administrador para grabar")
	}
	h, err := windows.CreateFile(wide(pipePrefix+token), windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return err
	}
	conn := os.NewFile(uintptr(h), "AndromedaUSB")
	defer conn.Close()
	if !sameExecutable(h) {
		return errors.New("no se pudo verificar el origen de la solicitud")
	}
	var j job
	if err := json.NewDecoder(io.LimitReader(conn, 65536)).Decode(&j); err != nil || !validJob(j) {
		return errors.New("solicitud de grabación no válida")
	}
	enc := json.NewEncoder(conn)
	finish := func(phase string, err error) error {
		msg := notice{update: update{Phase: phase}}
		if err != nil {
			msg.Error = err.Error()
		}
		if e := enc.Encode(msg); e != nil {
			if err != nil {
				return err
			}
			if phase == "complete" {
				box("La memoria USB se grabó y se verificó correctamente.", windows.MB_ICONINFORMATION)
			}
		}
		return nil
	}
	ds, err := usb.List()
	if err != nil {
		return finish("error", err)
	}
	dev, err := findDevice(ds, j.ID, j.Size)
	if err != nil {
		return finish("error", err)
	}
	if err := enc.Encode(notice{update: update{Phase: "confirm"}}); err != nil {
		return err
	}
	letters := dev.Letters
	if letters == "" {
		letters = "sin letra de unidad"
	}
	question := fmt.Sprintf("¿Borrar todo el contenido de esta memoria USB?\n\nDisco %d  ·  %s  ·  %.1f GB\n%s\nIdentificador: %s\n\nSe grabará %s.\nComprueba el modelo y el tamaño. Esta acción no se puede deshacer.", dev.Number, letters, float64(dev.Size)/1e9, dev.Name, strings.ToUpper(dev.ID[:8]), filepath.Base(j.Path))
	if box(question, windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONWARNING|windows.MB_SETFOREGROUND) != 6 {
		return finish("cancelled", nil)
	}
	if !sameExecutable(h) {
		return errors.New("la aplicación principal se cerró. Se canceló la grabación")
	}
	if err := enc.Encode(notice{update: update{Phase: "check", Total: j.Size}}); err != nil {
		return err
	}
	// Keep the PC awake while writing. A closed UI cannot interrupt a raw write.
	awake := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	awake.Call(0x80000001)
	defer awake.Call(0x80000000)
	var last time.Time
	err = usb.Write(dev, j.Path, j.Size, j.Hash, func(phase string, n, total int64) {
		if n == 0 || n == total || time.Since(last) > 150*time.Millisecond {
			_ = enc.Encode(notice{update: update{phase, n, total}})
			last = time.Now()
		}
	})
	if err != nil {
		return finish("error", err)
	}
	return finish("complete", nil)
}
