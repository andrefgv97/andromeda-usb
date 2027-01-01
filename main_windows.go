package main

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"andromeda.usb/internal/release"
	"andromeda.usb/internal/usb"
	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed ui/* licenses/*
var assets embed.FS
var shell = windows.NewLazySystemDLL("shell32.dll")
var user32 = windows.NewLazySystemDLL("user32.dll")

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func box(text string, flags uint32) int32 {
	answer, _ := windows.MessageBox(0, wide(text), wide("Andromeda USB"), flags)
	return answer
}
func fixedPath(name string) bool {
	root := filepath.VolumeName(name)
	return filepath.IsAbs(name) && len(root) == 2 && !strings.ContainsRune(name, 0) && windows.GetDriveType(wide(root+`\`)) == windows.DRIVE_FIXED
}

func chooseDir(owner windows.HWND) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != windows.Errno(1) {
		return "", err
	}
	defer windows.CoUninitialize()
	type browseInfo struct {
		Owner           windows.HWND
		Root            uintptr
		Name, Title     *uint16
		Flags           uint32
		Callback, Param uintptr
		Icon            int32
	}
	var display [windows.MAX_PATH]uint16
	info := browseInfo{Owner: owner, Name: &display[0], Title: wide("Elige una carpeta para la ISO en un disco local"), Flags: 0x1 | 0x10 | 0x40}
	item, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&info)))
	if item == 0 {
		return "", nil
	}
	defer windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree").Call(item)
	var dst [windows.MAX_PATH]uint16
	ok, _, _ := shell.NewProc("SHGetPathFromIDListW").Call(item, uintptr(unsafe.Pointer(&dst[0])))
	path := windows.UTF16ToString(dst[:])
	if ok == 0 || !fixedPath(path) {
		return "", errors.New("elige una carpeta del disco interno de tu PC")
	}
	return path, nil
}

func download(ctx context.Context, m release.Manifest, dir string, cb func(string, int64, int64)) (string, error) {
	if !fixedPath(dir) {
		return "", errors.New("elige una carpeta en el disco interno del PC")
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(wide(dir), &free, nil, nil); err == nil {
		bytes := m.Size
		if st, e := os.Lstat(filepath.Join(dir, m.File)); e == nil && st.Mode().IsRegular() {
			bytes = 0
		} else if st, e := os.Lstat(filepath.Join(dir, ".andromeda-"+m.SHA256+".partial")); e == nil && st.Mode().IsRegular() {
			bytes -= st.Size()
		}
		if bytes > 0 && free < uint64(bytes) {
			return "", fmt.Errorf("espacio insuficiente. Necesitas %.2f GiB libres para completar la descarga", float64(bytes)/(1<<30))
		}
	}
	return release.Download(ctx, m, dir, cb)
}

func content(path string) string {
	data, err := assets.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return string(data)
}
func document(token string) string {
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(content(s))) }
	return strings.NewReplacer("@@TOKEN@@", token, "@@GALAXY@@", encode("ui/galaxy.jpg"), "@@LOGO@@", encode("ui/logo.svg"),
		"@@CSS@@", content("ui/styles.css"), "@@JS@@", content("ui/main.js")).Replace(content("ui/index.html"))
}
func notices() string {
	names, _ := assets.ReadDir("licenses")
	var all strings.Builder
	for _, n := range names {
		fmt.Fprintf(&all, "%s\n\n%s\n\n", n.Name(), content("licenses/"+n.Name()))
	}
	return all.String()
}

// Guard the normal close button while the writer owns the USB. Notifications
// trigger a real device scan, without selecting a newly inserted drive.
func monitor(owner windows.HWND, a *app) error {
	dll := windows.NewLazySystemDLL("comctl32.dll")
	def := dll.NewProc("DefSubclassProc")
	proc := windows.NewCallback(func(hwnd, msg, w, l, id, data uintptr) uintptr {
		if msg == 0x0010 && a.snapshot().writing() {
			windows.MessageBox(owner, wide("Espera a que termine la grabación y la verificación de la USB."), wide("Andromeda USB"), windows.MB_ICONINFORMATION)
			return 0
		}
		if msg == 0x0219 && (w == 0x8000 || w == 0x8004 || w == 7) {
			time.AfterFunc(700*time.Millisecond, func() { _ = a.action("refresh", "") })
		}
		result, _, _ := def.Call(hwnd, msg, w, l)
		return result
	})
	ok, _, _ := dll.NewProc("SetWindowSubclass").Call(uintptr(owner), proc, 1, 0)
	if ok == 0 {
		return errors.New("no se pudo proteger la ventana durante la grabación")
	}
	return nil
}

func dimensions() (uint, uint, int, int) {
	metrics := user32.NewProc("GetSystemMetrics")
	sw, _, _ := metrics.Call(0)
	sh, _, _ := metrics.Call(1)
	dpi, _, _ := user32.NewProc("GetDpiForSystem").Call()
	if dpi < 96 || dpi > 640 {
		dpi = 96
	}
	px := func(n int) int { return n * int(dpi) / 96 }
	w, h := min(px(880), int(sw)-32), min(px(748), int(sh)-px(72))
	return uint(w), uint(h), min(px(570), w), min(px(492), h)
}

func desktop() error {
	mutex, err := windows.CreateMutex(nil, false, wide(`Local\AndromedaUSB-v1`))
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return errors.New("Andromeda USB ya está abierta. Vuelve a su ventana para continuar")
	}
	if err != nil {
		return err
	}
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		if box("Se necesita Microsoft Edge WebView2. ¿Quieres abrir la página oficial de Microsoft para instalarlo?", windows.MB_YESNO|windows.MB_ICONINFORMATION) == 6 {
			return windows.ShellExecute(0, wide("open"), wide("https://developer.microsoft.com/microsoft-edge/webview2/"), nil, nil, 1)
		}
		return nil
	}
	data, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return err
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0)
	if err != nil || !fixedPath(dir) {
		dir = filepath.Join(data, "Andromeda USB", "ISO")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	w, h, minW, minH := dimensions()
	browser := webview.NewWithOptions(webview.WebViewOptions{DataPath: filepath.Join(data, "Andromeda USB", "WebView2"), AutoFocus: true,
		WindowOptions: webview.WindowOptions{Title: "Andromeda USB", Width: w, Height: h, IconId: 1, Center: true}})
	if browser == nil {
		return errors.New("no se pudo abrir la interfaz. Comprueba la instalación de Microsoft Edge WebView2")
	}
	defer browser.Destroy()
	browser.SetSize(minW, minH, webview.HintMin)
	hwnd := windows.HWND(uintptr(browser.Window()))
	a := &app{v: view{Dir: dir}, os: platform{
		latest: release.Latest, download: download, list: usb.List,
		folder: func() (string, error) { return chooseDir(hwnd) },
		open: func(path string) error {
			return windows.ShellExecute(windows.Handle(hwnd), wide("open"), wide(path), nil, nil, 1)
		},
		write: func(j job, cb func(string, int64, int64)) error { return launchWriter(hwnd, j, cb) },
	}}
	if err := monitor(hwnd, a); err != nil {
		return err
	}
	// Bindings in WebView2 can exist across navigations. Only this in-memory
	// document knows the ephemeral capability. Never accept a path or URL from JS.
	token := nonce()
	if err := browser.Bind("andromeda", func(key, cmd, arg string) (any, error) {
		if key != token {
			return nil, errors.New("sesión no válida")
		}
		if cmd == "state" {
			return a.snapshot(), nil
		}
		if cmd == "notices" {
			return notices(), nil
		}
		if err := a.action(cmd, arg); err != nil {
			return nil, err
		}
		return a.snapshot(), nil
	}); err != nil {
		return err
	}
	_ = a.action("latest", "")
	_ = a.action("refresh", "")
	browser.SetHtml(document(token))
	browser.Run()
	_ = a.action("cancel", "")
	return nil
}

func main() {
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		box(err.Error(), windows.MB_ICONERROR)
		return
	}
	var err error
	if len(os.Args) == 3 && os.Args[1] == "--grabar" {
		err = worker(os.Args[2])
	} else if len(os.Args) == 1 {
		err = desktop()
	} else {
		err = errors.New("abre la aplicación sin argumentos")
	}
	if err != nil {
		box(err.Error(), windows.MB_ICONERROR)
	}
}
