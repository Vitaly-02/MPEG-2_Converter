package remux

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func publish(src, dest string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EINVAL), errors.Is(err, unix.EOPNOTSUPP):
		return os.Link(src, dest) // Fallback for older kernels and filesystems with hard links.
	default:
		return &os.LinkError{Op: "rename", Old: src, New: dest, Err: err}
	}
}
