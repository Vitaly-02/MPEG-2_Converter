package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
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
	var outDir string
	var recursive bool
	flags.StringVar(&outDir, "o", "", "каталог результата")
	flags.StringVar(&outDir, "out-dir", "", "каталог результата")
	flags.BoolVar(&recursive, "r", false, "обходить подкаталоги")
	flags.BoolVar(&recursive, "recursive", false, "обходить подкаталоги")
	usage := func(w io.Writer) {
		fmt.Fprintln(w, `Использование: mpeg2mp4 [параметры] ПУТЬ [ПУТЬ ...]

Пути могут быть файлами или каталогами. Видео MPEG-2 и все его
дорожки копируются в контейнер MP4 без перекодирования.

  -o, --out-dir КАТАЛОГ  сохранять MP4 в указанный каталог
                         (по умолчанию рядом с исходником)
  -r, --recursive        включить подкаталоги при обходе каталога
  -h, --help             показать справку

Параметры указываются перед путями. Существующие файлы не перезаписываются.`)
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

	jobs, planningErrors := plan(ctx, flags.Args(), outDir, recursive)
	for _, err := range planningErrors {
		fmt.Fprintf(errOut, "Ошибка: %v\n", err)
	}
	if ctx.Err() != nil {
		fmt.Fprintln(errOut, "Прервано.")
		return 130
	}
	if len(jobs) == 0 {
		fmt.Fprintln(errOut, "Нет файлов для обработки.")
		return 1
	}

	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		fmt.Fprintln(errOut, "FFmpeg не найден. Установите ffmpeg и добавьте его в PATH.")
		return 1
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		fmt.Fprintln(errOut, "FFprobe не найден. Установите комплект FFmpeg с ffprobe и добавьте его в PATH.")
		return 1
	}
	converter := mediaTools{ffmpeg: ffmpeg, ffprobe: ffprobe}

	ok, failed := 0, len(planningErrors)
	for i, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		fmt.Fprintf(out, "[%d/%d] %s → %s\n", i+1, len(jobs), job.source, job.dest)
		if err := converter.convert(ctx, job, errOut); err != nil {
			if ctx.Err() != nil {
				break
			}
			fmt.Fprintf(errOut, "Ошибка (%s): %v\n", job.source, err)
			failed++
		} else {
			ok++
		}
	}
	fmt.Fprintf(out, "Готово: %d. Ошибок: %d.\n", ok, failed)
	if ctx.Err() != nil {
		fmt.Fprintln(errOut, "Прервано.")
		return 130
	}
	if failed != 0 {
		return 1
	}
	return 0
}
