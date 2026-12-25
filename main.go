package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"mpeg2mp4/internal/remux"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("mpeg2mp4", flag.ContinueOnError)
	flags.SetOutput(errOut)
	var outDir, mode string
	flags.StringVar(&mode, "mode", "copy", "режим конвертации")
	var recursive bool
	flags.StringVar(&outDir, "o", "", "каталог результата")
	flags.StringVar(&outDir, "out-dir", "", "каталог результата")
	flags.BoolVar(&recursive, "r", false, "обходить подкаталоги")
	flags.BoolVar(&recursive, "recursive", false, "обходить подкаталоги")
	usage := func(w io.Writer) {
		fmt.Fprintln(w, `Использование: mpeg2mp4 [параметры] ПУТЬ [ПУТЬ ...]

Пути могут быть файлами или каталогами. Результат — MP4.

  --mode copy            копировать дорожки MPEG-2 без перекодирования (по умолчанию)
  --mode compatible      для монтажа и просмотра (H.264 High + AAC)
  --mode lossless        H.264 без потерь с проверкой кадров, исходный звук

  -o, --out-dir КАТАЛОГ  сохранять MP4 в указанный каталог
                         (по умолчанию рядом с исходником)
  -r, --recursive        включить подкаталоги при обходе каталога
  -h, --help             показать справку

Параметры указываются перед путями. Существующие файлы не перезаписываются.
На Linux и Windows x86-64 недостающий комплект FFmpeg загружается автоматически.`)
	}
	flags.Usage = func() { usage(errOut) }
	// Put explicit help on stdout, but keep syntax diagnostics on stderr.
	var help bool
	flags.BoolVar(&help, "h", false, "")
	flags.BoolVar(&help, "help", false, "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if help {
		usage(out)
		return 0
	}
	if flags.NArg() == 0 {
		usage(errOut)
		return 2
	}

	selected, err := remux.ParseMode(mode)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	options := remux.Options{Mode: selected, Paths: flags.Args(), OutDir: outDir, Recursive: recursive}
	downloading := false
	endDownloadLine := func() {
		if downloading {
			fmt.Fprintln(errOut)
			downloading = false
		}
	}
	result := remux.Run(ctx, options, errOut, func(e remux.Event) {
		switch e.Stage {
		case remux.PlanningError:
			fmt.Fprintf(errOut, "Ошибка: %v\n", e.Err)
		case remux.SettingUpTools:
			if percent := e.Setup.Percent(); percent >= 0 {
				fmt.Fprintf(errOut, "\r%s %3d%% (%.0f МБ)", e.Setup.Message(), percent, float64(e.Setup.Total)/1e6)
				downloading = true
			} else {
				endDownloadLine()
				fmt.Fprintln(errOut, e.Setup.Message())
			}
		case remux.Started:
			fmt.Fprintf(out, "[%d/%d] %s → %s\n", e.Index, e.Total, e.Source, e.Dest)
		case remux.Verifying:
			fmt.Fprintln(errOut, "Проверка всех декодированных кадров…")
		case remux.Finished:
			if e.Err != nil {
				fmt.Fprintf(errOut, "Ошибка (%s): %v\n", e.Source, e.Err)
			}
		}
	})
	endDownloadLine()
	if result.Processing {
		fmt.Fprintf(out, "Готово: %d. Ошибок: %d.\n", result.Succeeded, result.Failed)
	}
	if result.Cancelled {
		fmt.Fprintln(errOut, "Прервано.")
		return 130
	}
	if result.Err != nil {
		fmt.Fprintln(errOut, result.Err)
		return 1
	}
	if result.Failed != 0 {
		return 1
	}
	return 0
}
