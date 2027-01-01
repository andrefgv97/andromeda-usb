package main

import (
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func workerMode() (bool, error)    { return false, nil }
func openSystem(path string) error { return launch(exec.Command("xdg-open", path)) }
func dialogTool() string {
	for _, tool := range []string{"zenity", "kdialog"} {
		if name, e := exec.LookPath(tool); e == nil {
			return name
		}
	}
	return ""
}
func folderSupport() bool { return dialogTool() != "" }
func chooseDir() (string, error) {
	tool := dialogTool()
	if tool == "" {
		return "", errors.New("instala Zenity o KDialog para elegir otra carpeta")
	}
	args := []string{"--file-selection", "--directory", "--title=Carpeta para la ISO"}
	if filepath.Base(tool) == "kdialog" {
		args = []string{"--getexistingdirectory", os.Getenv("HOME")}
	}
	data, e := exec.Command(tool, args...).Output()
	if e != nil {
		return "", nil
	}
	path := strings.TrimSuffix(string(data), "\n")
	if !filepath.IsAbs(path) {
		return "", errors.New("la carpeta no es válida")
	}
	return path, nil
}
func confirmErase(text string) error {
	tool := dialogTool()
	if tool == "" {
		tty, e := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if e != nil {
			return errors.New("instala Zenity o KDialog para confirmar el borrado o inicia la app desde una terminal")
		}
		defer tty.Close()
		fmt.Fprintln(tty, text, "\nEscribe BORRAR para continuar o pulsa Entrar para cancelar.")
		var answer string
		if _, e := fmt.Fscanln(tty, &answer); e != nil || answer != "BORRAR" {
			return errCancel
		}
		return nil
	}
	args := []string{"--question", "--default-cancel", "--no-markup", "--title=Andromeda USB", "--ok-label=Borrar y grabar", "--cancel-label=Cancelar", "--text=" + text}
	if filepath.Base(tool) == "kdialog" {
		// Requiring an explicit word also prevents a stray Enter from confirming.
		prompt := strings.ReplaceAll(html.EscapeString(text), "\n", "<br>") + "<br><br>Escribe <b>BORRAR</b> para continuar."
		data, err := exec.Command(tool, "--title", "Andromeda USB", "--inputbox", prompt).Output()
		if err != nil || strings.TrimSpace(string(data)) != "BORRAR" {
			return errCancel
		}
		return nil
	}
	if err := exec.Command(tool, args...).Run(); err != nil {
		return errCancel
	}
	return nil
}
func showFailure(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	if tool := dialogTool(); tool != "" {
		if filepath.Base(tool) == "kdialog" {
			_ = exec.Command(tool, "--error", msg).Run()
		} else {
			_ = exec.Command(tool, "--error", "--no-markup", "--text="+msg).Run()
		}
	}
}
