package release

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const blockSize = 16 << 20
const lanes = 4

// Fetch an exact byte range. Never append a whole-file 200 response to a prefix.
func fetchBlock(ctx context.Context, url string, dst []byte, off, size int64) error {
	span := fmt.Sprintf("%d-%d", off, off+int64(len(dst))-1)
	resp, err := request(ctx, url, span)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPartialContent {
		if resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %s/%d", span, size) {
			return errors.New("GitHub devolvió un intervalo de bytes incorrecto")
		}
	} else if off != 0 || int64(len(dst)) != size {
		return errors.New("el servidor no admite la descarga por partes")
	}
	if resp.ContentLength >= 0 && resp.ContentLength != int64(len(dst)) {
		return errors.New("el tamaño de un bloque no coincide")
	}
	if _, err = io.ReadFull(resp.Body, dst); err != nil {
		return errors.New("se interrumpió la descarga de un bloque")
	}
	return nil
}

func retryBlock(ctx context.Context, url string, b []byte, off, size int64) error {
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second << (attempt - 1)):
			}
		}
		err = fetchBlock(ctx, url, b, off, size)
		if err == nil || errors.Is(err, errRateLimit) {
			return err
		}
	}
	return err
}

type report func(string, int64, int64)

// A bounded lookahead keeps transfers concurrent, with exactly one sequential
// writer. After interruption, the on-disk length is the available prefix.
func appendPart(ctx context.Context, f *os.File, url string, start, offset, total int64, p Part, progress report) error {
	ctx, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	if _, err := f.Seek(start+offset, io.SeekStart); err != nil {
		return err
	}
	type pending struct {
		data []byte
		done chan error
	}
	queue := make([]pending, 0, lanes)
	next := offset
	launch := func(buf []byte) {
		off := next
		next = min(off+blockSize, p.Size)
		if buf == nil {
			buf = make([]byte, next-off)
		}
		job := pending{buf[:next-off], make(chan error, 1)}
		workers.Go(func() { job.done <- retryBlock(ctx, url, job.data, off, p.Size) })
		queue = append(queue, job)
	}
	for len(queue) < lanes && next < p.Size {
		launch(nil)
	}
	for len(queue) > 0 {
		job := queue[0]
		queue = queue[1:]
		if err := <-job.done; err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := f.Write(job.data); err != nil {
			return fmt.Errorf("no se pudo guardar la descarga. Revisa el espacio libre y usa NTFS o exFAT: %w", err)
		}
		offset += int64(len(job.data))
		progress("download", start+offset, total)
		if next < p.Size {
			launch(job.data)
		}
	}
	return nil
}

func hashSection(ctx context.Context, f *os.File, start, size int64, tick func(int64)) (string, error) {
	r := io.NewSectionReader(f, start, size)
	h := sha256.New()
	b := make([]byte, 2<<20)
	for done := int64(0); done < size; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.ReadFull(r, b[:min(int64(len(b)), size-done)])
		if err != nil {
			return "", err
		}
		h.Write(b[:n])
		done += int64(n)
		if tick != nil {
			tick(done)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func verifyISO(ctx context.Context, f *os.File, m Manifest, progress report) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != m.Size {
		return errors.New("el tamaño de la ISO no coincide")
	}
	progress("hash", 0, m.Size)
	digest, err := hashSection(ctx, f, 0, m.Size, func(done int64) { progress("hash", done, m.Size) })
	if err != nil {
		return err
	}
	if digest != m.SHA256 {
		return errors.New("el SHA-256 de la ISO completa no coincide con el manifiesto")
	}
	return ctx.Err()
}

func assemble(ctx context.Context, f *os.File, m Manifest, progress report) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	length := st.Size()
	if length > m.Size {
		return errors.New("el archivo parcial es más grande de lo previsto. Revisa la carpeta de descarga")
	}
	progress("download", length, m.Size)
	start := int64(0)
	for i, p := range m.Parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		for attempt := 0; ; attempt++ {
			if length < start+p.Size {
				url := downloadURL + m.Version + "/" + p.File
				if err := appendPart(ctx, f, url, start, length-start, m.Size, p, progress); err != nil {
					return fmt.Errorf("parte %d: %w", i+1, err)
				}
				length = start + p.Size
			}
			hash, err := hashSection(ctx, f, start, p.Size, nil)
			if err != nil {
				return fmt.Errorf("no se pudo leer la parte %d: %w", i+1, err)
			}
			if hash == p.SHA256 {
				break
			}
			// A crash can leave an invalid prefix; never trust the resume position alone.
			if err = f.Truncate(start); err != nil {
				return err
			}
			length = start
			progress("download", length, m.Size)
			if attempt >= 1 {
				return fmt.Errorf("el SHA-256 de la parte %d no coincide. Vuelve a intentarlo", i+1)
			}
		}
		start += p.Size
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return verifyISO(ctx, f, m, progress)
}

// Download resumes in a private filename derived from the expected digest. A
// matching ISO already present is verified in place; a different one is preserved.
func Download(ctx context.Context, m Manifest, dir string, progress func(phase string, done, total int64)) (string, error) {
	if err := m.validate(); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if progress == nil {
		progress = func(string, int64, int64) {}
	}
	if dir == "" {
		return "", errors.New("falta la carpeta de descarga")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("no se pudo crear la carpeta: %w", err)
	}
	final := filepath.Join(dir, m.File)
	if st, err := os.Lstat(final); err == nil {
		if !st.Mode().IsRegular() {
			return "", errors.New("ya existe una entrada que no es un archivo normal con el nombre de la ISO")
		}
		f, err := os.Open(final)
		if err != nil {
			return "", err
		}
		defer f.Close()
		if err = verifyISO(ctx, f, m, progress); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("ya existe %s. Muévelo o cámbiale el nombre antes de reintentar. %w", m.File, err)
		}
		return final, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	partial := filepath.Join(dir, ".andromeda-"+m.SHA256+".partial")
	f, err := openPartial(partial)
	if err != nil {
		return "", fmt.Errorf("no se pudo abrir la descarga parcial. Comprueba los permisos y cierra otras instancias de la app. %w", err)
	}
	err = assemble(ctx, f, m, progress)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = publish(partial, final); err != nil {
		return "", fmt.Errorf("no se pudo guardar la ISO verificada en %s: %w", final, err)
	}
	return final, nil
}
