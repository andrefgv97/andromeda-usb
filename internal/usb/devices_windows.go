package usb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// Values from winioctl.h. All requests here use FILE_ANY_ACCESS, so
// discovery does not require opening a disk for reading or writing.
const (
	storageQueryProperty  = 0x2d1400
	storageDeviceNumber   = 0x2d1080
	storageDeviceNumberEx = 0x2d1084
	diskGeometryEx        = 0x700a0
	diskWritable          = 0x70024
	diskUpdate            = 0x70140
	volumeExtents         = 0x560000
	lockVolume            = 0x90018
	dismountVolume        = 0x90020
	shareRW               = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
)

func open(name string, access, share, flags uint32) (windows.Handle, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(path, access, share, nil, windows.OPEN_EXISTING, flags, 0)
}
func control(h windows.Handle, code uint32, query []byte, outSize int) ([]byte, error) {
	var in, out *byte
	if len(query) > 0 {
		in = &query[0]
	}
	data := make([]byte, outSize)
	if outSize > 0 {
		out = &data[0]
	}
	var n uint32
	if err := windows.DeviceIoControl(h, code, in, uint32(len(query)), out, uint32(len(data)), &n, nil); err != nil {
		return nil, err
	}
	if n > uint32(len(data)) {
		return nil, errTarget
	}
	return data[:n], nil
}
func inspect(h windows.Handle, number int, letters string) (Device, error) {
	d, err := control(h, storageQueryProperty, make([]byte, 12), 8192)
	if err != nil {
		return Device{}, err
	}
	g, err := control(h, diskGeometryEx, nil, 1024)
	if err != nil {
		return Device{}, err
	}
	n, err := control(h, storageDeviceNumberEx, nil, 128)
	if err != nil {
		return Device{}, err
	}
	return identify(number, letters, d, g, n)
}
func diskPath(n int) string { return fmt.Sprintf(`\\.\PhysicalDrive%d`, n) }

func deviceNames() ([]string, error) {
	for size := 65536; size <= 1<<20; size *= 2 {
		buf := make([]uint16, size)
		n, err := windows.QueryDosDevice(nil, &buf[0], uint32(len(buf)))
		if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var names []string
		for i, j := 0, 0; i < int(n); i++ {
			if buf[i] == 0 {
				names = append(names, windows.UTF16ToString(buf[j:i]))
				j = i + 1
			}
		}
		return names, nil
	}
	return nil, windows.ERROR_INSUFFICIENT_BUFFER
}

// Read extents from the volume handle, including the leading 4 bytes of
// padding before DISK_EXTENT on Windows. Never accept a spanned volume.
func volumeNumber(h windows.Handle) (int, error) {
	b, err := control(h, volumeExtents, nil, 4096)
	if err != nil {
		return -1, err
	}
	if len(b) < 32 || get32(b) != 1 {
		return -1, errors.New("no se puede asociar el volumen a un único disco")
	}
	return int(get32(b[8:])), nil
}
func diskLetters() map[int][]string {
	letters := make(map[int][]string)
	drives, _ := windows.GetLogicalDrives()
	for bit := 0; bit < 26; bit++ {
		if drives&(1<<bit) == 0 {
			continue
		}
		letter := string('A'+rune(bit)) + ":"
		path, _ := windows.UTF16PtrFromString(letter + `\`)
		kind := windows.GetDriveType(path)
		if kind != windows.DRIVE_REMOVABLE && kind != windows.DRIVE_FIXED {
			continue
		}
		h, err := open(`\\.\`+letter, 0, shareRW, 0)
		if err != nil {
			continue
		}
		b, err := control(h, storageDeviceNumber, nil, 32)
		windows.CloseHandle(h)
		if err != nil || len(b) < 12 || get32(b) != 7 {
			continue
		}
		n := int(get32(b[4:]))
		letters[n] = append(letters[n], letter)
	}
	return letters
}

// List probes the hardware directly, with zero requested access. A stick
// without a drive letter can be recovered even if its filesystem is unknown.
func List() ([]Device, error) {
	names, err := deviceNames()
	if err != nil {
		return nil, fmt.Errorf("no se pudieron consultar las unidades: %w", err)
	}
	letters := diskLetters()
	system, err := windows.GetWindowsDirectory()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	result := []Device{}
	seen := make(map[int]bool)
	for _, name := range names {
		num, ok := strings.CutPrefix(name, "PhysicalDrive")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil || n < 0 || num != strconv.Itoa(n) || seen[n] {
			continue
		}
		seen[n] = true
		protected := false
		for _, letter := range letters[n] {
			if strings.EqualFold(letter, filepath.VolumeName(system)) || strings.EqualFold(letter, filepath.VolumeName(exe)) {
				protected = true
			}
		}
		if protected {
			continue
		}
		h, err := open(diskPath(n), 0, shareRW, 0)
		if err != nil {
			continue
		}
		dev, err := inspect(h, n, strings.Join(letters[n], ", "))
		windows.CloseHandle(h)
		if err == nil {
			result = append(result, dev)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Number < result[j].Number })
	return result, nil
}
func get32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
