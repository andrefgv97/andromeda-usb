package selfupdate

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fixture(v, target string, payload []byte) release {
	name := "AndromedaUSB-" + v + "-" + target + ".zip"
	return release{Tag: "v" + v, Draft: new(bool), Prerelease: new(bool), Assets: []asset{{
		Name: name, URL: download + "v" + v + "/" + name, Size: int64(len(payload)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(payload)),
	}}}
}
func TestReleaseSelection(t *testing.T) {
	for _, row := range [][3]string{{"windows", "amd64", "Windows-x64"}, {"linux", "arm64", "Linux-arm64"}, {"linux", "amd64", "Linux-x64"}, {"darwin", "arm64", "macOS-arm64"}, {"darwin", "amd64", "macOS-x64"}} {
		if platform(row[0], row[1]) != row[2] {
			t.Fatalf("platform %v", row)
		}
		b, _ := json.Marshal(fixture("1.10.0", row[2], []byte("test")))
		for current, want := range map[string]string{"1.9.12": "1.10.0", "1.10.0": "", "1.10.1": "", "2.0.0": ""} {
			got, _, err := selectAsset(b, current, row[2])
			if err != nil || got != want {
				t.Fatalf("%s/%s: %q %v", row[2], current, got, err)
			}
		}
	}
	for _, change := range []func(*release){
		func(r *release) { *r.Draft = true },
		func(r *release) { *r.Prerelease = true },
		func(r *release) { r.Prerelease = nil },
		func(r *release) { r.Tag = "v2.0.0-rc.1" },
		func(r *release) { r.Tag = "v2.00.0" },
		func(r *release) { r.Tag = "2.0.0" },
		func(r *release) { r.Tag = "v2.0.0+1" },
		func(r *release) { r.Tag = "v2.0" },
		func(r *release) { r.Assets[0].Digest = "" },
		func(r *release) { r.Assets[0].Digest = "sha256:" + strings.Repeat("x", 64) },
		func(r *release) { r.Assets[0].Size = maxPackage + 1 },
		func(r *release) { r.Assets[0].Size = 0 },
		func(r *release) { r.Assets[0].URL += "?anything" },
		func(r *release) { r.Assets[0].Name += ".exe" },
		func(r *release) { r.Assets = append(r.Assets, r.Assets...) },
	} {
		r := fixture("2.0.0", "Linux-x64", []byte("zip"))
		change(&r)
		b, _ := json.Marshal(r)
		if _, _, err := selectAsset(b, "1.1.0", "Linux-x64"); err == nil {
			t.Errorf("accepted %s", b)
		}
	}
}

type mockTransport func(*http.Request) (*http.Response, error)

func (m mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }

func TestFetch(t *testing.T) {
	r := fixture("2.0.0", "Linux-x64", []byte("package"))
	meta, _ := json.Marshal(r)
	for _, test := range []struct {
		location, body string
		want           bool
	}{
		{"https://release-assets.githubusercontent.com/ok", "package", true},
		{"https://objects.githubusercontent.com/ok", "package", true},
		{"https://release-assets.githubusercontent.com/ok", "wrong!!", false},
		{"https://release-assets.githubusercontent.com/ok", "packag", false},
		{"https://release-assets.githubusercontent.com/ok", "package+", false},
		{"https://objects.githubusercontent.com.other.test/no", "package", false},
		{"https://example.org/no", "package", false},
		{"http://objects.githubusercontent.com/no", "package", false},
		{"https://user@objects.githubusercontent.com/no", "package", false},
	} {
		tr := mockTransport(func(q *http.Request) (*http.Response, error) {
			if q.Header.Get("Authorization") != "" || q.Header.Get("Cookie") != "" || q.Method != "GET" {
				t.Fatal("unexpected request")
			}
			resp := &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: -1, Request: q}
			body := ""
			switch q.URL.String() {
			case latest:
				body = string(meta)
			case r.Assets[0].URL:
				resp.StatusCode = 302
				resp.Header.Set("Location", test.location)
			case "https://release-assets.githubusercontent.com/ok", "https://objects.githubusercontent.com/ok":
				body = test.body
			default:
				t.Fatal("unexpected destination")
			}
			resp.Body = io.NopCloser(strings.NewReader(body))
			return resp, nil
		})
		v, b, err := packageFor(t.Context(), tr, "1.1.0", "Linux-x64", func(string) {})
		if (err == nil) != test.want || (test.want && (v != "2.0.0" || string(b) != "package")) {
			t.Errorf("%+v: %s %v", test, v, err)
		}
	}
}

func sample(t *testing.T, names ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range names {
		h := zip.FileHeader{Name: strings.TrimPrefix(name, "link:")}
		if strings.HasPrefix(name, "link:") {
			h.SetMode(os.ModeSymlink | 0777)
		}
		f, err := w.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte("example")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func TestUnpack(t *testing.T) {
	for _, system := range []string{"windows", "linux", "darwin"} {
		_, exe, permitted := layout(system)
		names := []string{"LEEME.txt", "licencias/test.txt"}
		for name := range permitted {
			names = append(names, name)
		}
		dir := t.TempDir()
		b := sample(t, names...)
		if err := unpack(t.Context(), dir, system, b); err != nil {
			t.Fatal(err)
		}
		for name := range permitted {
			v, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(v) != "example" {
				t.Fatalf("missing %s", name)
			}
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Fatal("unexpected files")
		}
		if err := unpack(t.Context(), dir, system, b); err == nil {
			t.Fatal("overwrote a file")
		}
		for _, extra := range []string{exe, "../evil", "/absolute", "a\\b", "link:licencias/link", "a:stream", contents + "Resources/extra", "other.bin"} {
			if _, err := inspect(sample(t, append(names, extra)...), system); err == nil {
				t.Errorf("accepted %s", extra)
			}
		}
		if _, err := inspect(sample(t, names[:len(names)-1]...), system); err == nil {
			t.Fatal("accepted incomplete package")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := unpack(ctx, t.TempDir(), system, b); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if err := verifyBinary(filepath.Join(dir, exe)); err == nil {
			t.Fatal("accepted non-program")
		}
	}
}
func TestWrongLocation(t *testing.T) {
	if err := Run(t.Context(), "1.1.0", func(string) { t.Fatal("attempted to update a test") }); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "other")
	if err := os.WriteFile(file, []byte("not executable"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := location(file, "linux"); ok {
		t.Fatal("unexpected path")
	}
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(dir, app)
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, ok := location(link, "linux"); ok {
		t.Fatal("symlink followed")
	}
	if err := unpack(t.Context(), dir, "linux", sample(t, app)); err == nil {
		t.Fatal("symlink written")
	}
	if data, _ := os.ReadFile(file); string(data) != "not executable" {
		t.Fatal("symlink target changed")
	}
}
func TestReplaceSimulatedFiles(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "old.txt"), filepath.Join(dir, "new.txt")
	if err := os.WriteFile(a, []byte("v1"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := replace(a, b, first); err == nil || !same(a, first) {
		t.Fatal("missing replacement lost the original")
	}
	if err := os.WriteFile(b, []byte("v2"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := replace(a, b, first); err != nil {
		t.Fatal(err)
	}
	if err := replace(a, b, first); !errors.Is(err, errChanged) {
		t.Fatal("stale updater was not rejected")
	}
	if body, _ := os.ReadFile(a); string(body) != "v2" {
		t.Fatal("wrong content")
	}
}
