//go:build linux || darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"andromeda.usb/internal/release"
	"andromeda.usb/internal/usb"
	"golang.org/x/sys/unix"
)

// The browser gets a one-time, unguessable URL. Trade it for a per-document
// capability. No CORS, external assets, raw paths or caller-supplied URLs.
const desktopBridge = `
history.replaceState(null, '', '/');
window.andromeda = async function(key,cmd,arg) {
  const response=await fetch('/action',{method:'POST',cache:'no-store',credentials:'omit',
    headers:{'Content-Type':'application/json','X-Session':key},body:JSON.stringify({cmd,arg})});
  if (!response.ok) throw new Error('La sesión local se cerró. Abre de nuevo Andromeda USB.');
  const result=await response.json();
  if(result.error) throw new Error(result.error);
  return result.value;
};
`

func desktopHTML(key string) string {
	d := strings.Replace(document(key), "default-src 'none';", "default-src 'none'; connect-src 'self';", 1)
	return strings.Replace(d, `<script nonce="`+key+`">`, `<script nonce="`+key+`">`+desktopBridge, 1)
}

type session struct {
	a                *app
	host, entry, key string
	mu               sync.Mutex
	last             time.Time
	closed           bool
	done             chan struct{}
}

func startSession(a *app, host string) *session {
	return &session{a: a, host: host, entry: "/" + nonce(), key: nonce(), last: time.Now(), done: make(chan struct{})}
}

func (s *session) closeIdle() bool {
	s.a.mu.Lock()
	defer s.a.mu.Unlock()
	if s.a.v.writing() || s.a.v.Phase == "folder" {
		return false
	}
	if s.a.cancel != nil {
		s.a.cancel()
	}
	s.closed = true
	close(s.done)
	return true
}

func (s *session) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || r.Host != s.host || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == s.entry && s.entry != "" {
		s.entry = ""
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, desktopHTML(s.key))
		return
	}
	if r.Method != "POST" || r.URL.Path != "/action" || r.Header.Get("Origin") != "http://"+s.host ||
		r.Header.Get("X-Session") != s.key || r.Header.Get("Content-Type") != "application/json" || s.entry != "" {
		http.NotFound(w, r)
		return
	}
	var msg struct{ Cmd, Arg string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&msg) != nil {
		http.Error(w, "Solicitud no válida", 400)
		return
	}
	s.last = time.Now()
	var value any
	var err error
	switch msg.Cmd {
	case "state":
		value = s.a.snapshot()
	case "notices":
		value = notices()
	case "quit":
		if !s.closeIdle() {
			err = errBusy
		}
	default:
		err = s.a.action(msg.Cmd, msg.Arg)
		value = s.a.snapshot()
	}
	resp := struct {
		Value any    `json:"value"`
		Error string `json:"error,omitempty"`
	}{Value: value}
	if err != nil {
		resp.Error = err.Error()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func localDownload(ctx context.Context, m release.Manifest, dir string, cb func(string, int64, int64)) (string, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return "", err
	}
	need := m.Size
	if st, err := os.Lstat(filepath.Join(dir, m.File)); err == nil && st.Mode().IsRegular() {
		need = 0
	} else if st, err := os.Lstat(filepath.Join(dir, ".andromeda-"+m.SHA256+".partial")); err == nil && st.Mode().IsRegular() {
		need -= st.Size()
	}
	if need > 0 && uint64(need) > uint64(stat.Bavail)*uint64(stat.Bsize) {
		return "", errors.New("espacio insuficiente en la carpeta elegida")
	}
	return release.Download(ctx, m, dir, cb)
}

func writeUnix(j job, cb func(string, int64, int64)) error {
	if !validImageName(filepath.Base(j.Path)) || !filepath.IsAbs(j.Path) {
		return errors.New("imagen no válida")
	}
	ds, err := usb.List()
	if err != nil {
		return err
	}
	d, err := findDevice(ds, j.ID, j.Size)
	if err != nil {
		return err
	}
	cb("confirm", 0, 0)
	text := fmt.Sprintf("¿Borrar todo el contenido de la memoria USB?\n\n%s · %s · %.1f GB\nIdentificador %s\n\nSe grabará %s. Esta acción no se puede deshacer.", d.Name, d.Letters, float64(d.Size)/1e9, strings.ToUpper(d.ID[:8]), filepath.Base(j.Path)) + targetWarning(j.Path)
	if err := confirmErase(text); err != nil {
		return err
	}
	cb("check", 0, j.Size)
	return usb.Write(d, j.Path, j.Size, j.Hash, cb)
}

func launch(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func desktop() error {
	if os.Geteuid() == 0 {
		return errors.New("abre la aplicación desde tu cuenta normal, sin sudo")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	cache = filepath.Join(cache, "andromeda-usb")
	if err = os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	fd, err := unix.Open(filepath.Join(cache, "session.lock"), unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_RDWR|unix.O_CREAT, 0600)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return errors.New("Andromeda USB ya está abierta. Vuelve a su pestaña")
	}
	dir := filepath.Join(home, "Downloads")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	arch := release.X86
	if runtime.GOARCH == "arm64" {
		arch = release.ARM
	}
	a := &app{v: view{Dir: dir, Arch: arch, Platform: runtime.GOOS, NoFolder: !folderSupport()}, os: platform{
		latest: release.Latest, download: localDownload, list: usb.List, write: writeUnix, folder: chooseDir, open: openSystem,
	}}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	s := startSession(a, listener.Addr().String())
	server := http.Server{Handler: s, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 20 * time.Second, MaxHeaderBytes: 8192}
	start := "http://" + s.host + s.entry
	failures := make(chan error, 1)
	go func() { failures <- server.Serve(listener) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	_ = a.action("latest", "")
	_ = a.action("refresh", "")
	stop := a.checkUpdates()
	defer stop()
	fmt.Println("Andromeda USB · Abre este enlace solo en este equipo si no se abre el navegador automáticamente:", start)
	if err = openSystem(start); err != nil {
		return err
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return nil
		case err := <-failures:
			return err
		case <-tick.C:
			s.mu.Lock()
			v := a.snapshot()
			if !s.closed && time.Since(s.last) > 3*time.Minute && (v.Phase == "idle" || v.Phase == "complete") {
				s.closeIdle()
			}
			s.mu.Unlock()
		}
	}
}

func main() {
	if handled, err := workerMode(); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := desktop(); err != nil {
		showFailure(err.Error())
		os.Exit(1)
	}
}
