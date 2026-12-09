//go:build !unix

package bridge

import "os"

func checkOwnedByCurrentUser(_ os.FileInfo) error { return nil }
