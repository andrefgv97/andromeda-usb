package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var (
	errChanged  = errors.New("la instalación de Andromeda USB cambió durante la actualización")
	errRecovery = errors.New("no se pudo restaurar automáticamente la instalación anterior")
	// Capture the identity at startup, before another instance can install a newer version.
	started, _ = runningFile()
)

func runningFile() (os.FileInfo, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(exe)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

func same(path string, expected os.FileInfo) bool {
	got, err := os.Lstat(path)
	return err == nil && expected != nil && os.SameFile(got, expected) &&
		got.Mode() == expected.Mode() && got.Size() == expected.Size() && got.ModTime().Equal(expected.ModTime())
}

// An installation is exactly a packaged executable or a whole named .app.
// Reject development binaries, aliases, and symlinks in any directory component.
func location(exe, system string) (string, bool) {
	if !filepath.IsAbs(exe) || exe != filepath.Clean(exe) {
		return "", false
	}
	_, relative, _ := layout(system)
	suffix := string(filepath.Separator) + filepath.FromSlash(relative)
	base, ok := strings.CutSuffix(exe, suffix)
	if !ok || !filepath.IsAbs(base) || strings.Contains(filepath.ToSlash(base), "/go-build") {
		return "", false
	}
	actual, err := filepath.EvalSymlinks(exe)
	return base, err == nil && actual == exe
}

// Run checks the official stable release once, for an unprivileged installation.
// No update, unsupported locations and development/test binaries are no-ops.
// Status strings are intended for the local UI. The caller controls cancellation.
func Run(ctx context.Context, current string, progress func(string)) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	target := platform(runtime.GOOS, runtime.GOARCH)
	base, ok := location(exe, runtime.GOOS)
	if !ok || target == "" || !permitted(base, started) || !same(exe, started) || verifyBinary(exe) != nil {
		return nil
	}
	if !semver.MatchString(current) {
		return errMetadata
	}
	name, relative, _ := layout(runtime.GOOS)
	dst := filepath.Join(base, name)
	old, err := os.Lstat(dst)
	if err != nil {
		return err
	}
	if err = verifyApp(ctx, base, current); err != nil {
		return err
	}
	if progress == nil {
		progress = func(string) {}
	}
	progress("Buscando actualizaciones de Andromeda USB…")
	v, data, err := packageFor(ctx, nil, current, target, progress)
	if err != nil {
		return err
	}
	if v == "" {
		progress("")
		return nil
	}
	if !same(dst, old) || !same(exe, started) {
		return errChanged
	}

	stage, err := os.MkdirTemp(base, ".andromeda-usb-")
	if err != nil {
		return err
	}
	private, err := os.Lstat(stage)
	if err != nil || !private.IsDir() {
		return errChanged
	}
	sameStage := func() bool {
		info, err := os.Lstat(stage)
		return err == nil && info.IsDir() && os.SameFile(private, info)
	}
	cleanup := true
	defer func() {
		if cleanup && sameStage() {
			os.RemoveAll(stage)
		}
	}()
	progress("Verificando Andromeda USB " + v + "…")
	if err = unpack(ctx, stage, runtime.GOOS, data); err != nil {
		return err
	}
	if err = verifyBinary(filepath.Join(stage, relative)); err != nil {
		return err
	}
	if err = verifyApp(ctx, stage, v); err != nil {
		return err
	}
	if !sameStage() || !same(exe, started) || !same(dst, old) {
		return errChanged
	}
	if err = ctx.Err(); err != nil {
		return err
	}

	// Never cancel between the first rename and a possible rollback.
	err = replace(dst, filepath.Join(stage, name), old)
	if errors.Is(err, errRecovery) {
		cleanup = false
		return fmt.Errorf("%w. Revisa la copia que se conservó en %s", err, stage)
	}
	if err == nil {
		progress("Andromeda USB " + v + " se activará cuando vuelvas a abrir la app.")
	}
	return err
}
