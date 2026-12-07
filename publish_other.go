//go:build !linux && !windows

package main

import "os"

func publish(src, dest string) error {
	return os.Link(src, dest)
}
