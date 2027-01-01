package usb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

const (
	udisks     = "org.freedesktop.UDisks2"
	udisksRoot = "/org/freedesktop/UDisks2"
	blockIf    = udisks + ".Block"
	driveIf    = udisks + ".Drive"
	partIf     = udisks + ".Partition"
	fsIf       = udisks + ".Filesystem"
	swapIf     = udisks + ".Swapspace"
)

var (
	usbNode    = regexp.MustCompile(`^/dev/sd[a-z]+$`)
	usbPath    = regexp.MustCompile(`^sys/devices/.*/usb[0-9]+/`)
	errMounted = errors.New("la USB está en uso. Desmonta todas sus particiones sin expulsarla, cierra los archivos abiertos y vuelve a intentarlo")
	errSystem  = errors.New("la unidad contiene el sistema, la aplicación o la ISO, o forma parte de otro dispositivo")
	errUDisks  = errors.New("no se pudo acceder a UDisks2. Comprueba que udisks2 y el bus del sistema estén disponibles")
)

type linuxObjects = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

type linuxDisk struct {
	Device
	object   dbus.ObjectPath
	dev, seq uint64
	mounted  bool
}

func linuxConnect() (*dbus.Conn, error) {
	// Use the host system bus, not a session bus or an arbitrary address
	// inherited by this desktop process.
	bus, err := dbus.Connect("unix:path=/run/dbus/system_bus_socket")
	if err != nil {
		return nil, errUDisks
	}
	if !bus.SupportsUnixFDs() {
		bus.Close()
		return nil, errUDisks
	}
	return bus, nil
}

func managedObjects(bus *dbus.Conn) (linuxObjects, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var objects linuxObjects
	call := bus.Object(udisks, udisksRoot).CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if err := call.Store(&objects); err != nil {
		return nil, errUDisks
	}
	return objects, nil
}

func linuxDeviceNumber(s string) (uint64, error) {
	major, minor, ok := strings.Cut(s, ":")
	ma, e1 := strconv.ParseUint(major, 10, 32)
	mi, e2 := strconv.ParseUint(minor, 10, 32)
	if !ok || e1 != nil || e2 != nil {
		return 0, errTarget
	}
	return unix.Mkdev(uint32(ma), uint32(mi)), nil
}

// Get the disk and every kernel partition, independently of what UDisks
// currently knows. Reject active LVM, RAID and unlocked encrypted volumes.
func linuxGeometry(root fs.FS, name string, dev, size uint64) (uint64, map[uint64]bool, error) {
	link, err := fs.ReadLink(root, "sys/class/block/"+name)
	if err != nil {
		return 0, nil, errTarget
	}
	base := path.Join("sys/class/block", link)
	if !usbPath.MatchString(base) || !strings.HasSuffix(base, "/block/"+name) {
		return 0, nil, errTarget
	}
	read := func(file string) string {
		b, err := fs.ReadFile(root, base+"/"+file)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	num, e := linuxDeviceNumber(read("dev"))
	if e != nil || num != dev || read("removable") != "1" || read("ro") != "0" ||
		read("device/type") != "0" || read("queue/logical_block_size") != "512" ||
		read("size") != strconv.FormatUint(size/512, 10) {
		return 0, nil, errTarget
	}
	// diskseq changes when Linux reuses the same /dev/sdX after unplugging.
	seq, e := strconv.ParseUint(read("diskseq"), 10, 64)
	if e != nil || seq == 0 {
		return 0, nil, errors.New("no se pudo identificar la conexión de la USB. Se necesita Linux con diskseq (5.15 o posterior)")
	}
	members := map[uint64]bool{dev: true}
	checkHolders := func(dir string) bool {
		holders, err := fs.ReadDir(root, dir+"/holders")
		return err == nil && len(holders) == 0
	}
	if !checkHolders(base) {
		return 0, nil, errSystem
	}
	entries, e := fs.ReadDir(root, base)
	if e != nil {
		return 0, nil, errTarget
	}
	for _, entry := range entries {
		partition := entry.Name()
		if !strings.HasPrefix(partition, name) {
			continue
		}
		if _, err := strconv.ParseUint(strings.TrimPrefix(partition, name), 10, 32); err != nil {
			continue
		}
		n, e := linuxDeviceNumber(read(partition + "/dev"))
		if e != nil || n == 0 || members[n] || !checkHolders(base+"/"+partition) {
			return 0, nil, errSystem
		}
		members[n] = true
	}
	return seq, members, nil
}

// Regular desktop automounts may be displayed in the picker. None is
// writable until the user manually unmounts, without ejecting the drive.
func linuxMounts(root fs.FS, objects linuxObjects, object dbus.ObjectPath, members map[uint64]bool) (bool, error) {
	var mounted bool
	mark := func(dir string) error {
		if !strings.HasPrefix(dir, "/media/") && !strings.HasPrefix(dir, "/run/media/") && !strings.HasPrefix(dir, "/mnt/") {
			return errSystem
		}
		mounted = true
		return nil
	}
	for p, interfaces := range objects {
		block := interfaces[blockIf]
		dev, _ := block["DeviceNumber"].Value().(uint64)
		if !members[dev] {
			if p == object || interfaces[partIf]["Table"].Value() == object {
				return false, errChanged
			}
			continue
		}
		if swap, ok := interfaces[swapIf]; ok && swap["Active"].Value() != false {
			return false, errSystem
		}
		if filesystem, ok := interfaces[fsIf]; ok {
			points, ok := filesystem["MountPoints"].Value().([][]byte)
			if !ok {
				return false, errTarget
			}
			for _, point := range points {
				if err := mark(string(bytes.TrimSuffix(point, []byte{0}))); err != nil {
					return false, err
				}
			}
		}
	}
	// Include mounts in this process's namespace, even if the daemon has not
	// received its mount event yet. O_EXCL will also catch other namespaces.
	info, err := fs.ReadFile(root, "proc/self/mountinfo")
	if err != nil || len(info) == 0 {
		return false, errTarget
	}
	for line := range strings.Lines(string(info)) {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			return false, errTarget
		}
		dev, err := linuxDeviceNumber(fields[2])
		if err != nil {
			return false, errTarget
		}
		if members[dev] {
			if err := mark(fields[4]); err != nil {
				return false, err
			}
		}
	}
	return mounted, nil
}

func linuxInspect(root fs.FS, objects linuxObjects, object dbus.ObjectPath, protected []uint64) (linuxDisk, error) {
	interfaces := objects[object]
	block := interfaces[blockIf]
	drivePath, _ := block["Drive"].Value().(dbus.ObjectPath)
	drive := objects[drivePath][driveIf]
	raw, _ := block["Device"].Value().([]byte)
	node := string(bytes.TrimSuffix(raw, []byte{0}))
	dev, _ := block["DeviceNumber"].Value().(uint64)
	size, _ := block["Size"].Value().(uint64)
	if !usbNode.MatchString(node) || string(object) != udisksRoot+"/block_devices/"+path.Base(node) ||
		interfaces[partIf] != nil || block["HintSystem"].Value() != false || block["HintIgnore"].Value() != false ||
		block["ReadOnly"].Value() != false || drive["ConnectionBus"].Value() != "usb" ||
		drive["Removable"].Value() != true || drive["MediaAvailable"].Value() != true || drive["Optical"].Value() != false ||
		dev == 0 || size == 0 || size > 1<<63-1 || size%512 != 0 || drive["Size"].Value() != size {
		return linuxDisk{}, errTarget
	}
	seq, members, err := linuxGeometry(root, path.Base(node), dev, size)
	if err != nil {
		return linuxDisk{}, err
	}
	for _, p := range protected {
		if members[p] {
			return linuxDisk{}, errSystem
		}
	}
	mounted, err := linuxMounts(root, objects, object, members)
	if err != nil {
		return linuxDisk{}, err
	}
	vendor, _ := drive["Vendor"].Value().(string)
	model, _ := drive["Model"].Value().(string)
	serial, _ := drive["Serial"].Value().(string)
	name := strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return ' '
		}
		return r
	}, vendor+" "+model)
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = "Memoria USB"
	}
	if len(name) > 80 {
		name = name[:80]
	}
	id := sha256.Sum256([]byte(fmt.Sprintf("linux|%d|%d|%d|%s|%q|%q|%q", dev, seq, size, drivePath, vendor, model, serial)))
	d := Device{ID: fmt.Sprintf("%x", id), Number: int(dev), Name: name, Size: int64(size), Letters: node}
	return linuxDisk{Device: d, object: object, dev: dev, seq: seq, mounted: mounted}, nil
}

func linuxProtected() ([]uint64, error) {
	var protected []uint64
	for _, name := range []string{"/", "/proc/self/exe", "/boot", "/boot/efi", "/home"} {
		var st unix.Stat_t
		err := unix.Stat(name, &st)
		if errors.Is(err, unix.ENOENT) && name != "/" && name != "/proc/self/exe" {
			continue
		}
		if err != nil {
			return nil, errSystem
		}
		protected = append(protected, st.Dev)
	}
	return protected, nil
}

// List has no authorization side effects. Only OpenDevice, in Write, can
// request Polkit approval for the single drive previously confirmed.
func List() ([]Device, error) {
	bus, err := linuxConnect()
	if err != nil {
		return nil, err
	}
	defer bus.Close()
	objects, err := managedObjects(bus)
	if err != nil {
		return nil, err
	}
	protected, err := linuxProtected()
	if err != nil {
		return nil, err
	}
	root := os.DirFS("/")
	devices := []Device{}
	for object, interfaces := range objects {
		if interfaces[blockIf] == nil || interfaces[partIf] != nil {
			continue
		}
		d, err := linuxInspect(root, objects, object, protected)
		if err == nil {
			devices = append(devices, d.Device)
		}
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].Letters < devices[j].Letters })
	return devices, nil
}
