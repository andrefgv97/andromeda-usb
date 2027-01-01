package usb

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// All Linux discovery data below is synthetic. These tests do not connect to
// the system bus or access the host's block devices or sysfs.
const (
	testObject dbus.ObjectPath = udisksRoot + "/block_devices/sdb"
	testDrive  dbus.ObjectPath = udisksRoot + "/drives/USB_A"
	testPart   dbus.ObjectPath = testObject + "1"
	testBlock                  = "sys/devices/pci0000:00/usb2/2-1/host3/target3:0:0/3:0:0:0/block/sdb/"
)

func linuxFixture() (fstest.MapFS, linuxObjects) {
	root := fstest.MapFS{
		"sys/class/block/sdb":      {Mode: fs.ModeSymlink, Data: []byte("../../" + strings.TrimPrefix(strings.TrimSuffix(testBlock, "/"), "sys/"))},
		testBlock + "holders":      {Mode: fs.ModeDir},
		testBlock + "sdb1/holders": {Mode: fs.ModeDir},
		"proc/self/mountinfo":      {Data: []byte("23 1 8:1 / / rw - ext4 /dev/sda1 rw\n")},
	}
	for name, value := range map[string]string{
		"dev": "8:16", "removable": "1", "ro": "0", "device/type": "0",
		"queue/logical_block_size": "512", "size": "67108864", "diskseq": "9", "sdb1/dev": "8:17",
	} {
		root[testBlock+name] = &fstest.MapFile{Data: []byte(value + "\n")}
	}
	v := dbus.MakeVariant
	objects := linuxObjects{
		testDrive: {driveIf: {
			"Vendor": v("Maker"), "Model": v("Flash\nDrive"), "Serial": v("A"),
			"ConnectionBus": v("usb"), "Removable": v(true), "MediaAvailable": v(true),
			"Optical": v(false), "Size": v(uint64(32 << 30)),
		}},
		testObject: {blockIf: {
			"Drive": v(testDrive), "Device": v([]byte("/dev/sdb\x00")), "DeviceNumber": v(unix.Mkdev(8, 16)),
			"Size": v(uint64(32 << 30)), "HintSystem": v(false), "HintIgnore": v(false), "ReadOnly": v(false),
		}},
		testPart: {
			blockIf: {"Drive": v(testDrive), "Device": v([]byte("/dev/sdb1\x00")), "DeviceNumber": v(unix.Mkdev(8, 17))},
			partIf:  {"Table": v(testObject)}, fsIf: {"MountPoints": v([][]byte{})},
		},
	}
	return root, objects
}

func TestLinuxSelection(t *testing.T) {
	root, objects := linuxFixture()
	d, err := linuxInspect(root, objects, testObject, nil)
	if err != nil || d.Letters != "/dev/sdb" || len(d.ID) != 64 || d.Name != "Maker Flash Drive" || d.seq != 9 || d.mounted {
		t.Fatal(d, err)
	}
	if selected, err := linuxSelected(root, objects, d.Device, nil); err != nil || selected != d {
		t.Fatal(selected, err)
	}
	if _, err := linuxInspect(root, objects, testPart, nil); err == nil {
		t.Fatal("selected a partition")
	}
	for _, dev := range []uint64{unix.Mkdev(8, 16), unix.Mkdev(8, 17)} {
		if _, err := linuxSelected(root, objects, d.Device, []uint64{dev}); !errors.Is(err, errSystem) {
			t.Fatal("accepted source or system disk", err)
		}
	}
	root[testBlock+"diskseq"].Data = []byte("10")
	if _, err := linuxSelected(root, objects, d.Device, nil); !errors.Is(err, errChanged) {
		t.Fatal("accepted a new USB at the same device path", err)
	}
	root[testBlock+"diskseq"].Data = []byte("9")
	objects[testDrive][driveIf]["Serial"] = dbus.MakeVariant("B")
	if _, err := linuxSelected(root, objects, d.Device, nil); !errors.Is(err, errChanged) {
		t.Fatal("accepted a different serial", err)
	}
}

func TestLinuxRejectUnsafeMedia(t *testing.T) {
	for _, tc := range []struct {
		obj        dbus.ObjectPath
		iface, key string
		value      any
	}{
		{testDrive, driveIf, "ConnectionBus", "ata"}, {testDrive, driveIf, "Removable", false},
		{testDrive, driveIf, "Optical", true}, {testDrive, driveIf, "MediaAvailable", false},
		{testObject, blockIf, "Size", uint64(64 << 30)}, {testObject, blockIf, "ReadOnly", true},
		{testObject, blockIf, "HintSystem", true}, {testObject, blockIf, "HintIgnore", true},
		{testObject, blockIf, "Device", []byte("/dev/sdb1")}, {testObject, blockIf, "DeviceNumber", unix.Mkdev(8, 1)},
		{testPart, swapIf, "Active", true}, {testPart, fsIf, "MountPoints", [][]byte{[]byte("/boot/efi\x00")}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			root, objects := linuxFixture()
			if objects[tc.obj][tc.iface] == nil {
				objects[tc.obj][tc.iface] = make(map[string]dbus.Variant)
			}
			objects[tc.obj][tc.iface][tc.key] = dbus.MakeVariant(tc.value)
			if _, err := linuxInspect(root, objects, testObject, nil); err == nil {
				t.Errorf("accepted %s %v", tc.key, tc.value)
			}
		})
	}
	for name, value := range map[string]string{
		"dev": "8:0", "removable": "0", "ro": "1", "device/type": "5",
		"queue/logical_block_size": "4096", "size": "1", "diskseq": "0", "sdb1/dev": "8:16",
		"holders/md0": "active", "sdb1/holders/dm-0": "active",
	} {
		t.Run(name, func(t *testing.T) {
			root, objects := linuxFixture()
			root[testBlock+name] = &fstest.MapFile{Data: []byte(value)}
			if _, err := linuxInspect(root, objects, testObject, nil); err == nil {
				t.Fatal("accepted unsafe kernel state")
			}
		})
	}
}

func TestLinuxRejectMounted(t *testing.T) {
	for _, via := range []string{"udisks", "kernel", "system"} {
		t.Run(via, func(t *testing.T) {
			root, objects := linuxFixture()
			d, err := linuxInspect(root, objects, testObject, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := errMounted
			switch via {
			case "udisks":
				objects[testPart][fsIf]["MountPoints"] = dbus.MakeVariant([][]byte{[]byte("/run/media/test/USB\x00")})
			case "kernel":
				root["proc/self/mountinfo"].Data = []byte("42 5 8:17 / /media/test/USB rw - vfat /dev/sdb1 rw\n")
			case "system":
				root["proc/self/mountinfo"].Data = []byte("42 5 8:16 / / rw - ext4 /dev/sdb rw\n")
				want = errSystem
			}
			if _, err := linuxSelected(root, objects, d.Device, nil); !errors.Is(err, want) {
				t.Fatal(err)
			}
		})
	}
}

func TestLinuxAuthorizationRequest(t *testing.T) {
	msg := linuxRequest(testObject)
	if err := msg.IsValid(); err != nil {
		t.Fatal(err)
	}
	if msg.Flags != dbus.FlagAllowInteractiveAuthorization || msg.Headers[dbus.FieldPath].Value() != testObject ||
		msg.Headers[dbus.FieldInterface].Value() != blockIf || msg.Headers[dbus.FieldMember].Value() != "OpenDevice" ||
		msg.Headers[dbus.FieldDestination].Value() != udisks || msg.Body[0] != "rw" || dbus.SignatureOf(msg.Body...).String() != "sa{sv}" {
		t.Fatal("wrong D-Bus method")
	}
	options := msg.Body[1].(map[string]dbus.Variant)
	if options["flags"].Value() != int32(unix.O_EXCL|unix.O_DIRECT|unix.O_SYNC|unix.O_CLOEXEC) {
		t.Fatal(options)
	}
}

func TestLinuxSourceAndWrongDescriptor(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "fixture.iso")
	if err := os.WriteFile(name, make([]byte, 512), 0600); err != nil {
		t.Fatal(err)
	}
	f, _, err := linuxSource(name, 512)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := linuxCheckFD(f, linuxDisk{}); !errors.Is(err, errChanged) {
		t.Fatal("regular file accepted as a device")
	}
	if _, _, err := linuxSource(name, 1024); err == nil {
		t.Fatal("accepted wrong size")
	}
	link := filepath.Join(dir, "linked.iso")
	if err := os.Symlink(name, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := linuxSource(link, 512); err == nil {
		t.Fatal("accepted symlink")
	}
}
