package selfupdate

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"
	"howett.net/plist"
)

func exchange(a, b string) error { return unix.RenamexNp(a, b, unix.RENAME_SWAP) }

// Also check the existing bundle: never replace a folder containing unrelated
// data. Standard macOS ad-hoc signatures are integrity checks, not publisher IDs.
func verifyApp(ctx context.Context, base, version string) error {
	_, _, files := layout("darwin")
	dir := filepath.Join(base, bundle)
	seen := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(base, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch rel {
			case bundle, bundle + "/Contents", contents + "MacOS", contents + "Resources", contents + "_CodeSignature":
				return nil
			}
			return errPackage
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() < 1 || fi.Size() > files[rel] {
			return errPackage
		}
		seen++
		return nil
	})
	if err != nil || seen != len(files) {
		return errPackage
	}
	info, err := os.ReadFile(filepath.Join(base, contents+"Info.plist"))
	if err != nil {
		return err
	}
	var meta struct{ CFBundleExecutable, CFBundleIdentifier, CFBundleShortVersionString string }
	if _, err := plist.Unmarshal(info, &meta); err != nil || meta.CFBundleExecutable != app ||
		meta.CFBundleIdentifier != "com.andromedaphantom.AndromedaUSB" || meta.CFBundleShortVersionString != version {
		return errPackage
	}
	if err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", dir).Run(); err != nil {
		return errPackage
	}
	return nil
}
