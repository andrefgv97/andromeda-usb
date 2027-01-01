package release

import (
	"errors"
	"os"
	"syscall"
)

func openPartial(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var st syscall.ByHandleFileInformation
	if err = syscall.GetFileInformationByHandle(h, &st); err != nil || st.NumberOfLinks != 1 || st.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		syscall.CloseHandle(h)
		return nil, errors.New("archivo parcial no válido o enlazado")
	}
	return os.NewFile(uintptr(h), path), nil
}

// MoveFile (unlike os.Rename) never replaces a file created by another process.
func publish(from, to string) error {
	a, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	b, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return syscall.MoveFile(a, b)
}
