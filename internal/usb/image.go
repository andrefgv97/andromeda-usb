// Package usb writes a verified hybrid ISO to a selected removable USB drive.
package usb

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unsafe"
)

const minBytes int64 = 15_000_000_000 // Allows for the capacity reported by a nominal 16 GB stick.
const chunkSize = 4 << 20

type Device struct {
	ID      string `json:"id"`
	Number  int    `json:"number"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Letters string `json:"letters"`
}

var errChanged = errors.New("la memoria cambió o se desconectó. Actualiza la lista y vuelve a elegirla")
var errTarget = errors.New("no se pudo confirmar que sea una memoria USB extraíble de 512 bytes por sector")

// Only accept the direct-access device type, the removable-media bit,
// BusTypeUsb (7), a genuine disk number and a device instance GUID.
// See STORAGE_DEVICE_DESCRIPTOR, DISK_GEOMETRY_EX, STORAGE_DEVICE_NUMBER_EX.
func identify(number int, letters string, desc, geometry, device []byte) (Device, error) {
	u32 := binary.LittleEndian.Uint32
	if number < 0 || len(desc) < 36 || desc[8] != 0 || desc[10] != 1 || u32(desc[28:]) != 7 ||
		len(geometry) < 32 || u32(geometry[20:]) != 512 || len(device) < 40 ||
		u32(device[12:]) != 7 || int(u32(device[16:])) != number || bytes.Equal(device[20:36], make([]byte, 16)) {
		return Device{}, errTarget
	}
	size := int64(binary.LittleEndian.Uint64(geometry[24:]))
	if size <= 0 || size%512 != 0 {
		return Device{}, errTarget
	}
	field := func(idx int) string {
		off := u32(desc[idx:])
		if off < 36 || uint64(off) >= uint64(len(desc)) {
			return ""
		}
		b, _, _ := bytes.Cut(desc[off:], []byte{0})
		// Device strings can be displayed in an elevated confirmation dialog.
		return strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < ' ' || r > '~' {
				return ' '
			}
			return r
		}, string(b)))
	}
	name := strings.Join(strings.Fields(field(12)+" "+field(16)), " ")
	if len(name) > 80 {
		name = name[:80]
	}
	if name == "" {
		name = "Memoria USB"
	}
	fingerprint := fmt.Sprintf("%d|%x|%d|%q|%q|%q", number, device[20:36], size, name, field(24), letters)
	id := sha256.Sum256([]byte(fingerprint))
	return Device{ID: hex.EncodeToString(id[:]), Number: number, Name: name, Size: size, Letters: letters}, nil
}

type rawDisk interface {
	io.ReadWriteSeeker
	Sync() error
}
type report func(string, int64, int64)

// Windows FILE_FLAG_NO_BUFFERING needs sector-aligned addresses and lengths.
func alignedBuffer() []byte {
	const align = 65536
	raw := make([]byte, chunkSize+align)
	offset := (align - int(uintptr(unsafe.Pointer(&raw[0]))%align)) % align
	return raw[offset : offset+chunkSize]
}

func checksum(src io.Reader, size int64, expected []byte, phase string, buf []byte, progress report) error {
	h := sha256.New()
	progress(phase, 0, size)
	for done := int64(0); done < size; {
		p := buf[:min(int64(len(buf)), size-done)]
		if _, err := io.ReadFull(src, p); err != nil {
			return fmt.Errorf("falló la lectura en el byte %d: %w", done, err)
		}
		if done == 0 && phase == "check" && (len(p) < 32774 || !bytes.Equal(p[510:512], []byte{0x55, 0xaa}) || string(p[32769:32774]) != "CD001") {
			return errors.New("la ISO no tiene la estructura de arranque USB esperada")
		}
		h.Write(p)
		done += int64(len(p))
		progress(phase, done, size)
	}
	if !bytes.Equal(h.Sum(nil), expected) {
		return errors.New("el SHA-256 no coincide con el de la publicación")
	}
	return nil
}

// openTarget is called only after a complete hash pass over the locked source.
// It returns a handle kept open until after verification, never a path to reopen.
func image(source io.ReadSeeker, size int64, hash string, progress report, openTarget func() (rawDisk, error)) error {
	expected, err := hex.DecodeString(hash)
	if err != nil || len(expected) != sha256.Size || size < 32774 || size%512 != 0 {
		return errors.New("tamaño o SHA-256 de ISO no válido")
	}
	if progress == nil {
		progress = func(string, int64, int64) {}
	}
	buf := alignedBuffer()
	if err := checksum(source, size, expected, "check", buf, progress); err != nil {
		return fmt.Errorf("ISO no válida: %w", err)
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return err
	}
	progress("write", 0, size)
	dst, err := openTarget()
	if err != nil {
		return err
	}
	if pos, err := dst.Seek(0, io.SeekStart); err != nil || pos != 0 {
		return errors.New("no se pudo acceder al inicio de la memoria USB")
	}
	for done := int64(0); done < size; {
		p := buf[:min(int64(len(buf)), size-done)]
		if _, err := io.ReadFull(source, p); err != nil {
			return fmt.Errorf("lectura de la ISO interrumpida. La USB quedó incompleta: %w", err)
		}
		n, err := dst.Write(p)
		if err == nil && n != len(p) {
			err = io.ErrShortWrite
		}
		if err != nil {
			return fmt.Errorf("escritura interrumpida en el byte %d. La USB puede haber quedado incompleta: %w", done, err)
		}
		done += int64(n)
		progress("write", done, size)
	}
	if err := dst.Sync(); err != nil {
		return fmt.Errorf("no se pudo finalizar la escritura de la USB: %w", err)
	}
	if pos, err := dst.Seek(0, io.SeekStart); err != nil || pos != 0 {
		return errors.New("no se pudo volver a leer la USB para verificarla")
	}
	if err := checksum(dst, size, expected, "verify", buf, progress); err != nil {
		return fmt.Errorf("no uses esta USB para instalar. Falló la comprobación: %w", err)
	}
	return nil
}

// If a larger stick was previously GPT-formatted, a stale backup table at
// its *physical* end can confuse partition repair utilities. Invalidate only
// that old header, never the ISO's own backup or unrelated trailing sectors.
// The caller holds the same locked device through verification.
func invalidateOldGPT(d io.ReadWriteSeeker, imageSize, capacity int64) error {
	off := capacity - 512
	if off < imageSize {
		return nil
	}
	sector := alignedBuffer()[:512]
	if pos, err := d.Seek(off, io.SeekStart); err != nil || pos != off {
		return errors.New("no se pudo comprobar el último sector de la USB")
	}
	if _, err := io.ReadFull(d, sector); err != nil {
		return err
	}
	if string(sector[:8]) != "EFI PART" || binary.LittleEndian.Uint64(sector[24:]) != uint64(off/512) ||
		binary.LittleEndian.Uint64(sector[32:]) != 1 {
		return nil
	}
	clear(sector[:8])
	if pos, err := d.Seek(off, io.SeekStart); err != nil || pos != off {
		return errors.New("no se pudo acceder a la tabla de particiones anterior")
	}
	n, err := d.Write(sector)
	if err != nil {
		return err
	}
	if n != len(sector) {
		return io.ErrShortWrite
	}
	return nil
}
