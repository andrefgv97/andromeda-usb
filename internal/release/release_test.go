package release

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func example() Manifest {
	const name = "andromeda-linux-1.2.3-x86_64.iso"
	return Manifest{
		Name: "Andromeda Linux", Architecture: "x86_64", Version: "1.2.3", File: name, Size: 8, SHA256: sum("abcdefgh"),
		Parts: []Part{{name + ".part01", 4, sum("abcd")}, {name + ".part02", 4, sum("efgh")}},
	}
}

type handler func(*http.Request) *http.Response

func (h handler) RoundTrip(r *http.Request) (*http.Response, error) { return h(r), nil }

func fake(t *testing.T, h handler) {
	orig := client
	copy := *client
	copy.Transport = h
	client = &copy
	t.Cleanup(func() { client = orig })
}

func response(status int, s string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), ContentLength: int64(len(s)), Body: io.NopCloser(strings.NewReader(s))}
}

func TestLatest(t *testing.T) {
	m := example()
	jsonName := baseName(m.Version, X86) + ".json"
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	assets := []asset{{jsonName, int64(len(b)), "sha256:" + sum(string(b))}}
	for _, p := range m.Parts {
		assets = append(assets, asset{p.File, p.Size, "sha256:" + p.SHA256})
	}
	preview := false
	fake(t, func(r *http.Request) *http.Response {
		switch r.URL.String() {
		case latestURL:
			body, _ := json.Marshal(map[string]any{"tag_name": "v" + m.Version, "assets": assets, "prerelease": preview})
			return response(200, string(body))
		case downloadURL + m.Version + "/" + jsonName:
			return response(200, string(b))
		}
		return response(404, "")
	})
	got, err := Latest(t.Context(), X86)
	if err != nil || got.SHA256 != m.SHA256 {
		t.Fatal(got, err)
	}
	preview = true
	if _, err = Latest(t.Context(), X86); err == nil {
		t.Fatal("accepted prerelease")
	}
	preview = false
	assets[1].Digest = "sha256:" + sum("tamper")
	if _, err = Latest(t.Context(), X86); err == nil {
		t.Fatal("accepted incorrect part digest")
	}
	assets[1].Digest = ""
	if _, err = Latest(t.Context(), X86); err == nil {
		t.Fatal("accepted missing part digest")
	}
	assets[1].Digest = "sha256:" + m.Parts[0].SHA256
	assets[0].Digest = "sha256:" + sum("bad json")
	if _, err = Latest(t.Context(), X86); err == nil {
		t.Fatal("accepted incorrect manifest digest")
	}
}

// Use the 1.0.2 release layout with tiny, distinct payloads. Nothing is fetched
// from the network, including when an asset for the selected target is absent.
func releaseFiles(t *testing.T) map[string]string {
	t.Helper()
	files := make(map[string]string)
	for arch, data := range map[string]string{"x86_64": "1234", "aarch64": "abc"} {
		base := "andromeda-linux-1.0.2-" + arch
		m := Manifest{
			Name: "Andromeda Linux", Version: "1.0.2", Architecture: arch,
			File: base + ".iso", Size: int64(len(data)), SHA256: sum(data),
		}
		for i := range data {
			name := fmt.Sprintf("%s.part%02d", m.File, i+1)
			files[name] = data[i : i+1]
			m.Parts = append(m.Parts, Part{name, 1, sum(files[name])})
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		files[base+".json"] = string(b)
	}
	return files
}

func serveRelease(t *testing.T, files map[string]string, selected string) {
	t.Helper()
	var assets []asset
	for name, data := range files {
		assets = append(assets, asset{name, int64(len(data)), "sha256:" + sum(data)})
	}
	body, err := json.Marshal(map[string]any{"tag_name": "v1.0.2", "assets": assets})
	if err != nil {
		t.Fatal(err)
	}
	fake(t, func(r *http.Request) *http.Response {
		if r.UserAgent() != "Andromeda-USB/1.1" {
			t.Errorf("unexpected user agent %q", r.UserAgent())
		}
		if r.URL.String() == latestURL {
			return response(200, string(body))
		}
		name, ok := strings.CutPrefix(r.URL.String(), downloadURL+"1.0.2/")
		data, exists := files[name]
		if !ok || !exists || !strings.HasPrefix(name, "andromeda-linux-1.0.2-"+selected+".") {
			t.Errorf("unexpected request for %s", r.URL)
			return response(404, "")
		}
		return response(200, data)
	})
}

func TestSelectArchitecture(t *testing.T) {
	dir := t.TempDir()
	for arch, data := range map[string]string{X86: "1234", ARM: "abc"} {
		t.Run(arch, func(t *testing.T) {
			serveRelease(t, releaseFiles(t), arch)
			m, err := Latest(t.Context(), arch)
			if err != nil {
				t.Fatal(err)
			}
			want := "andromeda-linux-1.0.2-" + arch + ".iso"
			if !Supported(arch) || m.Architecture != arch || m.Version != "1.0.2" || m.File != want || len(m.Parts) != len(data) || m.SHA256 != sum(data) {
				t.Fatalf("incorrect selection: %+v", m)
			}
			path, err := Download(t.Context(), m, dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || filepath.Base(path) != want || string(got) != data {
				t.Fatal(path, string(got), err)
			}
		})
	}
}

func TestRejectUnknownArchitectureBeforeRequest(t *testing.T) {
	fake(t, func(r *http.Request) *http.Response {
		t.Errorf("unexpected request for %s", r.URL)
		return response(404, "")
	})
	for _, arch := range []string{"", "arm64", "ARM", "AARCH64", "amd64", "x86", " x86_64", "x86_64/../aarch64"} {
		if _, err := Latest(t.Context(), arch); err == nil || Supported(arch) {
			t.Errorf("accepted %q", arch)
		}
	}
}

func TestRejectCrossedAssets(t *testing.T) {
	for selected, other := range map[string]string{X86: ARM, ARM: X86} {
		for _, problem := range []string{"missing manifest", "swapped manifest", "mixed part", "swapped bytes", "wrong release"} {
			t.Run(selected+"/"+problem, func(t *testing.T) {
				files := releaseFiles(t)
				base := "andromeda-linux-1.0.2-" + selected
				alt := "andromeda-linux-1.0.2-" + other
				name := base + ".json"
				switch problem {
				case "missing manifest":
					delete(files, name)
				case "swapped manifest":
					// The other architecture's manifest is internally valid and
					// all of its parts exist. It must still be rejected.
					files[name] = files[alt+".json"]
				case "mixed part":
					files[name] = strings.Replace(files[name], base+".iso.part01", alt+".iso.part01", 1)
				case "swapped bytes":
					files[base+".iso.part01"] = files[alt+".iso.part01"]
				case "wrong release":
					files[name] = strings.ReplaceAll(files[name], "1.0.2", "1.0.1")
					for n, data := range files {
						if strings.HasPrefix(n, base+".iso.") {
							files[strings.Replace(n, "1.0.2", "1.0.1", 1)] = data
						}
					}
				}
				serveRelease(t, files, selected)
				if _, err := Latest(t.Context(), selected); err == nil {
					t.Fatal("accepted", problem)
				}
			})
		}
	}
}

func TestResumeRetryVerifyAndReuse(t *testing.T) {
	m := example()
	dir := t.TempDir()
	partial := filepath.Join(dir, ".andromeda-"+m.SHA256+".partial")
	if err := os.WriteFile(partial, []byte("abcdef"), 0600); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	fake(t, func(r *http.Request) *http.Response {
		attempts++
		if !strings.HasSuffix(r.URL.Path, ".part02") || r.Header.Get("Range") != "bytes=2-3" {
			t.Errorf("bad resume %v", r)
		}
		if attempts == 1 {
			return response(503, "")
		}
		resp := response(206, "gh")
		resp.Header.Set("Content-Range", "bytes 2-3/4")
		return resp
	})
	checked := false
	path, err := Download(t.Context(), m, dir, func(phase string, i, n int64) {
		if phase == "hash" && i == n {
			checked = true
		}
	})
	if err != nil || attempts != 2 || !checked {
		t.Fatal(err, attempts, checked)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "abcdefgh" {
		t.Fatal(string(b), err)
	}
	if _, err = os.Stat(partial); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial remained")
	}
	path2, err := Download(t.Context(), m, dir, nil)
	if err != nil || path2 != path || attempts != 2 {
		t.Fatal("did not reuse verified image", err)
	}
}

func TestCancelThenRecoverCorruptPrefix(t *testing.T) {
	m := example()
	dir := t.TempDir()
	fake(t, func(r *http.Request) *http.Response {
		if strings.HasSuffix(r.URL.Path, ".part01") {
			return response(200, "abcd")
		}
		return response(200, "efgh")
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := Download(ctx, m, dir, func(_ string, n, total int64) {
		if n == 4 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	partial := filepath.Join(dir, ".andromeda-"+m.SHA256+".partial")
	b, err := os.ReadFile(partial)
	if err != nil || string(b) != "abcd" {
		t.Fatal("unexpected partial", string(b), err)
	}
	if err = os.WriteFile(partial, []byte("bad!"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Download(t.Context(), m, dir, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRejectCorruption(t *testing.T) {
	for _, which := range []string{"part", "ISO"} {
		t.Run(which, func(t *testing.T) {
			m := example()
			if which == "ISO" {
				m.SHA256 = sum("bad")
			}
			fake(t, func(r *http.Request) *http.Response {
				if which == "part" {
					return response(200, "fake")
				}
				if strings.HasSuffix(r.URL.Path, ".part01") {
					return response(200, "abcd")
				}
				return response(200, "efgh")
			})
			dir := t.TempDir()
			if _, err := Download(t.Context(), m, dir, nil); err == nil || !strings.Contains(err.Error(), "SHA-256") {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(dir, m.File)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("published invalid ISO")
			}
		})
	}
}

func TestInvalidManifest(t *testing.T) {
	for _, mutate := range []func(*Manifest){
		func(m *Manifest) { m.Architecture = "aarch64" },
		func(m *Manifest) { m.File = "../wrong.iso" },
		func(m *Manifest) { m.Parts[1].File = m.Parts[0].File },
		func(m *Manifest) { m.Parts[0].SHA256 = "oops" },
		func(m *Manifest) { m.Parts[0].Size++ },
		func(m *Manifest) { m.Parts = nil },
		func(m *Manifest) { m.Version = "../.." },
	} {
		m := example()
		mutate(&m)
		if m.validate() == nil {
			t.Error("unsafe manifest", m)
		}
	}
}

func TestPreserveExistingFiles(t *testing.T) {
	m := example()
	dir := t.TempDir()
	path := filepath.Join(dir, m.File)
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Download(t.Context(), m, dir, nil); err == nil {
		t.Fatal("accepted existing incorrect file")
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "original" {
		t.Fatal("existing file modified")
	}
	if err = os.Link(path, filepath.Join(dir, "linked")); err != nil {
		t.Skip(err)
	}
	if f, err := openPartial(filepath.Join(dir, "linked")); err == nil {
		f.Close()
		t.Fatal("accepted hardlink")
	}
}

func TestBadRange(t *testing.T) {
	fake(t, func(r *http.Request) *http.Response {
		resp := response(206, "ab")
		resp.Header.Set("Content-Range", "bytes 0-1/4")
		return resp
	})
	if err := fetchBlock(t.Context(), downloadURL+"1.0/x", make([]byte, 2), 2, 4); err == nil {
		t.Fatal("ignored content range")
	}
}

func TestPartialRefusesSymlinksAndConcurrentAccess(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data")
	f, err := openPartial(path)
	if err != nil {
		t.Fatal(err)
	}
	if g, err := openPartial(path); err == nil {
		g.Close()
		f.Close()
		t.Fatal("concurrent access")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "symlink")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	if g, err := openPartial(link); err == nil {
		g.Close()
		t.Fatal("accepted symbolic link")
	}
}

func TestRedirectPolicy(t *testing.T) {
	for _, url := range []string{"http://github.com/file", "https://evil.example/file", "https://github.com.evil.example/file", "https://foo@github.com/file"} {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = client.CheckRedirect(req, nil); err == nil {
			t.Fatalf("allowed redirect %s", url)
		}
	}
}
