package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"andromeda.usb/internal/usb"
)

func workerMode() (bool, error) {
	if len(os.Args) > 1 && os.Args[1] == "--autorizar-usb" {
		return true, usb.GrantMacDisk(os.Args[2:])
	}
	return false, nil
}
func openSystem(path string) error { return launch(exec.Command("/usr/bin/open", path)) }
func folderSupport() bool          { return true }
func chooseDir() (string, error) {
	b, e := exec.Command("/usr/bin/osascript", "-e", `POSIX path of (choose folder with prompt "Elige la carpeta para la ISO")`).Output()
	if e != nil {
		return "", nil
	}
	return filepath.Clean(strings.TrimSuffix(string(b), "\n")), nil
}
func confirmErase(text string) error {
	const script = `on run argv
display dialog (item 1 of argv) with title "Andromeda USB" buttons {"Cancelar", "Borrar y grabar"} default button "Cancelar" cancel button "Cancelar" with icon caution
end run`
	if exec.Command("/usr/bin/osascript", "-e", script, "--", text).Run() != nil {
		return errCancel
	}
	return nil
}
func showFailure(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	_ = exec.Command("/usr/bin/osascript", "-e", `on run argv
display alert "Andromeda USB" message (item 1 of argv)
end run`, "--", msg).Run()
}
