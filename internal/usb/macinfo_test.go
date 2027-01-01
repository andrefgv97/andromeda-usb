//go:build darwin || linux

package usb

import (
	"encoding/hex"
	"strings"
	"testing"

	"howett.net/plist"
)

// Synthetic diskutil info -plist for a whole USB stick. A whole physical
// device can be writable even when it has no writable filesystem volume.
func macFixture() map[string]any {
	return map[string]any{
		"DeviceIdentifier": "disk4", "DeviceNode": "/dev/disk4", "DeviceTreePath": "IODeviceTree:/test/usb@1",
		"MediaName": "Example USB", "BusProtocol": "USB", "VirtualOrPhysical": "Physical",
		"TotalSize": uint64(32 << 30), "DeviceBlockSize": uint64(512), "Internal": false,
		"OSInternalMedia": false, "SystemImage": false, "ParentWholeDisk": "disk4", "WholeDisk": true,
		"Removable": true, "RemovableMedia": true, "RemovableMediaOrExternalDevice": true,
		"Writable": true, "WritableMedia": true, "WritableVolume": false,
	}
}

func macPlist(t *testing.T, props map[string]any, format int) []byte {
	t.Helper()
	data, err := plist.Marshal(props, format)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMacParseWholeUSB(t *testing.T) {
	props := macFixture()
	d, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), "disk4", "instance A")
	if err != nil {
		t.Fatal(err)
	}
	id, err := hex.DecodeString(d.ID)
	if err != nil || len(id) != 32 || d.Number != 4 || d.Name != "Example USB" || d.Letters != "/dev/disk4" || d.Size != 32<<30 {
		t.Fatal("incorrect identification", d)
	}
	if result, err := parseMacInfo(macPlist(t, props, plist.BinaryFormat), "disk4", "instance A"); err != nil || result != d {
		t.Fatal("different binary and XML identities", result, err)
	}
	// Compatible key aliases must yield exactly the same device.
	props["Whole"], props["DiskSize"] = true, props["TotalSize"]
	delete(props, "WholeDisk")
	delete(props, "TotalSize")
	delete(props, "RemovableMedia")
	if result, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), "disk4", "instance A"); err != nil || result != d {
		t.Fatal("compatible keys changed the identity", result, err)
	}
}

func TestMacRejectUnsafePlist(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"Internal", true}, {"Internal", nil}, {"Internal", "false"}, {"OSInternalMedia", true}, {"OSInternal", true},
		{"ReadOnlyMedia", true}, {"WritableMedia", false}, {"Writable", false}, {"Writable", nil},
		{"Removable", false}, {"RemovableMedia", false}, {"Whole", false}, {"WholeDisk", false}, {"WholeDisk", nil},
		{"SystemImage", true}, {"VirtualOrPhysical", "Virtual"}, {"ParentWholeDisk", "disk2"},
		{"DeviceIdentifier", "disk3"}, {"DeviceIdentifier", "disk4s2"}, {"DeviceNode", "/dev/rdisk4"},
		{"DeviceNode", "/dev/disk4s1"}, {"DeviceTreePath", ""}, {"DeviceTreePath", nil}, {"BusProtocol", "Thunderbolt"},
		{"BusProtocol", "SATA"}, {"BusProtocol", nil}, {"TotalSize", nil}, {"TotalSize", int64(-512)},
		{"TotalSize", int64(0)}, {"TotalSize", int64((32 << 30) + 1)}, {"DiskSize", int64(16 << 30)},
		{"DeviceBlockSize", int64(4096)}, {"DeviceBlockSize", nil},
	} {
		t.Run(tc.key, func(t *testing.T) {
			props := macFixture()
			if tc.value == nil {
				delete(props, tc.key)
			} else {
				props[tc.key] = tc.value
			}
			if got, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), "disk4", "instance A"); err == nil {
				t.Fatalf("accepted %s=%v as %+v", tc.key, tc.value, got)
			}
		})
	}
	props := macFixture()
	delete(props, "Removable")
	delete(props, "RemovableMedia")
	if _, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), "disk4", "instance A"); err == nil {
		t.Fatal("external disk without removable-media evidence accepted")
	}
	for _, bad := range []string{"", "not a plist", "<plist><dict>", "bplist00"} {
		if _, err := parseMacInfo([]byte(bad), "disk4", "instance A"); err == nil {
			t.Fatal("invalid plist accepted")
		}
	}
}

func TestMacRejectUnsafeNames(t *testing.T) {
	for _, name := range []string{"disk0", "disk01", "disk4s1", "rdisk4", "disk100000", "disk4/../disk3", "disk-1", "disk4\n", ""} {
		props := macFixture()
		props["DeviceIdentifier"], props["DeviceNode"], props["ParentWholeDisk"] = name, "/dev/"+name, name
		if _, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), name, "instance A"); err == nil {
			t.Errorf("invalid name %q accepted", name)
		}
	}
}

func TestMacIdentityChanges(t *testing.T) {
	data := macPlist(t, macFixture(), plist.XMLFormat)
	expected, err := parseMacInfo(data, "disk4", "instance A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseMacInfo(data, "disk4", ""); err == nil {
		t.Fatal("missing devfs identity accepted")
	}
	other, err := parseMacInfo(data, "disk4", "instance B")
	if err != nil || other.ID == expected.ID {
		t.Fatal("reused instance", other, err)
	}
	for key, value := range map[string]any{"DeviceTreePath": "IODeviceTree:/test/usb@2", "TotalSize": uint64(16 << 30), "MediaName": "Another USB"} {
		props := macFixture()
		props[key] = value
		got, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), "disk4", "instance A")
		if err != nil || got.ID == expected.ID {
			t.Error("unchanged identity for", key, err)
		}
	}
}

func TestMacSafeDisplayName(t *testing.T) {
	for _, tc := range []struct{ label, want string }{
		{"  Example\n\tUSB  ", "Example USB"}, {"", "Memoria USB"}, {strings.Repeat("a", 128), strings.Repeat("a", 80)},
	} {
		props := macFixture()
		props["MediaName"] = tc.label
		got, err := parseMacInfo(macPlist(t, props, plist.XMLFormat), "disk4", "instance A")
		if err != nil || got.Name != tc.want {
			t.Errorf("unsafe label %q: %v", got.Name, err)
		}
	}
}
