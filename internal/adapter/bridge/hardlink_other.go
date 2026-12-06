//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package bridge

import "os"

func hardlinkCountPlatform(os.FileInfo) int { return 1 }
