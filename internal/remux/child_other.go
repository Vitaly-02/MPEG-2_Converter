//go:build !windows

package remux

import "os/exec"

func hideConsole(*exec.Cmd) {}
