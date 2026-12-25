package ffmpegtools

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func HideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
