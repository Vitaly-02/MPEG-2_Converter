package ffmpegtools

import (
	"archive/tar"
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ulikunitz/xz"
)

const maxToolSize = 256 << 20

func unpack(ctx context.Context, archive, dest string, a asset) error {
	suffix := exeSuffix(a.zip)
	paths := map[string]string{
		a.root + "/bin/ffmpeg" + suffix:  "ffmpeg" + suffix,
		a.root + "/bin/ffprobe" + suffix: "ffprobe" + suffix,
	}
	if a.zip {
		return fromZip(ctx, archive, dest, paths)
	}
	return fromTarXZ(ctx, archive, dest, paths)
}

func fromZip(ctx context.Context, archive, dest string, paths map[string]string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		if z != nil {
			z.Close()
		}
		return err
	}
	defer z.Close()
	for _, entry := range z.File {
		name, ok := paths[entry.Name]
		if !ok {
			continue
		}
		if !entry.Mode().IsRegular() || entry.UncompressedSize64 > maxToolSize {
			return fmt.Errorf("некорректный файл %s в архиве FFmpeg", name)
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		err = writeTool(ctx, dest, name, int64(entry.UncompressedSize64), r)
		r.Close()
		if err != nil {
			return err
		}
		delete(paths, entry.Name)
	}
	return requireAllTools(paths)
}

func fromTarXZ(ctx context.Context, archive, dest string, paths map[string]string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	x, err := xz.NewReader(contextReader{ctx, f})
	if err != nil {
		return err
	}
	r := tar.NewReader(x)
	for len(paths) > 0 {
		entry, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name, ok := paths[entry.Name]
		if !ok {
			continue
		}
		if entry.Typeflag != tar.TypeReg {
			return fmt.Errorf("некорректный файл %s в архиве FFmpeg", name)
		}
		if err := writeTool(ctx, dest, name, entry.Size, r); err != nil {
			return err
		}
		delete(paths, entry.Name)
	}
	return requireAllTools(paths)
}

func writeTool(ctx context.Context, dest, name string, size int64, src io.Reader) error {
	if size <= 0 || size > maxToolSize {
		return fmt.Errorf("некорректный размер %s в архиве FFmpeg", name)
	}
	// name is one of two program names, never a path taken from the archive.
	f, err := os.OpenFile(filepath.Join(dest, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(contextReader{ctx, src}, size+1))
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != size {
		return fmt.Errorf("распакованный размер %s не совпадает с ожидаемым", name)
	}
	return nil
}

func requireAllTools(missing map[string]string) error {
	if len(missing) != 0 {
		return errors.New("в архиве нет полного комплекта FFmpeg и FFprobe")
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(buf)
}
