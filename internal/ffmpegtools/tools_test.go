package ffmpegtools

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ulikunitz/xz"
)

func TestPathPairDoesNotTouchCacheOrNetwork(t *testing.T) {
	r := resolver{lookup: func(name string) (string, error) { return "/installed/" + name, nil }}
	pair, err := r.resolve(context.Background(), nil)
	if err != nil || pair != (Pair{"/installed/ffmpeg", "/installed/ffprobe"}) {
		t.Fatalf("got %+v, %v", pair, err)
	}
}

func TestReleaseMetadataUsesAnExactAssetID(t *testing.T) {
	const root = "ffmpeg-master-latest-linux64-lgpl"
	sum := strings.Repeat("12", sha256.Size)
	data := fmt.Sprintf(`{"tag_name":"latest","assets":[
		{"id":15,"name":"%s-shared.tar.xz","state":"uploaded","size":800},
		{"id":42,"name":"%s.tar.xz","state":"uploaded","size":1024,"digest":"sha256:%s",
		 "browser_download_url":"https://example.invalid/floating-archive"}
	]}`, root, root, sum)
	a, err := readReleaseAsset(strings.NewReader(data), root, false)
	if err != nil || a.url != releaseAPI+"/assets/42" || a.sha256 != sum || a.bytes != 1024 {
		t.Fatalf("got %+v, %v", a, err)
	}
	for _, invalid := range []string{
		strings.Replace(data, "sha256:"+sum, "sha256:123", 1),
		strings.Replace(data, "\"size\":1024", "\"size\":536870913", 1),
		strings.Replace(data, "\"id\":42", "\"id\":0", 1),
	} {
		if _, err := readReleaseAsset(strings.NewReader(invalid), root, false); err == nil {
			t.Fatalf("accepted invalid metadata: %s", invalid)
		}
	}
}

func TestInstallAndReuseCompletePair(t *testing.T) {
	for _, zipped := range []bool{false, true} {
		name := "tar.xz"
		if zipped {
			name = "zip"
		}
		t.Run(name, func(t *testing.T) {
			data := testArchive(t, zipped, true)
			var requests atomic.Int32
			r, a, root, server := fixture(t, data, zipped, func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Write(data)
			})
			r.lookup = func(name string) (string, error) {
				if name == "ffmpeg" {
					return "/installed/ffmpeg", nil
				}
				return "", exec.ErrNotFound
			}
			interrupted := filepath.Join(root, ".download-"+a.sha256)
			if err := os.MkdirAll(interrupted, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(interrupted, "archive"), []byte("partial"), 0o600); err != nil {
				t.Fatal(err)
			}
			var events []Progress
			pair, err := r.resolve(context.Background(), func(p Progress) { events = append(events, p) })
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"ffmpeg", "ffprobe"} {
				got, err := os.ReadFile(filepath.Join(root, a.sha256, name+exeSuffix(a.zip)))
				if err != nil || string(got) != name {
					t.Fatalf("%s: %q, %v", name, got, err)
				}
			}
			if len(events) < 5 || events[0].Phase != Checking || events[1].Percent() != 0 ||
				events[len(events)-2].Phase != Unpacking || events[len(events)-1].Phase != Ready {
				t.Fatalf("unexpected progress: %+v", events)
			}
			if err := os.Remove(pair.FFprobe); err != nil {
				t.Fatal(err)
			}
			if repaired, err := r.resolve(context.Background(), nil); err != nil || repaired != pair || requests.Load() != 2 {
				t.Fatalf("cache repair: %+v, %v, %d downloads", repaired, err, requests.Load())
			}
			server.Close()
			if reused, err := r.resolve(context.Background(), nil); err != nil || reused != pair {
				t.Fatalf("offline reuse: %+v, %v", reused, err)
			}
			entries, err := os.ReadDir(filepath.Dir(pair.FFmpeg))
			if err != nil || len(entries) != 2 {
				t.Fatalf("archive files other than the tools were installed: %v, %v", entries, err)
			}
			assertNoTemporaryFiles(t, root)
		})
	}
}

func TestRejectInvalidDownload(t *testing.T) {
	good := testArchive(t, true, true)
	corrupt := bytes.Clone(good)
	corrupt[0] ^= 0xff
	missing := testArchive(t, true, false)
	for _, tc := range []struct {
		name, reason string
		expected     []byte
		response     []byte
	}{
		{"wrong digest", "SHA-256", good, corrupt},
		{"wrong size", "размер", good, good[:len(good)-1]},
		{"missing tool", "полного комплекта", missing, missing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, a, root, _ := fixture(t, tc.expected, true, func(w http.ResponseWriter, _ *http.Request) {
				w.Write(tc.response)
			})
			if _, err := r.resolve(context.Background(), nil); err == nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("got %v, want %s", err, tc.reason)
			}
			if _, err := os.Stat(filepath.Join(root, a.sha256)); !os.IsNotExist(err) {
				t.Fatalf("invalid cache directory was published: %v", err)
			}
			assertNoTemporaryFiles(t, root)
		})
	}
}

func TestConcurrentProcessesShareInstallation(t *testing.T) {
	data := testArchive(t, true, true)
	started, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	r, _, _, _ := fixture(t, data, true, func(w http.ResponseWriter, req *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			w.Write(data)
		case <-req.Context().Done():
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { _, err := r.resolve(ctx, nil); done <- err }()
	waitFor(t, ctx, started)
	waiting := make(chan struct{})
	go func() {
		_, err := r.resolve(ctx, func(p Progress) {
			if p.Phase == Waiting {
				close(waiting)
			}
		})
		done <- err
	}()
	waitFor(t, ctx, waiting)
	close(release)
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("downloaded %d times", requests.Load())
	}
}

func TestCancelDownloadCanRetry(t *testing.T) {
	data := testArchive(t, true, true)
	started := make(chan struct{})
	var requests atomic.Int32
	r, a, root, _ := fixture(t, data, true, func(w http.ResponseWriter, req *http.Request) {
		if requests.Add(1) != 1 {
			w.Write(data)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data[:1])
		w.(http.Flusher).Flush()
		close(started)
		<-req.Context().Done()
	})
	ctx, timeout := context.WithTimeout(context.Background(), 8*time.Second)
	defer timeout()
	job, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.resolve(job, nil); done <- err }()
	waitFor(t, ctx, started)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want cancellation", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := os.Stat(filepath.Join(root, a.sha256)); !os.IsNotExist(err) {
		t.Fatalf("cancelled download was published: %v", err)
	}
	assertNoTemporaryFiles(t, root)
	if _, err := r.resolve(ctx, nil); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func waitFor(t *testing.T, ctx context.Context, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func assertNoTemporaryFiles(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".download-") {
			t.Fatalf("temporary files were left behind: %s", entry.Name())
		}
	}
}

func fixture(t *testing.T, data []byte, zipped bool, handle http.HandlerFunc) (resolver, asset, string, *httptest.Server) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("the automatic installer targets Linux and Windows")
	}
	server := httptest.NewServer(handle)
	t.Cleanup(server.Close)
	a := asset{
		url: server.URL, root: "fixture", sha256: fmt.Sprintf("%x", sha256.Sum256(data)),
		bytes: int64(len(data)), zip: zipped,
	}
	dir := t.TempDir()
	r := resolver{
		lookup:   func(string) (string, error) { return "", exec.ErrNotFound },
		cacheDir: func() (string, error) { return dir, nil },
		source: func() (source, error) {
			return source{cacheKey: a.sha256, zip: zipped, findAsset: func(context.Context, *http.Client) (asset, error) {
				return a, nil
			}}, nil
		},
		client: server.Client(),
	}
	return r, a, filepath.Join(dir, "mpeg2mp4", "ffmpeg"), server
}

func testArchive(t *testing.T, zipped, full bool) []byte {
	t.Helper()
	var data bytes.Buffer
	files := map[string]string{"ffmpeg": "ffmpeg", "ffplay": "ignored"}
	if full {
		files["ffprobe"] = "ffprobe"
	}
	if zipped {
		w := zip.NewWriter(&data)
		for name, contents := range files {
			entry, err := w.Create("fixture/bin/" + name + ".exe")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(entry, contents); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		x, err := (xz.WriterConfig{DictCap: 1 << 12}).NewWriter(&data)
		if err != nil {
			t.Fatal(err)
		}
		w := tar.NewWriter(x)
		for name, contents := range files {
			err := w.WriteHeader(&tar.Header{Name: "fixture/bin/" + name, Mode: 0o700, Size: int64(len(contents))})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, contents); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := x.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return data.Bytes()
}
