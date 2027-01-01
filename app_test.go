package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"andromeda.usb/internal/release"
	"andromeda.usb/internal/usb"
)

func testApp(t *testing.T) *app {
	t.Helper()
	m := release.Manifest{Architecture: release.X86, File: "andromeda-linux-1.0.2-x86_64.iso", Size: 6229262336, SHA256: strings.Repeat("d", 64), Version: "1.0.2"}
	d := usb.Device{ID: "physical-id", Size: 31000000000, Number: 3, Letters: "D:"}
	return &app{v: view{Arch: release.X86, Dir: t.TempDir(), Manifest: m, Devices: []usb.Device{d}, update: update{Phase: "idle"}}, os: platform{
		latest: func(context.Context, string) (release.Manifest, error) { return m, nil },
		list:   func() ([]usb.Device, error) { return []usb.Device{d}, nil },
		download: func(ctx context.Context, m release.Manifest, dir string, cb func(string, int64, int64)) (string, error) {
			cb("hash", m.Size, m.Size)
			return filepath.Join(dir, m.File), nil
		},
	}}
}
func waitPhase(t *testing.T, a *app, phase string) view {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v := a.snapshot()
		if v.Phase == phase && !v.Scanning {
			return v
		}
		time.Sleep(time.Millisecond * 2)
	}
	t.Fatalf("expected %s, got %+v", phase, a.snapshot())
	return view{}
}
func TestBridgeData(t *testing.T) {
	a := testApp(t)
	state, err := json.Marshal(a.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"phase":"idle"`, `"tamano":6229262336`, `"letters":"D:"`, `"ready":false`} {
		if !strings.Contains(string(state), s) {
			t.Fatal(string(state))
		}
	}
}
func TestReadyOnlyAfterVerification(t *testing.T) {
	a := testApp(t)
	spec := make(chan job, 1)
	finish := make(chan struct{})
	a.os.write = func(j job, cb func(string, int64, int64)) error {
		cb("confirm", 0, 0)
		spec <- j
		<-finish
		cb("write", 0, j.Size)
		cb("verify", j.Size, j.Size)
		return nil
	}
	if a.action("write", "physical-id") == nil {
		t.Fatal("unverified ISO accepted")
	}
	if err := a.action("download", ""); err != nil {
		t.Fatal(err)
	}
	v := waitPhase(t, a, "idle")
	if !v.Ready {
		t.Fatal("verified ISO rejected")
	}
	if a.action("write", "") == nil || a.action("write", "disk0") == nil {
		t.Fatal("unknown target accepted")
	}
	if err := a.action("write", "physical-id"); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, a, "confirm")
	request := <-spec
	if request.Path != filepath.Join(v.Dir, v.Manifest.File) || request.Hash != v.Manifest.SHA256 || request.Size != v.Manifest.Size || request.ID != "physical-id" {
		t.Fatal(request)
	}
	for _, cmd := range []string{"latest", "selectISO", "write", "download", "folder", "again"} {
		if !errors.Is(a.action(cmd, "physical-id"), errBusy) {
			t.Fatal(cmd)
		}
	}
	close(finish)
	waitPhase(t, a, "complete")
	if a.action("write", "physical-id") == nil {
		t.Fatal("automatic repeat allowed")
	}
	if err := a.action("again", ""); err != nil {
		t.Fatal(err)
	}
	v = waitPhase(t, a, "idle")
	if v.Target.ID != "" || !v.Ready {
		t.Fatal(v)
	}
}
func TestAbortAndCorruptSource(t *testing.T) {
	for _, p := range []string{"confirm", "check", "write", "verify"} {
		t.Run(p, func(t *testing.T) {
			a := testApp(t)
			a.v.Ready = true
			a.os.write = func(j job, cb func(string, int64, int64)) error {
				cb(p, 0, 0)
				if p == "confirm" {
					return errCancel
				}
				return errors.New("failure")
			}
			if err := a.action("write", "physical-id"); err != nil {
				t.Fatal(err)
			}
			v := waitPhase(t, a, "idle")
			if v.Ready != (p != "check") || (v.Error == "") != (p == "confirm") {
				t.Fatal(p, v)
			}
		})
	}
}
func TestCancelDownload(t *testing.T) {
	a := testApp(t)
	a.os.download = func(ctx context.Context, m release.Manifest, dir string, cb func(string, int64, int64)) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if err := a.action("download", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.action("cancel", ""); err != nil {
		t.Fatal(err)
	}
	if v := waitPhase(t, a, "idle"); v.Ready || v.Error != "" {
		t.Fatal(v)
	}
}
func TestAmbiguousAndSmallUSB(t *testing.T) {
	a := testApp(t)
	d := a.v.Devices[0]
	if _, err := findDevice([]usb.Device{d, d}, d.ID, 100); err == nil {
		t.Fatal("ambiguous target")
	}
	if _, err := findDevice([]usb.Device{d}, d.ID, d.Size+1); err == nil {
		t.Fatal("image too large")
	}
	d.Size = 8 << 30
	if _, err := findDevice([]usb.Device{d}, d.ID, 100); err == nil {
		t.Fatal("8 GiB target")
	}
}
func TestRescanAndExistingFile(t *testing.T) {
	a := testApp(t)
	if err := os.WriteFile(filepath.Join(a.v.Dir, a.v.Manifest.File), []byte("unverified"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.action("latest", ""); err != nil {
		t.Fatal(err)
	}
	if v := waitPhase(t, a, "idle"); !v.Existing || v.Ready {
		t.Fatal(v)
	}
	a.os.list = func() ([]usb.Device, error) { return nil, errors.New("device not accessible") }
	if err := a.action("refresh", ""); err != nil {
		t.Fatal(err)
	}
	if v := waitPhase(t, a, "idle"); v.ScanError == "" || len(v.Devices) != 0 {
		t.Fatal(v)
	}
}

func TestArchitectureSelection(t *testing.T) {
	a := testApp(t)
	pc := a.v.Manifest
	arm := pc
	arm.Architecture = release.ARM
	arm.File = "andromeda-linux-1.0.2-aarch64.iso"
	arm.Size = 5333975040
	arm.SHA256 = strings.Repeat("e", 64)
	a.v.Ready = true
	a.v.Target = a.v.Devices[0]
	if err := os.WriteFile(filepath.Join(a.v.Dir, pc.File), []byte("pc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.v.Dir, ".andromeda-"+arm.SHA256+".partial"), []byte("arm"), 0600); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	a.os.latest = func(ctx context.Context, arch string) (release.Manifest, error) {
		<-start
		if arch == release.ARM {
			return arm, nil
		}
		return pc, nil
	}
	for _, bad := range []string{"", "arm64", "../x86_64", "x86_64.iso", "nvidia", "AARCH64"} {
		if a.action("selectISO", bad) == nil || !a.snapshot().Ready {
			t.Fatal("invalid selection", bad)
		}
	}
	if err := a.action("selectISO", release.ARM); err != nil {
		t.Fatal(err)
	}
	v := a.snapshot()
	if v.Arch != release.ARM || v.Manifest.File != "" || v.Ready || v.Target.ID != "" || v.Phase != "latest" {
		t.Fatal(v)
	}
	if a.action("write", "physical-id") == nil || !errors.Is(a.action("selectISO", release.X86), errBusy) {
		t.Fatal("stale ISO allowed")
	}
	close(start)
	v = waitPhase(t, a, "idle")
	if v.Ready || !v.Partial || v.Existing || v.Manifest.File != arm.File {
		t.Fatal(v)
	}
	if err := a.action("download", ""); err != nil {
		t.Fatal(err)
	}
	v = waitPhase(t, a, "idle")
	if !v.Ready || v.Manifest.SHA256 != arm.SHA256 {
		t.Fatal(v)
	}
	spec := make(chan job, 1)
	a.os.write = func(j job, cb func(string, int64, int64)) error { spec <- j; return errCancel }
	if err := a.action("write", "physical-id"); err != nil {
		t.Fatal(err)
	}
	v = waitPhase(t, a, "idle")
	j := <-spec
	if j.Hash != arm.SHA256 || j.Path != filepath.Join(v.Dir, arm.File) || j.Size != arm.Size || targetWarning(j.Path) == "" {
		t.Fatal(j)
	}
	if err := a.action("latest", ""); err != nil {
		t.Fatal(err)
	}
	v = waitPhase(t, a, "idle")
	if v.Ready || v.Arch != release.ARM || v.Manifest.File != arm.File {
		t.Fatal(v)
	}
	if err := a.action("selectISO", release.X86); err != nil {
		t.Fatal(err)
	}
	v = waitPhase(t, a, "idle")
	if v.Ready || v.Partial || !v.Existing || v.Manifest.File != pc.File || a.action("write", "physical-id") == nil {
		t.Fatal(v)
	}
}

func TestSelectionFailureDoesNotFallBack(t *testing.T) {
	for _, fail := range []bool{true, false} {
		a := testApp(t)
		a.v.Ready = true
		if fail {
			a.os.latest = func(context.Context, string) (release.Manifest, error) {
				return release.Manifest{}, errors.New("ARM unavailable")
			}
		}
		if err := a.action("selectISO", release.ARM); err != nil {
			t.Fatal(err)
		}
		v := waitPhase(t, a, "idle")
		if v.Error == "" || v.Arch != release.ARM || v.Ready || v.Manifest.File != "" || a.action("download", "") == nil || a.action("write", "physical-id") == nil {
			t.Fatal(v)
		}
	}
}
func TestWorkerImageNames(t *testing.T) {
	for name, want := range map[string]bool{"andromeda-linux-1.0.2-x86_64.iso": true, "andromeda-linux-1.0.2-aarch64.iso": true, "andromeda-linux-1.0-other.iso": false, "andromeda-linux-1.0-aarch64.iso.exe": false, "andromeda-linux-1.0-aarch64Xiso": false, "../andromeda-linux-1.0-x86_64.iso": false} {
		if validImageName(name) != want {
			t.Fatal(name)
		}
	}
}
