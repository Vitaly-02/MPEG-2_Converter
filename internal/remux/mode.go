package remux

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"

	"mpeg2mp4/internal/ffmpegtools"
)

type Mode string

// The zero value keeps the original stream-copy behavior for existing callers.
const (
	Copy       Mode = ""
	Compatible Mode = "compatible"
	Lossless   Mode = "lossless"
)

func ParseMode(value string) (Mode, error) {
	if value == "copy" {
		return Copy, nil
	}
	m := Mode(value)
	if m == Copy {
		return Copy, errors.New("укажите режим copy, compatible или lossless")
	}
	return m, m.Validate()
}

func (m Mode) Validate() error {
	switch m {
	case Copy, Compatible, Lossless:
		return nil
	default:
		return fmt.Errorf("неизвестный режим %q. Выберите copy, compatible или lossless", m)
	}
}

func (m Mode) codecArgs(streams []avStream) []string {
	if m == Copy {
		return []string{"-c", "copy", "-copytb", "1", "-copyinkf"}
	}
	// Keep every mapped stream. Override video and, only in compatibility
	// mode, audio. Passthrough prevents frame duplication or dropping.
	args := []string{"-c:s", "copy", "-c:d", "copy", "-c:t", "copy", "-c:v", "libx264", "-preset:v", "medium", "-fps_mode:v", "passthrough"}
	if m == Compatible {
		args = append(args, "-crf:v", "15", "-profile:v", "high", "-pix_fmt:v", "yuv420p",
			"-c:a", "aac", "-b:a", "256k")
	} else {
		// A bare '+' forbids implicit pixel-format conversion.
		args = append(args, "-qp:v", "0", "-pix_fmt:v", "+", "-c:a", "copy")
	}
	index := 0
	for _, stream := range streams {
		if stream.Type != "video" {
			continue
		}
		switch stream.FieldOrder {
		case "tt", "bt", "bb", "tb":
			order := "tff"
			if stream.FieldOrder == "bb" || stream.FieldOrder == "tb" {
				order = "bff"
			}
			n := strconv.Itoa(index)
			args = append(args, "-flags:v:"+n, "+ilme+ildct", "-x264-params:v:"+n, order+"=1:weightp=0")
		}
		index++
	}
	return args
}

func (m Mode) validateStreams(input, output []avStream) error {
	if len(input) != len(output) {
		return fmt.Errorf("число видео- и аудиодорожек изменилось: %d → %d", len(input), len(output))
	}
	for i, s := range input {
		got := output[i]
		want := s.Codec
		switch {
		case s.Type == "video" && m != Copy:
			want = "h264"
			if s.Width != got.Width || s.Height != got.Height || (s.Aspect != "" && s.Aspect != "N/A" && s.Aspect != got.Aspect) {
				return fmt.Errorf("у видеодорожки %d изменились размеры или пропорции кадра", i+1)
			}
			if m == Compatible && (got.PixelFormat != "yuv420p" || got.Profile != "High") {
				return fmt.Errorf("дорожка %d не соответствует H.264 High 8 бит 4:2:0", i+1)
			}
			if m == Lossless && s.PixelFormat != got.PixelFormat {
				return fmt.Errorf("формат пикселей дорожки %d изменился: %s → %s", i+1, s.PixelFormat, got.PixelFormat)
			}
		case s.Type == "audio" && m == Compatible:
			want = "aac"
		}
		if s.Type == got.Type && want == got.Codec {
			continue
		}
		if s.Type == "audio" && want == "mp2" && got.Codec == "mp3" {
			return errors.New("эта сборка FFmpeg помечает звук MP2 в MP4 как MP3. Нужна сборка с поддержкой MP2 Audio Object Type 33 в MP4")
		}
		return fmt.Errorf("дорожка %d: ожидалось %s/%s, получено %s/%s", i+1, s.Type, want, got.Type, got.Codec)
	}
	return nil
}

// Hash the concatenated raw pixels in presentation order. With identical
// dimensions and pixel layout, every frame has the same byte boundaries.
// No decoded frames or growing lists of checksums need to be kept in RAM.
func (m mediaTools) pixelHash(ctx context.Context, path string, index int, log io.Writer) ([]byte, error) {
	args := append([]string{"-v", "error", "-nostdin", "-xerror"}, inputOptions()...)
	args = append(args, "-fflags", "+genpts", "-noautorotate", "-i", path,
		"-map", "0:v:"+strconv.Itoa(index), "-fps_mode", "passthrough",
		"-pix_fmt", "+", "-threads:v", "1", "-c:v", "rawvideo", "-abort_on", "empty_output",
		"-f", "rawvideo", "pipe:1")
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	if m.hideConsole {
		ffmpegtools.HideConsole(cmd)
	}
	h := sha256.New()
	cmd.Stdout, cmd.Stderr = h, log
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("проверка пикселей видеодорожки %d: %w", index+1, err)
	}
	return h.Sum(nil), nil
}

func (m mediaTools) verifyPixels(ctx context.Context, source, output string, streams []avStream, log io.Writer) error {
	index := 0
	for _, stream := range streams {
		if stream.Type != "video" {
			continue
		}
		before, err := m.pixelHash(ctx, source, index, log)
		if err != nil {
			return err
		}
		after, err := m.pixelHash(ctx, output, index, log)
		if err != nil {
			return err
		}
		if !bytes.Equal(before, after) {
			return fmt.Errorf("проверка без потерь не пройдена: декодированные кадры видеодорожки %d отличаются", index+1)
		}
		index++
	}
	return nil
}
