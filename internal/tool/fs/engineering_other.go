//go:build !darwin && !linux

package fs

import "os"

func linkCount(os.FileInfo) uint64 { return 1 }
