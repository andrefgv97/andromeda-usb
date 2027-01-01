// Package selfupdate stages an authenticated GitHub release for the next launch.
// It neither starts the downloaded application nor requests elevated privileges.
package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	repo       = "andrefgv97/andromeda-usb"
	latest     = "https://api.github.com/repos/" + repo + "/releases/latest"
	download   = "https://github.com/" + repo + "/releases/download/"
	maxPackage = 50 << 20
)

var (
	errMetadata = errors.New("la publicación de Andromeda USB no es válida")
	errPackage  = errors.New("el paquete de Andromeda USB no es válido")
	semver      = regexp.MustCompile("^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$")
	digest      = regexp.MustCompile("^sha256:[0-9a-f]{64}$")
)

type asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}
type release struct {
	Tag        string  `json:"tag_name"`
	Draft      *bool   `json:"draft"`
	Prerelease *bool   `json:"prerelease"`
	Assets     []asset `json:"assets"`
}

// Compare canonical decimal components without converting untrusted numbers to int.
func newer(v, current string) bool {
	a, b := strings.Split(v, "."), strings.Split(current, ".")
	for i, n := range a {
		if len(n) != len(b[i]) {
			return len(n) > len(b[i])
		}
		if n != b[i] {
			return n > b[i]
		}
	}
	return false
}

func platform(system, arch string) string {
	switch system + "/" + arch {
	case "windows/amd64":
		return "Windows-x64"
	case "linux/amd64":
		return "Linux-x64"
	case "linux/arm64":
		return "Linux-arm64"
	case "darwin/amd64":
		return "macOS-x64"
	case "darwin/arm64":
		return "macOS-arm64"
	}
	return ""
}

func selectAsset(data []byte, current, target string) (string, asset, error) {
	var r release
	var a asset
	if target == "" || !semver.MatchString(current) || json.Unmarshal(data, &r) != nil ||
		r.Draft == nil || *r.Draft || r.Prerelease == nil || *r.Prerelease ||
		!strings.HasPrefix(r.Tag, "v") || len(r.Tag) > 64 || !semver.MatchString(r.Tag[1:]) {
		return "", a, errMetadata
	}
	v := r.Tag[1:]
	if !newer(v, current) {
		return "", a, nil
	}
	name := "AndromedaUSB-" + v + "-" + target + ".zip"
	for _, item := range r.Assets {
		if item.Name != name {
			continue
		}
		if a.Name != "" || item.URL != download+r.Tag+"/"+name || item.Size <= 0 || item.Size > maxPackage || !digest.MatchString(item.Digest) {
			return "", asset{}, errMetadata
		}
		a = item
	}
	if a.Name == "" {
		return "", a, errMetadata
	}
	return v, a, nil
}

func redirect(req *http.Request, via []*http.Request) error {
	req.Header.Del("Referer")
	u := req.URL
	if len(via) > 0 && len(via) < 5 && via[0].URL.Host == "github.com" && u.Scheme == "https" && u.User == nil &&
		(u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com") {
		return nil
	}
	return http.ErrUseLastResponse
}

// Do not include transport errors in status text. They can contain a signed URL.
func fetch(ctx context.Context, c *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errMetadata
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "Andromeda-USB")
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("no se pudo consultar GitHub para actualizar Andromeda USB")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub respondió con HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, errPackage
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errPackage
	}
	return b, nil
}

func packageFor(ctx context.Context, transport http.RoundTripper, current, target string, report func(string)) (string, []byte, error) {
	client := &http.Client{Transport: transport, Timeout: 90 * time.Second, CheckRedirect: redirect}
	meta, cancel := context.WithTimeout(ctx, 15*time.Second)
	b, err := fetch(meta, client, latest, 1<<20)
	cancel()
	if err != nil {
		return "", nil, err
	}
	v, a, err := selectAsset(b, current, target)
	if err != nil || v == "" {
		return "", nil, err
	}
	report("Descargando Andromeda USB " + v + "…")
	b, err = fetch(ctx, client, a.URL, a.Size)
	if err != nil {
		return "", nil, err
	}
	if int64(len(b)) != a.Size || fmt.Sprintf("sha256:%x", sha256.Sum256(b)) != a.Digest {
		return "", nil, errPackage
	}
	return v, b, nil
}
