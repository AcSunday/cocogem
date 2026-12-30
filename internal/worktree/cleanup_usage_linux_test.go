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

func TestMapsPathAndStatusUninspectable(t *testing.T) {
	for _, tc := range []struct {
		line string
		want string
	}{
		{"7f1000-7f2000 r-xp 00000000 08:01 123 /usr/lib/libfoo.so", "/usr/lib/libfoo.so"},
		{"7f1000-7f2000 r-xp 00000000 08:01 123 /tmp/my project/app binary", "/tmp/my project/app binary"},
		{"7f1000-7f2000 r-xp 00000000 08:01 123 /tmp/my project/app (deleted)", "/tmp/my project/app"},
		{"55aa00-55bb00 rw-p 00000000 00:00 0 [heap]", "[heap]"},
	} {
		if got := mapsPath(tc.line); got != tc.want {
			t.Errorf("mapsPath(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
	self := procSelf{uid: 1001, gid: 1001, capPrm: "0000000000000000", capEff: "0000000000000000"}
	for _, tc := range []struct {
		name string
		data string
		want bool
	}{
		{"matching creds", "Uid:\t1001\t1001\t1001\t1001\nGid:\t1001\t1001\t1001\t1001\nCapPrm:\t0000000000000000\nCapEff:\t0000000000000000\n", false},
		{"mismatched gid", "Uid:\t1001\t1001\t1001\t1001\nGid:\t1001\t118\t118\t118\nCapPrm:\t0000000000000000\nCapEff:\t0000000000000000\n", true},
		{"mismatched saved uid", "Uid:\t1001\t1001\t0\t1001\nGid:\t1001\t1001\t1001\t1001\nCapPrm:\t0000000000000000\nCapEff:\t0000000000000000\n", true},
		{"elevated cap eff", "Uid:\t1001\t1001\t1001\t1001\nGid:\t1001\t1001\t1001\t1001\nCapPrm:\t0000000000000000\nCapEff:\t0000000000001000\n", true},
	} {
		if got := statusUninspectable([]byte(tc.data), self); got != tc.want {
			t.Errorf("%s: statusUninspectable = %v, want %v", tc.name, got, tc.want)
		}
	}
}
