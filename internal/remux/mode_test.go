package remux

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncodeModes(t *testing.T) {
	m := requireMediaTools(t)
	if !strings.Contains(string(command(t, m.ffmpeg, "-hide_banner", "-encoders")), " libx264 ") {
		t.Skip("libx264 is required for encoding tests")
	}
	root := t.TempDir()
	source := filepath.Join(root, "Запись с камеры.MOD")
	command(t, m.ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=720x576:rate=25",
		"-f", "lavfi", "-i", "sine=sample_rate=48000:frequency=600",
		"-f", "lavfi", "-i", "sine=sample_rate=48000:frequency=900",
		"-t", "1.5", "-map", "0:v", "-map", "1:a", "-map", "2:a",
		"-c:v", "mpeg2video", "-flags", "+ilme+ildct", "-vf", "setfield=tff", "-aspect", "16:9", "-bf", "2",
		"-pix_fmt", "yuv420p", "-colorspace", "bt470bg", "-color_primaries", "bt470bg", "-color_trc", "gamma28",
		"-c:a", "ac3", "-ac:a:0", "2", "-f", "vob", source)
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	run := func(mode Mode, dir string, cancelCheck bool) (string, Result) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var journal bytes.Buffer
		verified := false
		dest := filepath.Join(root, dir)
		result := Run(ctx, Options{Paths: []string{source}, OutDir: dest, Mode: mode}, &journal, func(e Event) {
			if e.Stage == Verifying {
				verified = true
				if cancelCheck {
					cancel()
				}
			}
			if e.Err != nil {
				t.Log(e.Err)
			}
		})
		if verified != (mode == Lossless) || result.Err != nil || result.Failed != 0 || result.Cancelled != cancelCheck {
			t.Fatalf("mode %q: %+v, verification %v\n%s", mode, result, verified, journal.String())
		}
		return filepath.Join(dest, "Запись с камеры.mp4"), result
	}
	input := streamProperties(t, m.ffprobe, source)
	for _, mode := range []Mode{Compatible, Lossless} {
		t.Run(string(mode), func(t *testing.T) {
			dest, result := run(mode, string(mode), false)
			if result.Succeeded != 1 {
				t.Fatalf("%+v", result)
			}
			output := streamProperties(t, m.ffprobe, dest)
			if len(output) != 3 || output[0]["codec_name"] != "h264" {
				t.Fatalf("tracks: %v", output)
			}
			for _, k := range []string{"width", "height", "field_order", "sample_aspect_ratio", "r_frame_rate", "color_space", "color_primaries", "color_transfer"} {
				if input[0][k] != output[0][k] {
					t.Errorf("%s changed: %v → %v", k, input[0][k], output[0][k])
				}
			}
			for i := 1; i < 3; i++ {
				want := "aac"
				if mode == Lossless {
					want = "ac3"
					selector := fmt.Sprintf("0:a:%d", i-1)
					if !bytes.Equal(fingerprint(t, m.ffmpeg, source, selector, "-c", "copy", "-f", "data"), fingerprint(t, m.ffmpeg, dest, selector, "-c", "copy", "-f", "data")) {
						t.Errorf("audio %d changed", i)
					}
				}
				if output[i]["codec_name"] != want || output[i]["channels"] != input[i]["channels"] {
					t.Errorf("audio %d: %v", i, output[i])
				}
			}
			if mode == Lossless {
				args := []string{"-c:v", "rawvideo", "-threads:v", "1", "-fps_mode", "passthrough", "-f", "rawvideo"}
				if !bytes.Equal(fingerprint(t, m.ffmpeg, source, "0:v", args...), fingerprint(t, m.ffmpeg, dest, "0:v", args...)) {
					t.Fatal("pixels changed")
				}
			} else if err := m.verifyPixels(context.Background(), source, dest, []avStream{{Type: "video"}}, nil); err == nil || !strings.Contains(err.Error(), "отличаются") {
				t.Fatalf("failed to detect different frames: %v", err)
			}
		})
	}
	dest, _ := run(Lossless, "cancel", true)
	if files, err := os.ReadDir(filepath.Dir(dest)); err != nil || len(files) != 0 {
		t.Fatalf("leftover files after cancellation: %v %v", files, err)
	}
	if current, err := os.ReadFile(source); err != nil || !bytes.Equal(current, original) {
		t.Fatal("source changed")
	}
}

func TestInvalidMode(t *testing.T) {
	if _, err := ParseMode("bogus"); err == nil {
		t.Fatal("unknown mode accepted")
	}
}
