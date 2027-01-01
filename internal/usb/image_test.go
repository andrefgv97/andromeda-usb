package usb

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// Synthetic descriptors only. No test calls List, Write or any disk API.
func validFields() ([]byte, []byte, []byte) {
	d, g, n := make([]byte, 80), make([]byte, 32), make([]byte, 40)
	u32 := binary.LittleEndian.PutUint32
	d[10] = 1
	u32(d[12:], 36)
	u32(d[16:], 45)
	u32(d[24:], 64)
	u32(d[28:], 7)
	copy(d[36:], "Acme")
	copy(d[45:], "Portable\n 3.0")
	copy(d[64:], "serial")
	u32(g[20:], 512)
	binary.LittleEndian.PutUint64(g[24:], 32<<30)
	u32(n[12:], 7)
	u32(n[16:], 3)
	n[23] = 11
	return d, g, n
}
func TestUSBIdentity(t *testing.T) {
	d, g, n := validFields()
	selected, err := identify(3, "E:", d, g, n)
	if err != nil || selected.Name != "Acme Portable 3.0" || selected.ID == "" || selected.Size != 32<<30 {
		t.Fatal(selected, err)
	}
	for _, tc := range []struct {
		name   string
		mutate func([]byte, []byte, []byte)
		reject bool
	}{
		{"nonUSB", func(d, _, _ []byte) { d[28] = 17 }, true},
		{"fixed", func(d, _, _ []byte) { d[10] = 0 }, true},
		{"CDROM", func(d, _, _ []byte) { d[8] = 5 }, true},
		{"invalidGeometry", func(_, g, _ []byte) { g[21] = 16 }, true},
		{"mismatchedNumber", func(_, _, n []byte) { n[16] = 4 }, true},
		{"noGUID", func(_, _, n []byte) { n[23] = 0 }, true},
		{"unavailable", func(_, g, _ []byte) { clear(g[24:]) }, true},
		{"differentGUID", func(_, _, n []byte) { n[23]++ }, false},
		{"differentCapacity", func(_, g, _ []byte) { g[29]++ }, false},
		{"differentSerial", func(d, _, _ []byte) { d[64]++ }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, g, n := validFields()
			tc.mutate(d, g, n)
			current, err := identify(3, "E:", d, g, n)
			if (err != nil) != tc.reject || current.ID == selected.ID {
				t.Fatal(current, err)
			}
		})
	}
	if withNewLetter, _ := identify(3, "F:", d, g, n); withNewLetter.ID == selected.ID {
		t.Fatal("reused drive after mount change")
	}
	if _, err := identify(3, "", d[:12], g, n); err == nil {
		t.Fatal("truncated descriptor allowed")
	}
}

type memoryDisk struct {
	data    []byte
	pos     int
	mode    string
	flushed bool
}

func (d *memoryDisk) Write(p []byte) (int, error) {
	if d.mode == "short" {
		return len(p) - 1, nil
	}
	if d.mode == "unplugged" {
		return 0, io.ErrClosedPipe
	}
	n := copy(d.data[d.pos:], p)
	d.pos += n
	return n, nil
}
func (d *memoryDisk) Read(p []byte) (int, error) {
	if !d.flushed {
		return 0, errors.New("verification before flush")
	}
	if d.mode == "bad read" {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, d.data[d.pos:])
	d.pos += n
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}
func (d *memoryDisk) Seek(pos int64, whence int) (int64, error) {
	if pos != 0 || whence != io.SeekStart {
		return -1, errors.New("bad seek")
	}
	d.pos = 0
	return 0, nil
}
func (d *memoryDisk) Sync() error {
	if d.mode == "sync error" {
		return io.ErrClosedPipe
	}
	d.flushed = true
	if d.mode == "corrupt" {
		d.data[42] ^= 1
	}
	return nil
}
func fixture(size int) ([]byte, string) {
	source := bytes.Repeat([]byte{0x77}, size)
	source[510], source[511] = 0x55, 0xaa
	copy(source[32769:], "CD001")
	sum := sha256.Sum256(source)
	return source, hex.EncodeToString(sum[:])
}
func TestImageRoundTrip(t *testing.T) {
	const size = chunkSize + 512
	src, sha := fixture(size)
	dst := memoryDisk{data: bytes.Repeat([]byte{0x2b}, size+512)}
	var phases []string
	var last int64
	err := image(bytes.NewReader(src), size, sha, func(phase string, n, total int64) {
		if n == 0 {
			phases = append(phases, phase)
			last = 0
		}
		if total != size || n < last || n > size {
			t.Fatal(phase, n, total)
		}
		last = n
	}, func() (rawDisk, error) { return &dst, nil })
	if err != nil || !bytes.Equal(dst.data[:size], src) || !bytes.Equal(dst.data[size:], bytes.Repeat([]byte{0x2b}, 512)) {
		t.Fatal("copy changed", err)
	}
	if !slices.Equal(phases, []string{"check", "write", "verify"}) || last != size {
		t.Fatal(phases, last)
	}
}
func TestImageRejectsBadSourceWithoutOpeningTarget(t *testing.T) {
	const size = 1 << 16
	good, sum := fixture(size)
	bad := make([]byte, size)
	digest := sha256.Sum256(bad)
	for _, tc := range []struct {
		data []byte
		hash string
		size int64
	}{
		{good, strings.Repeat("0", 64), size},
		{good, "bad", size},
		{good[:len(good)-1], sum, size},
		{good, sum, size - 1},
		{bad, hex.EncodeToString(digest[:]), size},
	} {
		err := image(bytes.NewReader(tc.data), tc.size, tc.hash, nil, func() (rawDisk, error) { t.Fatal("opened the target for an invalid source"); return nil, nil })
		if err == nil {
			t.Fatal("bad image accepted")
		}
	}
}
func TestImageFailures(t *testing.T) {
	const size = 1 << 16
	src, sha := fixture(size)
	for _, mode := range []string{"refused", "short", "unplugged", "sync error", "bad read", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			err := image(bytes.NewReader(src), size, sha, nil, func() (rawDisk, error) {
				if mode == "refused" {
					return nil, errChanged
				}
				return &memoryDisk{data: make([]byte, size), mode: mode}, nil
			})
			if err == nil {
				t.Fatal("failure not detected")
			}
		})
	}
}

// TestFullImage is opt-in because it needs scratch space equal to the ISO.
// Only the input is externally selectable. The destination is always a
// newly created regular file in a test-owned temporary directory.
func TestFullImage(t *testing.T) {
	path, sha := os.Getenv("ANDROMEDA_TEST_ISO"), os.Getenv("ANDROMEDA_TEST_SHA256")
	if path == "" || sha == "" {
		t.Skip("set ANDROMEDA_TEST_ISO and ANDROMEDA_TEST_SHA256 to test with a release image")
	}
	src, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	stat, err := src.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		t.Fatal("expected regular ISO file", err)
	}
	dst, err := os.CreateTemp(t.TempDir(), "usb-*.img")
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	err = image(src, stat.Size(), sha, func(phase string, done, total int64) {
		if done == total {
			t.Log(phase, done)
		}
	}, func() (rawDisk, error) { return dst, nil })
	if err != nil {
		t.Fatal(err)
	}
}

func TestInvalidateOnlyObsoleteBackup(t *testing.T) {
	for _, tc := range []struct {
		name string
		tail string
		size int64
		drop bool
	}{
		{"old GPT", "EFI PART", 4096, true}, {"keep ISO", "EFI PART", 8192, false}, {"ordinary data", "original", 4096, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disk := bytes.Repeat([]byte{0x6a}, 8192)
			tail := disk[len(disk)-512:]
			copy(tail, tc.tail)
			binary.LittleEndian.PutUint64(tail[24:], 15)
			binary.LittleEndian.PutUint64(tail[32:], 1)
			f, err := os.CreateTemp(t.TempDir(), "test-*.img")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err = f.Write(disk); err != nil {
				t.Fatal(err)
			}
			if err = invalidateOldGPT(f, tc.size, int64(len(disk))); err != nil {
				t.Fatal(err)
			}
			if tc.drop {
				clear(tail[:8])
			}
			got := make([]byte, len(disk))
			if _, err = f.ReadAt(got, 0); err != nil || !bytes.Equal(got, disk) {
				t.Fatal("unexpected bytes changed", err)
			}
		})
	}
}
