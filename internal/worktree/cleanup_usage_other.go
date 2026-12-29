//go:build !linux && !darwin

package worktree

import "context"

func externalUse(context.Context, string) bool { return true }
