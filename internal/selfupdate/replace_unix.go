//go:build linux || darwin

package selfupdate

import (
	"os"
	"syscall"
)

func permitted(base string, bin os.FileInfo) bool {
	if bin == nil || os.Geteuid() == 0 || os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid() {
		return false
	}
	info, err := os.Lstat(base)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0002 != 0 {
		return false
	}
	stat, ok := bin.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1 && bin.Mode().IsRegular() &&
		bin.Mode()&(os.ModeSetuid|os.ModeSetgid|0022) == 0
}

// Both objects must exist. If another updater won the race, put its object back.
func replace(dst, next string, old os.FileInfo) error {
	if !same(dst, old) {
		return errChanged
	}
	if err := exchange(dst, next); err != nil {
		return err
	}
	if !same(next, old) {
		if err := exchange(dst, next); err != nil {
			return errRecovery
		}
		return errChanged
	}
	return nil
}
