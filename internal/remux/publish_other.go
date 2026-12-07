//go:build !linux && !windows

package remux

import "os"

func publish(src, dest string) error {
	return os.Link(src, dest)
}
