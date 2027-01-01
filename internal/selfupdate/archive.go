package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"debug/buildinfo"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	app      = "AndromedaUSB"
	bundle   = "Andromeda USB.app"
	contents = bundle + "/Contents/"
	macExe   = contents + "MacOS/" + app
)

// Archive paths are an allowlist. No output path or permissions come from the archive.
func layout(system string) (string, string, map[string]int64) {
	switch system {
	case "darwin":
		return bundle, macExe, map[string]int64{
			macExe: maxPackage, contents + "Info.plist": 256 << 10, contents + "Resources/AndromedaUSB.icns": 8 << 20,
			contents + "_CodeSignature/CodeResources": 1 << 20}
	case "windows":
		return app + ".exe", app + ".exe", map[string]int64{app + ".exe": maxPackage}
	default:
		return app, app, map[string]int64{app: maxPackage}
	}
}

func inspect(data []byte, system string) (map[string]*zip.File, error) {
	if len(data) > maxPackage {
		return nil, errPackage
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(r.File) > 128 {
		return nil, errPackage
	}
	_, _, allowed := layout(system)
	files := make(map[string]*zip.File)
	seen := map[string]bool{}
	var total uint64
	for _, f := range r.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || seen[name] || f.Flags&1 != 0 ||
			f.UncompressedSize64 > maxPackage-total || f.Mode()&(fs.ModeSymlink|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket|fs.ModeIrregular) != 0 {
			return nil, errPackage
		}
		seen[name] = true
		total += f.UncompressedSize64
		if f.Mode().IsDir() {
			if !strings.HasSuffix(f.Name, "/") || f.UncompressedSize64 != 0 {
				return nil, errPackage
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return nil, errPackage
		}
		if name == "SHA256.txt" || name == "LEEME.txt" || strings.HasPrefix(name, "licencias/") {
			continue
		}
		limit, ok := allowed[name]
		if !ok || f.UncompressedSize64 == 0 || f.UncompressedSize64 > uint64(limit) {
			return nil, errPackage
		}
		files[name] = f
	}
	if len(files) != len(allowed) {
		return nil, errPackage
	}
	return files, nil
}

func unpack(ctx context.Context, dir, system string, data []byte) error {
	files, err := inspect(data, system)
	if err != nil {
		return err
	}
	_, exe, allowed := layout(system)
	// Never merge into an existing tree, even if its links resolve inside the root.
	if list, err := os.ReadDir(dir); err != nil || len(list) != 0 {
		return errPackage
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name := range allowed {
		if err := ctx.Err(); err != nil {
			return err
		}
		base := filepath.FromSlash(name)
		if parent := filepath.Dir(base); parent != "." {
			if err := root.MkdirAll(parent, 0755); err != nil {
				return err
			}
		}
		mode := fs.FileMode(0644)
		if name == exe {
			mode = 0755
		}
		input, err := files[name].Open()
		if err != nil {
			return errPackage
		}
		out, err := root.OpenFile(base, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			input.Close()
			return err
		}
		want := int64(files[name].UncompressedSize64)
		n, err := io.Copy(out, io.LimitReader(input, want+1))
		closeIn := input.Close()
		if err == nil && closeIn == nil && n == want {
			err = out.Sync()
		}
		closeOut := out.Close()
		if n != want || err != nil || closeIn != nil || closeOut != nil {
			return errPackage
		}
	}
	return nil
}

func verifyBinary(file string) error {
	info, err := buildinfo.ReadFile(file)
	if err != nil || info.Path != "andromeda.usb" || info.Main.Path != "andromeda.usb" {
		return errPackage
	}
	settings := map[string]string{}
	for _, pair := range info.Settings {
		settings[pair.Key] = pair.Value
	}
	if settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH {
		return errors.New("el ejecutable de Andromeda USB no corresponde a este equipo")
	}
	return nil
}
