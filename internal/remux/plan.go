package remux

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type job struct {
	source string
	dest   string
}

func scannedExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mpg", ".mpeg", ".mpe", ".mpeg2", ".mpv", ".mpv2", ".m2v",
		".ps", ".m2p", ".mod", ".tod", ".vob", ".vro", ".ts", ".m2t", ".mts", ".m2ts":
		return true
	}
	return false
}

func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func plan(ctx context.Context, inputs []string, outDir string, recursive bool) ([]job, []error) {
	if outDir != "" {
		var err error
		outDir, err = filepath.Abs(outDir)
		if err != nil {
			return nil, []error{fmt.Errorf("каталог результата: %w", err)}
		}
	}

	var jobs []job
	var errs []error
	seen := make(map[job]bool)
	destinations := make(map[string]int)
	add := func(source, relative string) {
		stem := strings.TrimSuffix(relative, filepath.Ext(relative))
		dest := filepath.Join(outDir, stem+".mp4")
		if outDir == "" {
			dest = strings.TrimSuffix(source, filepath.Ext(source)) + ".mp4"
		}
		key := job{source: pathKey(source), dest: pathKey(dest)}
		if !seen[key] {
			seen[key] = true
			jobs = append(jobs, job{source: source, dest: dest})
			destinations[key.dest]++
		}
	}

	for _, input := range inputs {
		if ctx.Err() != nil {
			break
		}
		root, err := filepath.Abs(input)
		if err != nil {
			errs = append(errs, fmt.Errorf("%q: %w", input, err))
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if info.Mode().IsRegular() {
			add(root, filepath.Base(root))
			continue
		}
		if !info.IsDir() {
			errs = append(errs, fmt.Errorf("%q не является файлом или каталогом", root))
			continue
		}
		// WalkDir does not follow symlinks. Resolve the explicitly chosen
		// directory only, so links inside it cannot make the scan loop.
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil {
				errs = append(errs, walkErr)
				return nil
			}
			if d.IsDir() {
				if path != root && !recursive {
					return filepath.SkipDir
				}
			} else if d.Type().IsRegular() && scannedExtension(d.Name()) {
				relative, err := filepath.Rel(root, path)
				if err != nil {
					errs = append(errs, err)
				} else {
					add(path, relative)
				}
			}
			return nil
		})
		if err != nil && ctx.Err() == nil {
			errs = append(errs, err)
		}
	}

	// Reject all inputs in a collision instead of making the result
	// depend on the order in which the user listed them.
	unique := jobs[:0]
	for _, job := range jobs {
		switch {
		case pathKey(job.source) == pathKey(job.dest):
			errs = append(errs, fmt.Errorf("%q: имя результата совпадает с исходником", job.source))
		case destinations[pathKey(job.dest)] > 1:
			errs = append(errs, fmt.Errorf("%q: несколько файлов претендуют на %q", job.source, job.dest))
		default:
			unique = append(unique, job)
		}
	}
	return unique, errs
}
