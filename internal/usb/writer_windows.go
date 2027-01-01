package usb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

type physical struct {
	h              windows.Handle
	size, capacity int64
}

func (d physical) Read(b []byte) (int, error) {
	n, err := windows.Read(d.h, b)
	if err == nil && n != len(b) {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}
func (d physical) Write(b []byte) (int, error)               { return windows.Write(d.h, b) }
func (d physical) Seek(pos int64, origin int) (int64, error) { return windows.Seek(d.h, pos, origin) }
func (d physical) Sync() error {
	if err := windows.FlushFileBuffers(d.h); err != nil {
		return err
	}
	if err := invalidateOldGPT(d, d.size, d.capacity); err != nil {
		return err
	}
	return windows.FlushFileBuffers(d.h)
}

var volumeName = regexp.MustCompile(`(?i)^\\\\\?\\Volume\{[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\}`)

// Work from handles to avoid comparing path prefixes across junctions or
// mount points. An unresolved, remote or spanned source is never accepted.
func protect(h windows.Handle, number int) error {
	b := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &b[0], uint32(len(b)), 1) // VOLUME_NAME_GUID
	if err != nil || n >= uint32(len(b)) {
		return errors.New("no se pudo identificar el disco de origen")
	}
	path := volumeName.FindString(windows.UTF16ToString(b[:n]))
	if path == "" {
		return errors.New("el archivo debe estar en un disco local")
	}
	vol, err := open(path, 0, shareRW, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(vol)
	disk, err := volumeNumber(vol)
	if err != nil {
		return err
	}
	if disk == number {
		return errors.New("la USB contiene el sistema, la aplicación o la ISO. Usa otro disco para esos archivos")
	}
	return nil
}

func protectPath(path string, number int) error {
	h, err := open(path, 0, shareRW|windows.FILE_SHARE_DELETE, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return protect(h, number)
}

// The storage provider additionally protects boot/EFI disks which do not
// contain the Windows folder. Only two numeric values from the physical
// device are formatted here. No path, model name or label reaches the shell.
const guardScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$WarningPreference = 'SilentlyContinue'
$d = @(Get-Disk -Number %d -ErrorAction Stop)
if ($d.Count -ne 1) { exit 2 }
$d = $d[0]
if (([string]$d.BusType) -notin @('USB','7') -or $d.Size -ne %d -or $d.IsBoot -ne $false -or
    $d.IsSystem -ne $false -or $d.IsOffline -ne $false -or $d.IsReadOnly -ne $false -or
    $d.BootFromDisk -eq $true -or $d.IsClustered -eq $true -or $null -eq $d.NumberOfPartitions) { exit 3 }
if ($d.NumberOfPartitions -gt 0) {
    $parts = @(Get-Partition -DiskNumber $d.Number -ErrorAction Stop)
    if ($parts.Count -ne $d.NumberOfPartitions) { exit 4 }
    foreach ($p in $parts) {
        if ($p.IsBoot -or $p.IsSystem -or $p.IsReadOnly -or $p.IsOffline) { exit 5 }
        $found = $false
        foreach ($path in $p.AccessPaths) {
            if ($path -and $path.StartsWith('\\?\Volume{')) {
                $found = $true
                $path
            }
        }
        if (-not $found -and $p.AccessPaths.Count -gt 0) { exit 6 }
    }
}
'OK'
`

func permittedVolumes(dev Device) (map[string]bool, error) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	shell := filepath.Join(sys, "WindowsPowerShell", "v1.0")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	script := fmt.Sprintf(guardScript, dev.Number, dev.Size)
	cmd := exec.CommandContext(ctx, filepath.Join(shell, "powershell.exe"), "-NoLogo", "-NonInteractive", "-NoProfile", "-Command", script)
	cmd.Dir = sys
	cmd.Env = append(os.Environ(), "PSModulePath="+filepath.Join(shell, "Modules"))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	data, err := cmd.Output()
	if err != nil {
		return nil, errors.New("Windows no pudo confirmar que la USB sea segura para borrar. Comprueba que no sea de sistema, esté bloqueada o tenga protección de escritura")
	}
	rows := strings.Fields(string(data))
	if len(rows) == 0 || rows[len(rows)-1] != "OK" {
		return nil, errChanged
	}
	volumes := make(map[string]bool)
	for _, row := range rows[:len(rows)-1] {
		name := volumeName.FindString(row)
		if name == "" || row != name+`\` {
			return nil, errChanged
		}
		volumes[strings.ToLower(name)] = true
	}
	return volumes, nil
}

// Include unlettered volumes even if their GUID was not returned by the
// Storage provider. Recheck each on the actual handle used for locking.
func allVolumes(dev Device) ([]string, error) {
	names, err := permittedVolumes(dev)
	if err != nil {
		return nil, err
	}
	buf := make([]uint16, 1024)
	it, err := windows.FindFirstVolume(&buf[0], uint32(len(buf)))
	if err != nil {
		return nil, err
	}
	defer windows.FindVolumeClose(it)
	for {
		path := strings.TrimSuffix(windows.UTF16ToString(buf), `\`)
		if h, e := open(path, 0, shareRW, 0); e == nil {
			n, e := volumeNumber(h)
			windows.CloseHandle(h)
			if e == nil && n == dev.Number {
				names[strings.ToLower(path)] = true
			}
		}
		err = windows.FindNextVolume(it, &buf[0], uint32(len(buf)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(names) == 0 && dev.Letters != "" {
		return nil, errChanged
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	slices.Sort(result)
	return result, nil
}

func lock(h windows.Handle, number int) error {
	got, err := volumeNumber(h)
	if err != nil || got != number {
		return errChanged
	}
	// Fail closed on busy volumes. Never force a dismount or kill processes.
	if _, err := control(h, lockVolume, nil, 0); err != nil {
		return err
	}
	return nil
}

func Write(dev Device, isoPath string, size int64, sha256Hex string, progress func(phase string, done, total int64)) error {
	if dev.Number < 0 || dev.ID == "" || dev.Size < minBytes || dev.Size < size {
		return errors.New("elige una memoria USB de al menos 16 GB con espacio para la ISO")
	}
	if !filepath.IsAbs(isoPath) || len(filepath.VolumeName(isoPath)) != 2 || !strings.EqualFold(filepath.Ext(isoPath), ".iso") {
		return errors.New("la ISO debe estar en un disco local")
	}
	src, err := open(isoPath, windows.GENERIC_READ, windows.FILE_SHARE_READ, windows.FILE_FLAG_SEQUENTIAL_SCAN)
	if err != nil {
		return fmt.Errorf("no se pudo abrir la ISO para su lectura exclusiva: %w", err)
	}
	source := os.NewFile(uintptr(src), isoPath)
	defer source.Close()
	st, err := source.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return errors.New("el tamaño de la ISO cambió")
	}
	if err := protect(src, dev.Number); err != nil {
		return fmt.Errorf("origen de la ISO: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	winDir, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	for _, path := range []string{exe, winDir} {
		if err := protectPath(path, dev.Number); err != nil {
			return fmt.Errorf("protección del sistema: %w", err)
		}
	}
	var handles []windows.Handle
	var started bool
	defer func() {
		// Closing a volume handle releases FSCTL_LOCK_VOLUME even on failure.
		for i := len(handles) - 1; i >= 0; i-- {
			if i == 0 && started {
				_, _ = control(handles[0], diskUpdate, nil, 0)
			}
			windows.CloseHandle(handles[i])
		}
	}()
	return image(source, size, sha256Hex, progress, func() (rawDisk, error) {
		// Resolve and hold the disk ONCE. Revalidate using this same handle
		// before doing anything to a volume, and again just before writing.
		disk, e := open(diskPath(dev.Number), windows.GENERIC_READ|windows.GENERIC_WRITE, shareRW, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH)
		if e != nil {
			return nil, fmt.Errorf("no se pudo abrir la memoria USB: %w", e)
		}
		handles = append(handles, disk)
		match := func() bool {
			current, e := inspect(disk, dev.Number, dev.Letters)
			return e == nil && current == dev
		}
		if !match() {
			return nil, errChanged
		}
		if _, e = control(disk, diskWritable, nil, 0); e != nil {
			return nil, errors.New("no se puede escribir en la USB. Comprueba si está protegida")
		}
		volumes, e := allVolumes(dev)
		if e != nil {
			return nil, fmt.Errorf("no se pudo comprobar el destino: %w", e)
		}
		if !match() || strings.Join(diskLetters()[dev.Number], ", ") != dev.Letters {
			return nil, errChanged
		}
		for _, name := range volumes {
			v, e := open(name, windows.GENERIC_READ|windows.GENERIC_WRITE, shareRW, 0)
			if e == nil {
				handles = append(handles, v)
				e = lock(v, dev.Number)
			}
			if e != nil {
				return nil, fmt.Errorf("no se pudo bloquear la USB. Cierra sus archivos y ventanas del Explorador y vuelve a intentarlo: %w", e)
			}
		}
		if !match() {
			return nil, errChanged
		}
		for _, v := range handles[1:] {
			if _, e := control(v, dismountVolume, nil, 0); e != nil {
				return nil, fmt.Errorf("no se pudo desmontar un volumen de la USB: %w", e)
			}
		}
		if !match() {
			return nil, errChanged
		}
		started = true
		return physical{disk, size, dev.Size}, nil
	})
}
