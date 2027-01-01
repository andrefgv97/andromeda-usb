package usb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func linuxSelected(root fs.FS, objects linuxObjects, expected Device, protected []uint64) (linuxDisk, error) {
	if !usbNode.MatchString(expected.Letters) || expected.ID == "" {
		return linuxDisk{}, errChanged
	}
	object := dbus.ObjectPath(udisksRoot + "/block_devices/" + filepath.Base(expected.Letters))
	current, err := linuxInspect(root, objects, object, protected)
	if err != nil {
		return linuxDisk{}, err
	}
	if current.Device != expected {
		return linuxDisk{}, errChanged
	}
	if current.mounted {
		return linuxDisk{}, errMounted
	}
	return current, nil
}

// OpenDevice expects a signed int32 for "flags". O_EXCL asks the kernel to
// claim the device and reject mounted/claimed partitions. O_DIRECT bypasses
// the page cache during readback. image() supplies aligned sector buffers.
func linuxRequest(object dbus.ObjectPath) *dbus.Message {
	options := map[string]dbus.Variant{
		"flags": dbus.MakeVariant(int32(unix.O_EXCL | unix.O_SYNC | unix.O_DIRECT | unix.O_CLOEXEC)),
	}
	args := []any{"rw", options}
	// godbus 5.2.4 Object.Call masks the interactive-authorization flag.
	// Send the method explicitly so a desktop Polkit agent can ask for consent.
	return &dbus.Message{
		Type:  dbus.TypeMethodCall,
		Flags: dbus.FlagAllowInteractiveAuthorization,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldDestination: dbus.MakeVariant(udisks),
			dbus.FieldPath:        dbus.MakeVariant(object),
			dbus.FieldInterface:   dbus.MakeVariant(blockIf),
			dbus.FieldMember:      dbus.MakeVariant("OpenDevice"),
			dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(args...)),
		},
		Body: args,
	}
}

func linuxOpen(bus *dbus.Conn, d linuxDisk) (*os.File, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	call := <-bus.SendWithContext(ctx, linuxRequest(d.object), nil).Done
	if call.Err != nil {
		var e dbus.Error
		if errors.As(call.Err, &e) && strings.Contains(e.Name, "NotAuthorized") {
			return nil, errors.New("Polkit no autorizó la grabación. Comprueba que haya un agente de autenticación activo en el escritorio")
		}
		return nil, fmt.Errorf("UDisks2 no pudo abrir la USB en exclusiva. Comprueba que esté desmontada y que tengas permiso para grabarla: %w", call.Err)
	}
	if len(call.Body) != 1 {
		return nil, errUDisks
	}
	fd, ok := call.Body[0].(dbus.UnixFD)
	if !ok || fd < 0 {
		return nil, errUDisks
	}
	unix.CloseOnExec(int(fd))
	f := os.NewFile(uintptr(fd), d.Letters)
	if f == nil {
		unix.Close(int(fd))
		return nil, errUDisks
	}
	if err := linuxCheckFD(f, d); err != nil {
		f.Close()
		return nil, err
	}
	// Linux consumes O_EXCL at open time, so it cannot be checked with
	// F_GETFL. Also take a nonblocking flock on this exact open descriptor.
	if err := unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errMounted
	}
	return f, nil
}

func linuxCheckFD(f *os.File, d linuxDisk) error {
	fd := int(f.Fd())
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || st.Rdev != d.dev {
		return errChanged
	}
	flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFL, 0)
	const required = unix.O_DIRECT | unix.O_SYNC
	if err != nil || flags&unix.O_ACCMODE != unix.O_RDWR || flags&required != required || flags&unix.O_APPEND != 0 {
		return errTarget
	}
	if ro, err := unix.IoctlGetUint32(fd, unix.BLKROGET); err != nil || ro != 0 {
		return errTarget
	}
	if sector, err := unix.IoctlGetUint32(fd, unix.BLKSSZGET); err != nil || sector != 512 {
		return errTarget
	}
	if size, err := unix.IoctlGetUint64(fd, unix.BLKGETSIZE64); err != nil || size != uint64(d.Size) {
		return errChanged
	}
	if seq, err := unix.IoctlGetUint64(fd, unix.BLKGETDISKSEQ); err != nil || seq != d.seq {
		return errChanged
	}
	return nil
}

type linuxPhysical struct {
	*os.File
	disk      linuxDisk
	imageSize int64
}

func (d linuxPhysical) Sync() error {
	if err := d.File.Sync(); err != nil {
		return err
	}
	if err := linuxCheckFD(d.File, d.disk); err != nil {
		return err
	}
	if err := invalidateOldGPT(d.File, d.imageSize, d.disk.Size); err != nil {
		return err
	}
	return d.File.Sync()
}

func linuxSource(name string, size int64) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	if !filepath.IsAbs(name) || !strings.EqualFold(filepath.Ext(name), ".iso") {
		return nil, st, errors.New("selecciona una ISO local")
	}
	f, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, st, fmt.Errorf("no se pudo abrir la ISO: %w", err)
	}
	if unix.Fstat(int(f.Fd()), &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != size {
		f.Close()
		return nil, st, errors.New("el archivo o el tamaño de la ISO cambió")
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, st, errors.New("otra aplicación está usando la ISO. Ciérrala y vuelve a intentarlo")
	}
	return f, st, nil
}

func Write(expected Device, isoPath string, size int64, hash string, cb func(string, int64, int64)) error {
	if expected.Size < minBytes || expected.Size < size || size <= 0 || size%512 != 0 {
		return errors.New("elige una memoria USB de al menos 16 GB con espacio para la ISO")
	}
	source, st, err := linuxSource(isoPath, size)
	if err != nil {
		return err
	}
	defer source.Close()
	bus, err := linuxConnect()
	if err != nil {
		return err
	}
	defer bus.Close()
	recheck := func() (linuxDisk, error) {
		var now unix.Stat_t
		if unix.Fstat(int(source.Fd()), &now) != nil || now.Size != st.Size || now.Mtim != st.Mtim || now.Ctim != st.Ctim {
			return linuxDisk{}, errors.New("la ISO cambió durante la comprobación")
		}
		protected, err := linuxProtected()
		if err != nil {
			return linuxDisk{}, err
		}
		objects, err := managedObjects(bus)
		if err != nil {
			return linuxDisk{}, err
		}
		return linuxSelected(os.DirFS("/"), objects, expected, append(protected, st.Dev))
	}
	d, err := recheck()
	if err != nil {
		return err
	}
	var target *os.File
	err = image(source, size, hash, cb, func() (rawDisk, error) {
		// Both checksum and Polkit authorization can take time. Resolve the
		// selected hardware again on both sides of the authorization prompt.
		if _, err := recheck(); err != nil {
			return nil, err
		}
		f, err := linuxOpen(bus, d)
		if err != nil {
			return nil, err
		}
		target = f
		if _, err := recheck(); err != nil {
			return nil, err
		}
		if err := linuxCheckFD(f, d); err != nil {
			return nil, err
		}
		return linuxPhysical{f, d, size}, nil
	})
	if target != nil {
		if err == nil {
			err = linuxCheckFD(target, d)
		}
		if closeErr := target.Close(); err == nil && closeErr != nil {
			return fmt.Errorf("no se pudo cerrar la USB después de verificarla: %w", closeErr)
		}
	}
	return err
}
