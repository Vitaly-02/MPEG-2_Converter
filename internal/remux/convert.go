package remux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type mediaTools struct {
	ffmpeg      string
	ffprobe     string
	hideConsole bool
}

type avStream struct {
	Type  string `json:"codec_type"`
	Codec string `json:"codec_name"`
}

// MPEG program/transport streams may announce audio after the first video
// packets, especially when the video has a high bitrate.
func inputOptions() []string {
	return []string{"-protocol_whitelist", "file", "-probesize", "64000000", "-analyzeduration", "10000000"}
}

func (m mediaTools) probe(ctx context.Context, path string) ([]avStream, error) {
	args := append([]string{"-v", "error"}, inputOptions()...)
	args = append(args, "-show_entries", "stream=codec_type,codec_name", "-of", "json", "-i", path)
	cmd := exec.CommandContext(ctx, m.ffprobe, args...)
	if m.hideConsole {
		hideConsole(cmd)
	}
	data, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, fmt.Errorf("FFprobe: %s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, fmt.Errorf("FFprobe: %w", err)
	}
	var result struct{ Streams []avStream }
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("ответ FFprobe: %w", err)
	}
	av := result.Streams[:0]
	for _, s := range result.Streams {
		if s.Type == "audio" || s.Type == "video" {
			av = append(av, s)
		}
	}
	return av, nil
}

func (m mediaTools) convert(ctx context.Context, j job, log io.Writer) error {
	if _, err := os.Lstat(j.dest); err == nil {
		return fmt.Errorf("файл результата уже существует: %q", j.dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	input, err := m.probe(ctx, j.source)
	if err != nil {
		return err
	}
	mpeg2 := false
	for _, s := range input {
		if s.Type == "video" && s.Codec == "mpeg2video" {
			mpeg2 = true
			break
		}
	}
	if !mpeg2 {
		return errors.New("в файле нет видеодорожки MPEG-2")
	}

	dir := filepath.Dir(j.dest)
	if err = os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".mpeg2mp4-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Close(); err != nil {
		return err
	}

	args := []string{"-hide_banner", "-loglevel", "warning", "-stats", "-nostdin", "-xerror"}
	args = append(args, inputOptions()...)
	args = append(args,
		"-fflags", "+genpts", "-copyts", "-start_at_zero",
		"-i", j.source,
		"-map", "0", "-map_metadata", "0", "-map_chapters", "0",
		"-c", "copy", "-copytb", "1", "-copyinkf",
		"-abort_on", "empty_output+empty_output_stream",
		"-movie_timescale", "90000", "-movflags", "+use_metadata_tags",
		"-f", "mp4", "-y", tmp,
	)
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	if m.hideConsole {
		hideConsole(cmd)
	}
	cmd.Stderr = log
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("FFmpeg не смог перенести все дорожки в MP4 без перекодирования (%w)", err)
	}

	output, err := m.probe(ctx, tmp)
	if err != nil {
		return fmt.Errorf("не удалось проверить результат: %w", err)
	}
	if len(input) != len(output) {
		return fmt.Errorf("число видео- и аудиодорожек изменилось: %d → %d", len(input), len(output))
	}
	for i, s := range input {
		if s == output[i] {
			continue
		}
		if s == (avStream{Type: "audio", Codec: "mp2"}) && output[i].Codec == "mp3" {
			return errors.New("эта сборка FFmpeg помечает звук MP2 в MP4 как MP3; нужна сборка с поддержкой MP2 Audio Object Type 33 в MP4")
		}
		return fmt.Errorf("тип или кодек дорожки %d изменился: %s/%s → %s/%s",
			i+1, s.Type, s.Codec, output[i].Type, output[i].Codec)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err = publish(tmp, j.dest); errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("файл результата уже существует: %q", j.dest)
	}
	return err
}
