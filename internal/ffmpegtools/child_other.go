//go:build !windows

package ffmpegtools

import "os/exec"

func HideConsole(*exec.Cmd) {}
