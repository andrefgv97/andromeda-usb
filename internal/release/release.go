// Package release downloads the published installers from andrefgv97/andromeda-linux.
package release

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
	X86 = "x86_64"
	ARM = "aarch64"

	repo        = "andrefgv97/andromeda-linux"
	latestURL   = "https://api.github.com/repos/" + repo + "/releases/latest"
	downloadURL = "https://github.com/" + repo + "/releases/download/v"
	maxMetadata = 2 << 20
)

type Manifest struct {
	Name         string `json:"nombre"`
	Version      string `json:"version"`
	Architecture string `json:"arquitectura"`
	File         string `json:"archivo"`
	Size         int64  `json:"tamano"`
	SHA256       string `json:"sha256"`
	Parts        []Part `json:"partes"`
}

type Part struct {
	File   string `json:"archivo"`
	Size   int64  `json:"tamano"`
	SHA256 string `json:"sha256"`
}

var versionPattern = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,8}){1,3}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Supported accepts only the exact architecture identifiers used by the publisher.
func Supported(arch string) bool { return arch == X86 || arch == ARM }

func baseName(version, arch string) string { return "andromeda-linux-" + version + "-" + arch }

func (m Manifest) validate() error {
	if !versionPattern.MatchString(m.Version) || m.Name != "Andromeda Linux" || !Supported(m.Architecture) ||
		m.File != baseName(m.Version, m.Architecture)+".iso" || !digestPattern.MatchString(m.SHA256) ||
		m.Size <= 0 || m.Size > 128<<30 || len(m.Parts) < 1 || len(m.Parts) > 99 {
		return errors.New("el manifiesto de Andromeda Linux no es válido")
	}
	var n int64
	for i, p := range m.Parts {
		if p.File != fmt.Sprintf("%s.part%02d", m.File, i+1) || p.Size <= 0 || p.Size > 2<<30 || !digestPattern.MatchString(p.SHA256) {
			return fmt.Errorf("la parte %d del manifiesto no es válida", i+1)
		}
		n += p.Size
	}
	if n != m.Size {
		return errors.New("la suma de los tamaños de las partes no coincide con la ISO")
	}
	return nil
}

type asset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

func (a asset) matches(size int64, sum string) bool {
	return a.Size == size && a.Digest == "sha256:"+sum
}

var errRateLimit = errors.New("GitHub ha limitado las solicitudes")

var client = &http.Client{
	Timeout: 4 * time.Minute,
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme == "https" && r.URL.User == nil && len(via) < 6 {
			switch r.URL.Host {
			case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
				return nil
			}
		}
		return errors.New("redirección no permitida fuera de GitHub")
	},
}

func request(ctx context.Context, url, byteRange string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Andromeda-USB/1.1")
	if byteRange != "" {
		req.Header.Set("Range", "bytes="+byteRange)
		req.Header.Set("Accept-Encoding", "identity")
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// The temporary URL returned by GitHub contains a signed query string.
		return nil, errors.New("no se pudo conectar con GitHub. Revisa la conexión e inténtalo de nuevo")
	}
	if resp.StatusCode != http.StatusOK && !(byteRange != "" && resp.StatusCode == http.StatusPartialContent) {
		resp.Body.Close()
		if resp.StatusCode == 403 || resp.StatusCode == 429 {
			return nil, fmt.Errorf("%w (HTTP %d). Inténtalo más tarde", errRateLimit, resp.StatusCode)
		}
		return nil, fmt.Errorf("GitHub respondió con HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func metadata(ctx context.Context, url string) ([]byte, error) {
	resp, err := request(ctx, url, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadata+1))
	if err != nil || len(b) > maxMetadata {
		return nil, errors.New("respuesta de GitHub incompleta o demasiado grande")
	}
	return b, nil
}

// Latest pins the requested architecture and release before any parts are fetched.
// A missing architecture is an error, even if the release contains another ISO.
func Latest(ctx context.Context, arch string) (Manifest, error) {
	var zero Manifest
	if !Supported(arch) {
		return zero, errors.New("elige la arquitectura x86_64 o aarch64")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	b, err := metadata(ctx, latestURL)
	if err != nil {
		return zero, err
	}
	var rel struct {
		Tag     string  `json:"tag_name"`
		Draft   bool    `json:"draft"`
		Preview bool    `json:"prerelease"`
		Assets  []asset `json:"assets"`
	}
	if json.Unmarshal(b, &rel) != nil || rel.Draft || rel.Preview || !strings.HasPrefix(rel.Tag, "v") || !versionPattern.MatchString(rel.Tag[1:]) {
		return zero, errors.New("no se pudo identificar la última publicación de Andromeda Linux")
	}
	v := rel.Tag[1:]
	assets := make(map[string]asset)
	for _, a := range rel.Assets {
		if _, exists := assets[a.Name]; exists {
			return zero, errors.New("la publicación contiene nombres de archivo duplicados")
		}
		assets[a.Name] = a
	}
	name := baseName(v, arch) + ".json"
	if _, ok := assets[name]; !ok {
		return zero, fmt.Errorf("la última publicación no incluye el manifiesto %s", arch)
	}
	b, err = metadata(ctx, downloadURL+v+"/"+name)
	if err != nil {
		return zero, err
	}
	var m Manifest
	if !assets[name].matches(int64(len(b)), fmt.Sprintf("%x", sha256.Sum256(b))) ||
		json.Unmarshal(b, &m) != nil || m.Version != v || m.Architecture != arch {
		return zero, errors.New("el manifiesto no coincide con la publicación en GitHub")
	}
	if err = m.validate(); err != nil {
		return zero, err
	}
	for _, p := range m.Parts {
		if !assets[p.File].matches(p.Size, p.SHA256) {
			return zero, fmt.Errorf("%s falta o no coincide con la publicación en GitHub", p.File)
		}
	}
	return m, nil
}
