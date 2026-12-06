//go:build !darwin && !linux

package bridge

import "os"

func inodeIdentity(os.FileInfo) string { return "" }
