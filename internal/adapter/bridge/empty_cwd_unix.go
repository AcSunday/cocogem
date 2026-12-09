//go:build unix

package bridge

import (
	"errors"
	"os"
	"syscall"
)

func checkOwnedByCurrentUser(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if int(stat.Uid) != os.Getuid() {
		return errors.New("fixed empty cwd is not owned by the current user")
	}
	return nil
}
