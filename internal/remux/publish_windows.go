package remux

import (
	"os"
	"strings"
	"syscall"
)

func publish(src, dest string) error {
	// The paths are absolute. Use Win32's extended path syntax to avoid
	// imposing MAX_PATH on the final rename.
	from, err := movePath(src)
	if err != nil {
		return err
	}
	to, err := movePath(dest)
	if err != nil {
		return err
	}
	if err = syscall.MoveFile(from, to); err != nil {
		return &os.LinkError{Op: "MoveFile", Old: src, New: dest, Err: err}
	}
	return nil
}

func movePath(path string) (*uint16, error) {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return syscall.UTF16PtrFromString(path)
	}
	if strings.HasPrefix(path, `\\`) {
		return syscall.UTF16PtrFromString(`\\?\UNC\` + path[2:])
	}
	return syscall.UTF16PtrFromString(`\\?\` + path)
}
