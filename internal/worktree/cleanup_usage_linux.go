package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

func externalUse(ctx context.Context, root string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	uid := uint32(os.Geteuid())
	for _, entry := range entries {
		if ctx.Err() != nil {
			return true
		}
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		dir := filepath.Join("/proc", entry.Name())
		if processMayUse(ctx, func() (bool, error) {
			return inspectProcess(dir, uid, root)
		}) {
			return true
		}
	}
	return ctx.Err() != nil
}

// A concurrent exec or exit can briefly make /proc/<pid>/fd unreadable.
// Recheck only that PID, including its identity and all links. A real user
// of the tree, an inconclusive final scan or cancellation always blocks.
// Under CPU throttling a short exec may stay unreadable through a whole
// scheduler period. Back off for at most 315 ms on that process alone.
func processMayUse(ctx context.Context, inspect func() (bool, error)) bool {
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return true
		}
		busy, err := inspect()
		if busy || err == nil {
			return busy
		}
		if errors.Is(err, os.ErrNotExist) {
			return false
		}
		if attempt >= 6 || !(errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ESRCH)) {
			return true
		}
		select {
		case <-ctx.Done():
			return true
		case <-time.After((5 * time.Millisecond) << attempt):
		}
	}
}

func inspectProcess(dir string, uid uint32, root string) (bool, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	if info.Sys().(*syscall.Stat_t).Uid != uid {
		return false, nil
	}
	files, err := os.ReadDir(filepath.Join(dir, "fd"))
	if err != nil {
		return false, err
	}
	links := []string{"cwd", "exe"}
	for _, f := range files {
		links = append(links, "fd/"+f.Name())
	}
	for _, link := range links {
		target, err := os.Readlink(filepath.Join(dir, link))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if usingPath(root, target) {
			return true, nil
		}
	}
	return false, nil
}
