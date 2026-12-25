// Package ffmpegtools resolves FFmpeg and FFprobe as a pair. It can install a
// verified upstream build in the current user's cache without changing PATH.
package ffmpegtools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type Pair struct {
	FFmpeg  string
	FFprobe string
}

type Phase uint8

const (
	Waiting Phase = iota
	Checking
	Downloading
	Unpacking
	Ready
)

type Progress struct {
	Phase
	Received int64
	Total    int64
}

func (p Progress) Percent() int {
	if p.Phase != Downloading || p.Total <= 0 {
		return -1
	}
	return int(min(p.Received, p.Total) * 100 / p.Total)
}

func (p Progress) Message() string {
	switch p.Phase {
	case Waiting:
		return "Ожидание FFmpeg, который загружается другим экземпляром…"
	case Checking:
		return "Поиск сборки FFmpeg…"
	case Downloading:
		return "Загрузка FFmpeg и FFprobe…"
	case Unpacking:
		return "Распаковка FFmpeg…"
	case Ready:
		return "FFmpeg и FFprobe готовы к работе."
	default:
		return ""
	}
}

func Resolve(ctx context.Context, report func(Progress), requireX264, hidden bool) (Pair, error) {
	r := resolver{
		lookup:   exec.LookPath,
		cacheDir: os.UserCacheDir,
		source:   platformSource,
		client: &http.Client{
			Timeout: 20 * time.Minute,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 || req.URL.Scheme != "https" {
					return errors.New("недопустимое перенаправление при загрузке FFmpeg")
				}
				return nil
			},
		},
	}
	if requireX264 {
		r.source = func() (source, error) {
			return platformVariant("gpl")
		}
		r.accept = func(path string) bool {
			cmd := exec.CommandContext(ctx, path, "-hide_banner", "-encoders")
			if hidden {
				HideConsole(cmd)
			}
			out, err := cmd.Output()
			if err != nil {
				return false
			}
			for _, line := range strings.Split(string(out), "\n") {
				if fields := strings.Fields(line); len(fields) > 1 && fields[1] == "libx264" {
					return true
				}
			}
			return false
		}
	}
	return r.resolve(ctx, report)
}

type resolver struct {
	accept   func(string) bool
	lookup   func(string) (string, error)
	cacheDir func() (string, error)
	source   func() (source, error)
	client   *http.Client
}

func (r resolver) resolve(ctx context.Context, report func(Progress)) (Pair, error) {
	if err := ctx.Err(); err != nil {
		return Pair{}, err
	}
	ffmpeg, ffmpegErr := r.lookup("ffmpeg")
	ffprobe, ffprobeErr := r.lookup("ffprobe")
	if ffmpegErr == nil && ffprobeErr == nil && (r.accept == nil || r.accept(ffmpeg)) {
		return Pair{FFmpeg: ffmpeg, FFprobe: ffprobe}, nil
	}
	src, err := r.source()
	if err != nil {
		return Pair{}, err
	}
	cache, err := r.cacheDir()
	if err != nil {
		return Pair{}, fmt.Errorf("не удалось найти пользовательский кэш FFmpeg: %w", err)
	}
	if report == nil {
		report = func(Progress) {}
	}
	pair, err := r.install(ctx, filepath.Join(cache, "mpeg2mp4", "ffmpeg"), src, report)
	if err != nil {
		return Pair{}, fmt.Errorf("не удалось подготовить FFmpeg автоматически: %w. Проверьте подключение и доступ к кэшу либо установите ffmpeg и ffprobe в PATH", err)
	}
	return pair, nil
}

func (r resolver) install(ctx context.Context, base string, src source, report func(Progress)) (Pair, error) {
	dest := filepath.Join(base, src.cacheKey)
	if pair, ok := cachedPair(dest, src.zip); ok {
		return pair, nil
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return Pair{}, err
	}
	lock, waited, err := acquireLock(ctx, filepath.Join(base, src.cacheKey+".lock"), report)
	if err != nil {
		return Pair{}, err
	}
	defer lock.Close() // Closing also releases the OS lock on Linux and Windows.
	if pair, ok := cachedPair(dest, src.zip); ok {
		if waited {
			report(Progress{Phase: Ready})
		}
		return pair, nil
	}

	// This staging path is private to the currently held install lock.
	// Remove anything an interrupted process left here before retrying.
	tmp := filepath.Join(base, ".download-"+src.cacheKey)
	if err := os.RemoveAll(tmp); err != nil {
		return Pair{}, err
	}
	report(Progress{Phase: Checking})
	a, err := src.findAsset(ctx, r.client)
	if err != nil {
		return Pair{}, err
	}
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return Pair{}, err
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, "archive")
	if err := r.download(ctx, archive, a, report); err != nil {
		return Pair{}, err
	}
	report(Progress{Phase: Unpacking})
	binDir := filepath.Join(tmp, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		return Pair{}, err
	}
	if err := unpack(ctx, archive, binDir, a); err != nil {
		return Pair{}, fmt.Errorf("распаковка FFmpeg: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Pair{}, err
	}
	if err := os.RemoveAll(dest); err != nil { // An incomplete cache can only be replaced under the lock.
		return Pair{}, err
	}
	if err := os.Rename(binDir, dest); err != nil {
		return Pair{}, err
	}
	pair, ok := cachedPair(dest, src.zip)
	if !ok {
		return Pair{}, errors.New("распакованный комплект FFmpeg неполон")
	}
	report(Progress{Phase: Ready})
	return pair, nil
}

func cachedPair(dir string, zipped bool) (Pair, bool) {
	suffix := exeSuffix(zipped)
	pair := Pair{
		FFmpeg:  filepath.Join(dir, "ffmpeg"+suffix),
		FFprobe: filepath.Join(dir, "ffprobe"+suffix),
	}
	for _, path := range []string{pair.FFmpeg, pair.FFprobe} {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return Pair{}, false
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
			return Pair{}, false
		}
	}
	return pair, true
}

func acquireLock(ctx context.Context, path string, report func(Progress)) (*os.File, bool, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	waited := false
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		locked, err := tryLock(lock)
		if err != nil {
			lock.Close()
			return nil, waited, err
		}
		if locked {
			return lock, waited, nil
		}
		if !waited {
			report(Progress{Phase: Waiting})
			waited = true
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	lock.Close()
	return nil, waited, ctx.Err()
}

func (r resolver) download(ctx context.Context, dest string, a asset, report func(Progress)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/octet-stream")
	p := Progress{Phase: Downloading, Total: a.bytes}
	report(p)
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("загрузка архива: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("источник FFmpeg вернул HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != a.bytes {
		return errors.New("размер архива FFmpeg не совпадает с ожидаемым")
	}

	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	w := io.MultiWriter(f, hash)
	n, copyErr := io.Copy(w, io.LimitReader(&progressReader{
		reader: resp.Body, progress: p, report: report,
	}, a.bytes+1))
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != a.bytes {
		return errors.New("размер архива FFmpeg не совпадает с ожидаемым")
	}
	if hex.EncodeToString(hash.Sum(nil)) != a.sha256 {
		return errors.New("контрольная сумма SHA-256 архива FFmpeg не совпала")
	}
	return nil
}

type progressReader struct {
	reader   io.Reader
	progress Progress
	report   func(Progress)
	last     int
}

func (r *progressReader) Read(b []byte) (int, error) {
	n, err := r.reader.Read(b)
	r.progress.Received += int64(n)
	pct := r.progress.Percent()
	if pct != r.last {
		r.last = pct
		r.report(r.progress)
	}
	return n, err
}
