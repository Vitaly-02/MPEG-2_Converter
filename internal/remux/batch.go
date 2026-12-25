// Package remux implements the shared MPEG-2 to MP4 pipeline for the CLI and desktop app.
package remux

import (
	"context"
	"errors"
	"io"

	"mpeg2mp4/internal/ffmpegtools"
)

type Options struct {
	Mode        Mode
	Paths       []string
	OutDir      string // Empty means next to each source.
	Recursive   bool
	HideConsole bool // Avoid flashing child process windows in the Windows GUI.
}

type Stage uint8

const (
	PlanningError Stage = iota
	SettingUpTools
	Started
	Verifying
	Finished
)

type Event struct {
	Stage
	Source string
	Dest   string
	Index  int // 1-based when processing a file.
	Total  int
	Err    error
	Setup  ffmpegtools.Progress
}

type Result struct {
	Succeeded  int
	Failed     int
	Cancelled  bool
	Processing bool  // At least one job was planned and the tools were available.
	Err        error // Batch could not start.
}

// Run plans a batch and converts it sequentially, continuing after each
// individual failure. notify is called synchronously and may be nil.
func Run(ctx context.Context, options Options, ffmpegLog io.Writer, notify func(Event)) Result {
	if notify == nil {
		notify = func(Event) {}
	}
	if err := options.Mode.Validate(); err != nil {
		return Result{Err: err}
	}
	jobs, planningErrors := plan(ctx, options.Paths, options.OutDir, options.Recursive)
	result := Result{Failed: len(planningErrors)}
	for _, err := range planningErrors {
		notify(Event{Stage: PlanningError, Err: err})
	}
	if ctx.Err() != nil {
		result.Cancelled = true
		return result
	}
	if len(jobs) == 0 {
		result.Err = errors.New("Нет файлов для обработки.")
		return result
	}
	tools, err := ffmpegtools.Resolve(ctx, func(progress ffmpegtools.Progress) {
		notify(Event{Stage: SettingUpTools, Setup: progress})
	}, options.Mode != Copy, options.HideConsole)
	if err != nil {
		if ctx.Err() != nil {
			result.Cancelled = true
		} else {
			result.Err = err
		}
		return result
	}
	converter := mediaTools{mode: options.Mode, ffmpeg: tools.FFmpeg, ffprobe: tools.FFprobe, hideConsole: options.HideConsole}
	result.Processing = true
	for i, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		event := Event{Stage: Started, Source: job.source, Dest: job.dest, Index: i + 1, Total: len(jobs)}
		notify(event)
		converter.verifying = func() {
			check := event
			check.Stage = Verifying
			notify(check)
		}
		event.Err = converter.convert(ctx, job, ffmpegLog)
		if event.Err == nil {
			result.Succeeded++
		} else if ctx.Err() != nil {
			break
		} else {
			result.Failed++
		}
		event.Stage = Finished
		notify(event)
	}
	result.Cancelled = ctx.Err() != nil
	return result
}
