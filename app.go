package main

//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"andromeda.usb/internal/release"
	"andromeda.usb/internal/usb"
)

const minUSB int64 = 15_000_000_000 // includes nominal 16 GB devices

type update struct {
	Phase string `json:"phase"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

type view struct {
	Arch     string `json:"arch"`
	Platform string `json:"platform"`
	NoFolder bool   `json:"noFolder"`
	Updater  string `json:"updater"`
	update
	Manifest  release.Manifest `json:"iso"`
	Dir       string           `json:"dir"`
	Ready     bool             `json:"ready"`
	Existing  bool             `json:"existing"`
	Partial   bool             `json:"partial"`
	Error     string           `json:"error"`
	Devices   []usb.Device     `json:"devices"`
	Scanning  bool             `json:"scanning"`
	ScanError string           `json:"scanError"`
	Target    usb.Device       `json:"target"`
}

type job struct {
	ID   string
	Path string
	Size int64
	Hash string
}

type platform struct {
	latest   func(context.Context, string) (release.Manifest, error)
	download func(context.Context, release.Manifest, string, func(string, int64, int64)) (string, error)
	list     func() ([]usb.Device, error)
	write    func(job, func(string, int64, int64)) error
	folder   func() (string, error)
	open     func(string) error
}
type app struct {
	mu     sync.Mutex
	v      view
	os     platform
	cancel context.CancelFunc
	rescan bool
}

var errCancel = errors.New("operación cancelada")
var errBusy = errors.New("hay otra operación en curso")
var errMissing = errors.New("la unidad ha cambiado. Actualiza la lista y vuelve a seleccionarla")

func (a *app) snapshot() view {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.v
}

func (v view) selected() bool {
	return release.Supported(v.Arch) && v.Arch == v.Manifest.Architecture && v.Manifest.File != ""
}

func (v view) writing() bool {
	switch v.Phase {
	case "elevate", "confirm", "check", "write", "verify":
		return true
	}
	return false
}

func (a *app) report(phase string, n, total int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.v.update = update{phase, n, total}
}

func (a *app) detectLocked() {
	v := &a.v
	v.Existing, v.Partial = false, false
	if v.Dir == "" || v.Manifest.File == "" {
		return
	}
	if s, err := os.Lstat(filepath.Join(v.Dir, v.Manifest.File)); err == nil && s.Mode().IsRegular() {
		v.Existing = true
		return
	}
	if s, err := os.Lstat(filepath.Join(v.Dir, ".andromeda-"+v.Manifest.SHA256+".partial")); err == nil && s.Mode().IsRegular() && s.Size() > 0 {
		v.Partial = true
	}
}

func (a *app) scanLocked() {
	if a.v.writing() || a.v.Phase == "complete" {
		return
	}
	if a.v.Scanning {
		a.rescan = true
		return
	}
	a.v.Scanning = true
	a.v.ScanError = ""
	go func() {
		d, err := a.os.list()
		a.mu.Lock()
		defer a.mu.Unlock()
		a.v.Scanning = false
		a.v.Devices = d
		if err != nil {
			a.v.ScanError = err.Error()
			a.v.Devices = nil
		}
		if a.rescan {
			a.rescan = false
			a.scanLocked()
		}
	}()
}

// Only a device previously returned by Windows is accepted. The elevated process
// and the raw writer each independently check its identity again.
func findDevice(ds []usb.Device, id string, size int64) (usb.Device, error) {
	var choice usb.Device
	for _, d := range ds {
		if id != "" && d.ID == id {
			if choice.ID != "" {
				return usb.Device{}, errMissing
			}
			choice = d
		}
	}
	if choice.ID == "" {
		return usb.Device{}, errMissing
	}
	if choice.Size < max(minUSB, size) {
		return usb.Device{}, errors.New("usa una memoria USB de 16 GB o más")
	}
	return choice, nil
}

func (a *app) action(cmd, arg string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &a.v
	if cmd == "refresh" {
		a.scanLocked()
		return nil
	}
	if cmd == "cancel" {
		if a.cancel != nil {
			a.cancel()
		}
		return nil
	}
	if cmd == "source" {
		return a.os.open("https://github.com/andrefgv97/andromeda-linux/releases/latest")
	}
	if v.Phase != "" && v.Phase != "idle" && v.Phase != "complete" {
		return errBusy
	}
	switch cmd {
	case "latest", "selectISO":
		arch := v.Arch
		if cmd == "selectISO" {
			arch = arg
		} else if arch == "" {
			arch = release.X86
		}
		if !release.Supported(arch) {
			return errors.New("elige una ISO x86_64 o ARM64")
		}
		// Invalidate verification and the write target before starting any I/O.
		v.Arch = arch
		v.Ready = false
		v.Manifest = release.Manifest{}
		v.Target = usb.Device{}
		v.update = update{Phase: "latest"}
		v.Error = ""
		a.detectLocked()
		go func() {
			m, err := a.os.latest(context.Background(), arch)
			if err == nil && (m.Architecture != arch || m.File == "") {
				err = errors.New("la publicación no coincide con la arquitectura elegida")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			v.update = update{Phase: "idle"}
			if err != nil {
				v.Error = err.Error()
				return
			}
			v.Manifest = m
			a.detectLocked()
		}()
	case "folder":
		v.update = update{Phase: "folder"}
		go func() {
			path, err := a.os.folder()
			a.mu.Lock()
			defer a.mu.Unlock()
			v.update = update{Phase: "idle"}
			if err != nil {
				v.Error = err.Error()
				return
			}
			if path != "" && path != v.Dir {
				v.Dir = path
				v.Ready = false
				v.Error = ""
				a.detectLocked()
			}
		}()
	case "show":
		if !v.Ready {
			return errors.New("aún no se ha verificado la ISO")
		}
		return a.os.open(v.Dir)
	case "download":
		m, dir := v.Manifest, v.Dir
		if !v.selected() || dir == "" {
			return errors.New("comprueba la versión y la carpeta de destino")
		}
		ctx, cancel := context.WithCancel(context.Background())
		a.cancel = cancel
		v.update = update{Phase: "download", Total: m.Size}
		v.Ready = false
		v.Error = ""
		go func() {
			defer cancel()
			path, err := a.os.download(ctx, m, dir, a.report)
			a.mu.Lock()
			defer a.mu.Unlock()
			a.cancel = nil
			v.update = update{Phase: "idle"}
			a.detectLocked()
			if err == nil && path == filepath.Join(dir, m.File) {
				v.Ready = true
				return
			}
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				err = errors.New("la descarga no terminó en la carpeta prevista")
			}
			v.Error = err.Error()
		}()
	case "write":
		if v.Phase != "idle" || !v.Ready || v.Scanning || !v.selected() {
			return errors.New("verifica primero la ISO y elige la memoria USB")
		}
		d, err := findDevice(v.Devices, arg, v.Manifest.Size)
		if err != nil {
			return err
		}
		spec := job{d.ID, filepath.Join(v.Dir, v.Manifest.File), v.Manifest.Size, v.Manifest.SHA256}
		v.Target = d
		v.update = update{Phase: "elevate"}
		v.Error = ""
		go func() {
			err := a.os.write(spec, a.report)
			a.mu.Lock()
			defer a.mu.Unlock()
			if err == nil {
				v.update = update{Phase: "complete"}
				return
			}
			phase := v.Phase
			v.update = update{Phase: "idle"}
			if !errors.Is(err, errCancel) {
				v.Error = err.Error()
				if phase == "check" {
					v.Ready = false
					a.detectLocked()
				}
			}
			a.scanLocked()
		}()
	case "again":
		if v.Phase != "complete" {
			return errBusy
		}
		v.update = update{Phase: "idle"}
		v.Target = usb.Device{}
		v.Devices = nil
		a.scanLocked()
	default:
		return errors.New("acción desconocida")
	}
	return nil
}
