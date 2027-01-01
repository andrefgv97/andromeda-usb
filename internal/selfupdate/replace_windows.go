package selfupdate

import (
	"context"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func permitted(base string, bin os.FileInfo) bool {
	var elevated, n uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &n)
	if err != nil || n != 4 || elevated != 0 || bin == nil || !bin.Mode().IsRegular() {
		return false
	}
	volume := filepath.VolumeName(base)
	root, err := windows.UTF16PtrFromString(volume + "\\")
	return err == nil && len(volume) == 2 && windows.GetDriveType(root) == windows.DRIVE_FIXED
}
func verifyApp(context.Context, string, string) error { return nil }

// MoveFile does not replace an existing file. In particular a failed move
// cannot overwrite a file created by another installation during the rotation.
func moveFile(src, dst string) error {
	a, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFile(a, b)
}

func replace(dst, next string, old os.FileInfo) error {
	if !same(dst, old) {
		return errChanged
	}
	backup := next + ".old"
	if err := moveFile(dst, backup); err != nil {
		return err
	}
	err := errChanged
	if same(backup, old) {
		err = moveFile(next, dst)
	}
	if err != nil && moveFile(backup, dst) != nil {
		return errRecovery
	}
	return err
}
