//go:build !linux && !windows

package ffmpegtools

import (
	"errors"
	"os"
)

func tryLock(*os.File) (bool, error) {
	return false, errors.New("блокировка кэша FFmpeg не поддерживается на этой платформе")
}
