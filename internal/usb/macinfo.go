//go:build darwin || linux

package usb

import (
	"crypto/sha256"
	"fmt"
	"howett.net/plist"
	"regexp"
	"strconv"
	"strings"
)

var macDiskName = regexp.MustCompile(`^disk[1-9][0-9]{0,4}$`)

type diskInfo struct {
	DeviceIdentifier, DeviceNode, DeviceTreePath, MediaName, BusProtocol, VirtualOrPhysical string
	DiskSize, TotalSize, DeviceBlockSize                                                    int64
	Internal, Removable, RemovableMedia, Whole, WholeDisk, Writable                         *bool
	WritableMedia                                                                           *bool
	ParentWholeDisk                                                                         string
	ReadOnlyMedia, OSInternal, OSInternalMedia, SystemImage                                 bool
}

func parseMacInfo(encoded []byte, name, instance string) (Device, error) {
	var info diskInfo
	if _, err := plist.Unmarshal(encoded, &info); err != nil {
		return Device{}, err
	}
	yes := func(p *bool) bool { return p != nil && *p }
	removable := info.RemovableMedia
	if removable == nil {
		removable = info.Removable
	}
	if !macDiskName.MatchString(name) || info.DeviceIdentifier != name || info.DeviceNode != "/dev/"+name ||
		info.Internal == nil || *info.Internal || info.OSInternal || info.OSInternalMedia || info.SystemImage || info.ReadOnlyMedia ||
		info.BusProtocol != "USB" || info.DeviceBlockSize != 512 || !yes(removable) || !yes(info.Writable) ||
		(info.WritableMedia != nil && !*info.WritableMedia) ||
		(info.Removable != nil && !*info.Removable) ||
		(info.Whole != nil && !*info.Whole) || (info.WholeDisk != nil && !*info.WholeDisk) ||
		(info.ParentWholeDisk != "" && info.ParentWholeDisk != name) ||
		(info.DiskSize != 0 && info.TotalSize != 0 && info.DiskSize != info.TotalSize) ||
		!(yes(info.Whole) || yes(info.WholeDisk)) || info.DeviceTreePath == "" || instance == "" ||
		(info.VirtualOrPhysical != "" && info.VirtualOrPhysical != "Physical") {
		return Device{}, errTarget
	}
	capacity := info.TotalSize
	if capacity == 0 {
		capacity = info.DiskSize
	}
	if capacity <= 0 || capacity%512 != 0 {
		return Device{}, errTarget
	}
	number, _ := strconv.Atoi(name[4:])
	label := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 32 || r > 126 {
			return ' '
		}
		return r
	}, info.MediaName)), " ")
	if label == "" {
		label = "Memoria USB"
	}
	if len(label) > 80 {
		label = label[:80]
	}
	id := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%q|%d", name, instance, info.DeviceTreePath, label, capacity)))
	return Device{ID: fmt.Sprintf("%x", id), Name: label, Number: number, Letters: info.DeviceNode, Size: capacity}, nil
}
