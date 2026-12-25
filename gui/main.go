package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	tk "modernc.org/tk9.0"
	"modernc.org/tk9.0/extensions/eval"

	"mpeg2mp4/internal/remux"
)

//go:embed window.tcl
var layout string

type message struct {
	event  *remux.Event
	result *remux.Result
	log    string
	stats  bool
}

// All widget operations run on the GUI thread. Conversion workers send
// events here instead of calling Tk from another goroutine.
type desktop struct {
	paths    []string
	inbox    chan message
	cancel   context.CancelFunc
	closing  bool
	stopping bool
}

func ui(words ...string) string {
	result, err := eval.Evalv(words...)
	if err != nil {
		panic(fmt.Errorf("%s: %w", words[0], err))
	}
	return result
}

func main() {
	runtime.LockOSThread()
	if err := tk.InitializeExtension("eval"); err != nil {
		log.Fatal(err)
	}
	if _, err := eval.Eval(layout); err != nil {
		info, _ := eval.Evalv("set", "::errorInfo")
		log.Fatalf("%v\n%s", err, info)
	}
	app := &desktop{inbox: make(chan message, 128)}
	bind := func(name string, fn func()) {
		tk.Bind(tk.App, "<<"+name+">>", tk.Command(fn))
	}
	bind("ChooseFiles", app.chooseFiles)
	bind("ChooseFolder", app.chooseFolder)
	bind("RemovePaths", app.removePaths)
	bind("ClearPaths", func() {
		if app.cancel == nil {
			app.paths = nil
			app.render()
		}
	})
	bind("ChooseOutput", app.chooseOutput)
	bind("StartTransfer", app.start)
	bind("StopTransfer", app.stop)
	tk.WmProtocol(tk.App, "WM_DELETE_WINDOW", tk.Command(app.close))
	if _, err := tk.NewTicker(60*time.Millisecond, app.poll); err != nil {
		log.Fatal(err)
	}
	app.add(os.Args[1:]...)
	tk.App.Wait()
}

func (d *desktop) chooseFiles() {
	if d.cancel != nil {
		return
	}
	d.add(tk.GetOpenFile(tk.Parent(tk.App), tk.Title("Добавить видео"),
		tk.Multiple(true), tk.Filetypes([]tk.FileType{{TypeName: "Все файлы", Extensions: []string{"*"}}}))...)
}

func (d *desktop) chooseFolder() {
	if d.cancel == nil {
		d.add(tk.ChooseDirectory(tk.Parent(tk.App), tk.Title("Добавить папку"), tk.Mustexist(true)))
	}
}

func (d *desktop) chooseOutput() {
	if d.cancel != nil {
		return
	}
	path := tk.ChooseDirectory(tk.Parent(tk.App), tk.Title("Папка для MP4"), tk.Mustexist(false))
	if path != "" {
		ui("set", "::ui::mode", "folder")
		ui("set", "::ui::outputDir", filepath.Clean(path))
		ui("::ui::sync")
	}
}

func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func (d *desktop) add(paths ...string) {
	seen := make(map[string]bool, len(d.paths)+len(paths))
	for _, path := range d.paths {
		seen[pathKey(path)] = true
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		if key := pathKey(path); !seen[key] {
			seen[key] = true
			d.paths = append(d.paths, path)
		}
	}
	d.render()
}

func (d *desktop) removePaths() {
	if d.cancel != nil {
		return
	}
	remove := make(map[int]bool)
	for _, value := range strings.Fields(ui("::ui::selection")) {
		if idx, err := strconv.Atoi(value); err == nil {
			remove[idx] = true
		}
	}
	keep := d.paths[:0]
	for i, path := range d.paths {
		if !remove[i] {
			keep = append(keep, path)
		}
	}
	d.paths = keep
	d.render()
}

func (d *desktop) render() {
	rows := make([]string, 0, len(d.paths)+1)
	rows = append(rows, "::ui::sources")
	for _, path := range d.paths {
		tag := "FILE"
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			tag = "DIR "
		}
		rows = append(rows, fmt.Sprintf("%s  │  %s", tag, path))
	}
	ui(rows...)
}

func (d *desktop) start() {
	if d.cancel != nil || len(d.paths) == 0 {
		return
	}
	selected, err := remux.ParseMode(ui("set", "::ui::codecMode"))
	if err != nil {
		ui("::ui::status", err.Error(), "warn")
		return
	}
	options := remux.Options{
		Mode:        selected,
		Paths:       append([]string(nil), d.paths...),
		Recursive:   ui("set", "::ui::recursive") == "1",
		HideConsole: true,
	}
	if ui("set", "::ui::mode") == "folder" {
		options.OutDir = ui("set", "::ui::outputDir")
		if strings.TrimSpace(options.OutDir) == "" {
			ui("::ui::status", "Укажите папку для MP4.", "warn")
			ui("focus", ".work.output.folder.entry")
			return
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	ui("::ui::begin")
	go func() {
		send := func(m message) { d.inbox <- m }
		ffmpegLog := &processLog{send: send}
		result := remux.Run(ctx, options, ffmpegLog, func(e remux.Event) {
			if e.Stage == remux.Finished {
				ffmpegLog.flush()
			}
			send(message{event: &e})
		})
		ffmpegLog.flush()
		send(message{result: &result})
	}()
}

func (d *desktop) stop() {
	if d.cancel == nil || d.stopping {
		return
	}
	d.stopping = true
	d.cancel()
	ui("::ui::stopping")
}

func (d *desktop) close() {
	if d.cancel == nil {
		ui("destroy", ".")
		return
	}
	d.closing = true
	d.stop()
}

func (d *desktop) poll() {
	// Bound work per tick so a noisy subprocess cannot monopolize Tk.
	for i := 0; i < 96; i++ {
		select {
		case m := <-d.inbox:
			switch {
			case m.result != nil:
				d.finish(*m.result)
				return
			case m.event != nil:
				d.onEvent(*m.event)
			case m.stats:
				if !d.stopping {
					ui("set", "::ui::activity", m.log)
				}
			default:
				ui("::ui::line", m.log, "dim")
			}
		default:
			return
		}
	}
}

func (d *desktop) onEvent(e remux.Event) {
	switch e.Stage {
	case remux.PlanningError:
		ui("::ui::line", "Ошибка поиска · "+e.Err.Error(), "warn")
	case remux.SettingUpTools:
		if d.stopping {
			break
		}
		percent := e.Setup.Percent()
		if percent < 0 || e.Setup.Received == 0 {
			ui("::ui::line", e.Setup.Message(), "dim")
		}
		ui("::ui::setup", e.Setup.Message(), strconv.Itoa(percent))
	case remux.Started:
		if !d.stopping {
			ui("::ui::transfer", strconv.Itoa(e.Index-1), strconv.Itoa(e.Total), filepath.Base(e.Source))
		}
		ui("::ui::line", fmt.Sprintf("[%d/%d] %s → %s", e.Index, e.Total, e.Source, e.Dest), "normal")
	case remux.Verifying:
		if !d.stopping {
			ui("::ui::setup", "Проверка всех декодированных кадров…", "-1")
			ui("::ui::line", "Сверка пикселей исходника и MP4 · SHA-256", "dim")
		}
	case remux.Finished:
		ui("::ui::meter", strconv.Itoa(e.Index), strconv.Itoa(e.Total))
		if e.Err != nil {
			ui("::ui::line", "Ошибка · "+e.Err.Error(), "warn")
		} else {
			ui("::ui::line", "Готово · "+e.Dest, "ok")
		}
	}
}

func (d *desktop) finish(result remux.Result) {
	d.cancel()
	d.cancel = nil
	d.stopping = false
	if d.closing {
		ui("destroy", ".")
		return
	}
	if !result.Processing {
		ui("::ui::meter", "0", "1")
	}
	label, tone := "Обработка завершена", "ok"
	switch {
	case result.Cancelled:
		label, tone = "Остановлено", "warn"
	case result.Err != nil:
		label, tone = "Не удалось начать обработку", "warn"
		ui("::ui::line", result.Err.Error(), "warn")
	case result.Failed != 0:
		label, tone = "Обработка завершена с ошибками", "warn"
	}
	summary := fmt.Sprintf("%s   ·   Готово: %d   ·   Ошибок: %d", label, result.Succeeded, result.Failed)
	ui("::ui::finish", summary, tone)
}

// FFmpeg writes periodic stats with carriage returns. Keep these out of the
// journal and show the latest useful values in the activity readout.
type processLog struct {
	send func(message)
	line []byte
}

func (w *processLog) Write(p []byte) (int, error) {
	for _, c := range p {
		switch c {
		case '\r', '\n':
			w.flush()
		default:
			if len(w.line) < 4096 {
				w.line = append(w.line, c)
			}
		}
	}
	return len(p), nil
}

func (w *processLog) flush() {
	line := strings.TrimSpace(strings.ToValidUTF8(string(w.line), "�"))
	w.line = w.line[:0]
	if line == "" {
		return
	}
	if strings.HasPrefix(line, "frame=") {
		parts := make([]string, 0, 3)
		for _, field := range []struct{ key, title string }{{"time=", "Позиция"}, {"speed=", "Скорость"}} {
			if _, value, ok := strings.Cut(line, field.key); ok {
				value, _, _ = strings.Cut(strings.TrimSpace(value), " ")
				if value != "" && value != "N/A" {
					parts = append(parts, field.title+" "+value)
				}
			}
		}
		if len(parts) != 0 {
			w.send(message{stats: true, log: strings.Join(parts, "  ·  ")})
		}
	} else {
		w.send(message{log: line})
	}
}
