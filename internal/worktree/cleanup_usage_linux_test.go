package worktree

import (
	"context"
	"os"
	"syscall"
	"testing"
)

func TestProcessVisibilityDuringWorktreeCleanup(t *testing.T) {
	for _, tc := range []struct {
		name           string
		first, next    error
		occupied, hold bool
		calls          int
	}{
		{"briefly inaccessible", syscall.EACCES, nil, false, false, 2},
		{"exited", syscall.ESRCH, os.ErrNotExist, false, false, 2},
		{"busy after exec", syscall.EACCES, nil, true, true, 2},
		{"private process", syscall.EACCES, syscall.EACCES, false, true, 7},
		{"persistent non-dumpable", errNonDumpableFD, errNonDumpableFD, false, false, 7},
		{"unexpected error", syscall.EIO, nil, false, true, 1},
		{"definite user", nil, nil, true, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			hold := processMayUse(t.Context(), func() (bool, error) {
				calls++
				if calls == 1 && tc.first != nil {
					return false, &os.PathError{Op: "open", Path: "fd", Err: tc.first}
				}
				return tc.occupied, tc.next
			})
			if hold != tc.hold || calls != tc.calls {
				t.Fatalf("hold=%v calls=%d", hold, calls)
			}
		})
	}
	t.Run("delayed process exit", func(t *testing.T) {
		calls := 0
		if processMayUse(t.Context(), func() (bool, error) {
			calls++
			if calls <= 3 {
				return false, syscall.EACCES
			}
			return false, os.ErrNotExist
		}) || calls != 4 {
			t.Fatal("a short-lived process blocked cleanup after it exited")
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !processMayUse(ctx, func() (bool, error) {
		cancel()
		return false, syscall.EACCES
	}) {
		t.Fatal("canceled probe permitted cleanup")
	}
}
