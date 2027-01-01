package usb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
	"howett.net/plist"
)

func diskutil(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/sbin/diskutil", args...).Output()
}

// Use the external physical inventory in addition to the independent media
// flags. A new devfs node, even with the same disk number, changes the ID.
func List() ([]Device, error) {
	var disks struct{ WholeDisks []string }
	data, err := diskutil("list", "-plist", "external", "physical")
	if err != nil {
		return nil, errors.New("macOS no pudo enumerar las unidades externas")
	}
	if _, err = plist.Unmarshal(data, &disks); err != nil {
		return nil, err
	}
	var result []Device
	for _, name := range disks.WholeDisks {
		if !macDiskName.MatchString(name) {
			continue
		}
		var st unix.Stat_t
		if unix.Lstat("/dev/r"+name, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR {
			continue
		}
		b, err := diskutil("info", "-plist", name)
		if err != nil {
			continue
		}
		instance := fmt.Sprintf("%d/%d/%v/%v", st.Rdev, st.Ino, st.Btim, st.Ctim)
		if d, e := parseMacInfo(b, name, instance); e == nil {
			result = append(result, d)
		}
	}
	return result, nil
}
func findMacDisk(id string) (Device, error) {
	devices, e := List()
	if e != nil {
		return Device{}, e
	}
	for _, d := range devices {
		if d.ID == id && d.Size >= minBytes {
			return d, nil
		}
	}
	return Device{}, errChanged
}

func peer(c *net.UnixConn, pid int, root bool) bool {
	raw, e := c.SyscallConn()
	if e != nil {
		return false
	}
	ok := false
	e = raw.Control(func(fd uintptr) {
		if root {
			u, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
			ok = e == nil && u.Uid == 0
		} else {
			p, e := unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
			ok = e == nil && p == pid
		}
	})
	return ok && e == nil
}

const (
	// Darwin SDK sys/disk.h: DKIOCGETBLOCKSIZE and DKIOCGETBLOCKCOUNT.
	dkGetBlockSize  = 0x40046418
	dkGetBlockCount = 0x40086419
	dkSync          = 0x20006416
)

func verifyMacFD(fd int, d Device) error {
	var src, node unix.Stat_t
	if unix.Fstat(fd, &src) != nil || src.Mode&unix.S_IFMT != unix.S_IFCHR ||
		unix.Lstat(fmt.Sprintf("/dev/rdisk%d", d.Number), &node) != nil ||
		node.Rdev != src.Rdev || node.Ino != src.Ino {
		return errChanged
	}
	sector, e := unix.IoctlGetInt(fd, dkGetBlockSize)
	if e != nil || sector != 512 {
		return errTarget
	}
	count, e := unix.IoctlGetInt(fd, dkGetBlockCount)
	if e != nil || int64(count) != d.Size/512 {
		return errChanged
	}
	return nil
}

// The short-lived administrator helper knows only a device fingerprint and
// the private socket. It never reads an ISO path, downloads data or writes
// bytes. The ordinary process receives one descriptor, not persistent access.
func GrantMacDisk(args []string) error {
	if os.Geteuid() != 0 || len(args) != 3 || !regexp.MustCompile(`^/tmp/andromeda-[0-9]+/disk$`).MatchString(args[0]) ||
		!regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(args[1]) {
		return errTarget
	}
	pid, e := strconv.Atoi(args[2])
	if e != nil || pid < 2 {
		return errTarget
	}
	c, e := net.DialUnix("unix", nil, &net.UnixAddr{Name: args[0], Net: "unix"})
	if e != nil {
		return e
	}
	defer c.Close()
	if !peer(c, pid, false) {
		return errTarget
	}
	d, e := findMacDisk(args[1])
	if e != nil {
		return e
	}
	fd, e := unix.Open(fmt.Sprintf("/dev/rdisk%d", d.Number), unix.O_RDWR|unix.O_EXLOCK|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if e != nil {
		return e
	}
	defer unix.Close(fd)
	if e = verifyMacFD(fd, d); e != nil {
		return e
	}
	if _, e = findMacDisk(d.ID); e != nil {
		return e
	}
	_, _, e = c.WriteMsgUnix([]byte{1}, unix.UnixRights(fd), nil)
	return e
}

type macDisk struct{ *os.File }

func (d macDisk) Sync() error {
	if err := unix.IoctlSetInt(int(d.Fd()), dkSync, 0); err == nil {
		return nil
	}
	return d.File.Sync()
}

func requestMacFD(d Device) (*os.File, error) {
	tmp, err := os.MkdirTemp("/tmp", "andromeda-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)
	path := filepath.Join(tmp, "disk")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	defer l.Close()
	_ = l.SetDeadline(time.Now().Add(2 * time.Minute))
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	const script = `on run argv
set cmd to quoted form of (item 1 of argv) & " --autorizar-usb " & quoted form of (item 2 of argv) & " " & quoted form of (item 3 of argv) & " " & quoted form of (item 4 of argv)
do shell script cmd with administrator privileges
end run`
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	authorize := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, "--", exe, path, d.ID, strconv.Itoa(os.Getpid()))
	done := make(chan error, 1)
	go func() {
		e := authorize.Run()
		done <- e
		if e != nil {
			l.Close()
		}
	}()
	c, err := l.AcceptUnix()
	if err != nil {
		return nil, errors.New("macOS no autorizó el acceso exclusivo a la USB. Revisa los permisos y las unidades montadas")
	}
	defer c.Close()
	if !peer(c, 0, true) {
		return nil, errTarget
	}
	_ = c.SetReadDeadline(time.Now().Add(time.Minute))
	data, oob := make([]byte, 1), make([]byte, unix.CmsgSpace(4))
	n, m, flags, _, e := c.ReadMsgUnix(data, oob)
	if e != nil || flags&unix.MSG_CTRUNC != 0 || n != 1 || data[0] != 1 {
		return nil, errChanged
	}
	msgs, e := unix.ParseSocketControlMessage(oob[:m])
	if e != nil || len(msgs) != 1 {
		return nil, errTarget
	}
	fds, e := unix.ParseUnixRights(&msgs[0])
	if e != nil || len(fds) != 1 {
		return nil, errTarget
	}
	fd := fds[0]
	unix.CloseOnExec(fd)
	if <-done != nil || verifyMacFD(fd, d) != nil {
		unix.Close(fd)
		return nil, errChanged
	}
	return os.NewFile(uintptr(fd), d.Letters), nil
}

func Write(expected Device, isoPath string, size int64, hash string, cb func(string, int64, int64)) error {
	if expected.Size < minBytes || expected.Size < size {
		return errTarget
	}
	src, err := os.OpenFile(isoPath, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return errors.New("el archivo de la ISO cambió")
	}
	if err = unix.Flock(int(src.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		return err
	}
	var target *os.File
	defer func() {
		if target != nil {
			target.Close()
		}
	}()
	return image(src, size, hash, cb, func() (rawDisk, error) {
		d, err := findMacDisk(expected.ID)
		if err != nil || d != expected {
			return nil, errChanged
		}
		// No force. Mounted startup, source and busy volumes must stay protected.
		if _, err = diskutil("unmountDisk", d.Letters); err != nil {
			return nil, errors.New("no se pudo desmontar la USB. Guarda la app y la ISO en el disco interno y cierra los archivos de la memoria")
		}
		if _, err = findMacDisk(d.ID); err != nil {
			return nil, err
		}
		if cb != nil {
			cb("elevate", 0, 0)
		}
		target, err = requestMacFD(d)
		if err != nil {
			return nil, err
		}
		if _, err = findMacDisk(d.ID); err != nil {
			return nil, err
		}
		if err = invalidateOldGPT(target, size, d.Size); err != nil {
			return nil, err
		}
		return macDisk{target}, nil
	})
}
