package remux

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func requireMediaTools(t *testing.T) mediaTools {
	t.Helper()
	ffmpeg, e1 := exec.LookPath("ffmpeg")
	ffprobe, e2 := exec.LookPath("ffprobe")
	if e1 != nil || e2 != nil {
		t.Skip("ffmpeg and ffprobe must be on PATH for media tests")
	}
	return mediaTools{ffmpeg: ffmpeg, ffprobe: ffprobe}
}

func command(t *testing.T, exe string, args ...string) []byte {
	t.Helper()
	out, err := exec.Command(exe, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", exe, args, err, out)
	}
	return out
}

func fingerprint(t *testing.T, ffmpeg, path, selector string, formatArgs ...string) []byte {
	t.Helper()
	args := []string{"-v", "error", "-nostdin", "-i", path, "-map", selector}
	args = append(args, formatArgs...)
	args = append(args, "-")
	cmd := exec.Command(ffmpeg, args...)
	hash, log := sha256.New(), &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = hash, log
	if err := cmd.Run(); err != nil {
		t.Fatalf("fingerprint %s: %v\n%s", path, err, log)
	}
	return hash.Sum(nil)
}

func streamProperties(t *testing.T, ffprobe, path string) []map[string]any {
	t.Helper()
	data := command(t, ffprobe, "-v", "error", "-show_entries",
		"stream=codec_type,codec_name,width,height,pix_fmt,field_order,sample_aspect_ratio,display_aspect_ratio,r_frame_rate,color_range,color_space,color_transfer,color_primaries,chroma_location,sample_rate,channels,channel_layout,start_time",
		"-of", "json", path)
	var parsed struct{ Streams []map[string]any }
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatal(err)
	}
	for _, s := range parsed.Streams {
		delete(s, "side_data_list") // Newer FFprobe emits this even when no side data fields are selected.
	}
	return parsed.Streams
}

func TestCameraRemux(t *testing.T) {
	m := requireMediaTools(t)
	root := t.TempDir()
	source := filepath.Join(root, "Старая камера", "Клип 01.MOD")
	destination := filepath.Join(root, "MP4", "Клип 01.mp4")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	command(t, m.ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=720x576:rate=25",
		"-f", "lavfi", "-i", "sine=sample_rate=48000:frequency=600",
		"-f", "lavfi", "-i", "sine=sample_rate=48000:frequency=900",
		"-t", "1.5", "-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-vf", "setfield=tff", "-aspect", "16:9", "-bf", "2",
		"-pix_fmt", "yuv420p", "-colorspace", "bt470bg", "-color_primaries", "bt470bg", "-color_trc", "gamma28",
		"-c:a", "ac3", "-ac:a:0", "2", "-f", "vob", source)

	var log bytes.Buffer
	result := Run(context.Background(), Options{Paths: []string{filepath.Dir(source)}, OutDir: filepath.Dir(destination)}, &log, func(e Event) {
		if e.Err != nil {
			t.Log(e.Err)
		}
	})
	if result.Err != nil || result.Succeeded != 1 || result.Failed != 0 {
		t.Fatalf("unexpected result %+v\n%s", result, log.String())
	}
	input, output := streamProperties(t, m.ffprobe, source), streamProperties(t, m.ffprobe, destination)
	if len(input) != 3 || len(output) != 3 {
		t.Fatalf("expected one video and two audio tracks: %v → %v", input, output)
	}
	start := func(m map[string]any) float64 {
		s, _ := m["start_time"].(string)
		result, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatalf("invalid track start time: %v", m)
		}
		delete(m, "start_time")
		return result
	}
	baseIn, baseOut := start(input[0]), start(output[0])
	for i := 1; i < len(input); i++ {
		offsetIn, offsetOut := start(input[i])-baseIn, start(output[i])-baseOut
		if math.Abs(offsetIn-offsetOut) > 1.0/48000 {
			t.Fatalf("track %d A/V sync offset changed: %.6f → %.6f", i, offsetIn, offsetOut)
		}
	}
	if !reflect.DeepEqual(input, output) {
		t.Fatalf("stream properties changed:\n%v\n%v", input, output)
	}
	for i, s := range input {
		selector := fmt.Sprintf("0:%d", i)
		if !bytes.Equal(fingerprint(t, m.ffmpeg, source, selector, "-c", "copy", "-f", "data"),
			fingerprint(t, m.ffmpeg, destination, selector, "-c", "copy", "-f", "data")) {
			t.Fatalf("encoded packets of stream %d changed", i)
		}
		args := []string{"-c:a", "pcm_s16le", "-f", "s16le"}
		if s["codec_type"] == "video" {
			args = []string{"-c:v", "rawvideo", "-threads:v", "1", "-fps_mode", "passthrough", "-f", "rawvideo"}
		}
		if !bytes.Equal(fingerprint(t, m.ffmpeg, source, selector, args...), fingerprint(t, m.ffmpeg, destination, selector, args...)) {
			t.Fatalf("decoded content of stream %d changed", i)
		}
	}
}

func TestMP2Signaling(t *testing.T) {
	m := requireMediaTools(t)
	root := t.TempDir()
	source, destination := filepath.Join(root, "camera.MPG"), filepath.Join(root, "camera.mp4")
	command(t, m.ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=sample_rate=48000", "-t", "1", "-c:v", "mpeg2video", "-c:a", "mp2", "-f", "mpeg", source)
	var log bytes.Buffer
	err := m.convert(context.Background(), job{source, destination}, &log)
	if err != nil {
		if !strings.Contains(err.Error(), "Audio Object Type 33") {
			t.Fatalf("unexpected MP2 muxing error: %v\n%s", err, log.String())
		}
		if _, err := os.Stat(destination); !os.IsNotExist(err) {
			t.Fatalf("mislabeled output was published: %v", err)
		}
		return
	}
	args := []string{"-c:a", "pcm_s16le", "-f", "s16le"}
	if !bytes.Equal(fingerprint(t, m.ffmpeg, source, "0:a", args...), fingerprint(t, m.ffmpeg, destination, "0:a", args...)) {
		t.Fatal("decoded MP2 samples changed")
	}
}

func TestUnmuxableStreamDoesNotLeavePartialOutput(t *testing.T) {
	m := requireMediaTools(t)
	root := t.TempDir()
	source, attachment := filepath.Join(root, "source.mkv"), filepath.Join(root, "attachment.txt")
	destination := filepath.Join(root, "output", "source.mp4")
	testFile(t, attachment, "attachment")
	command(t, m.ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=25",
		"-t", "1", "-c:v", "mpeg2video", "-attach", attachment, "-metadata:s:t", "mimetype=text/plain", source)
	var log bytes.Buffer
	if err := m.convert(context.Background(), job{source, destination}, &log); err == nil || !strings.Contains(err.Error(), "FFmpeg") {
		t.Fatalf("expected strict remuxing failure, got %v\n%s", err, log.String())
	}
	entries, err := os.ReadDir(filepath.Dir(destination))
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed conversion left files: %v (%v)", entries, err)
	}
}
