package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var errNonDumpableFD = errors.New("non-dumpable process fd")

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
		if attempt >= 6 {
			return !errors.Is(err, errNonDumpableFD)
		}
		if !(errors.Is(err, errNonDumpableFD) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ESRCH)) {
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
	links := []string{"cwd", "exe", "root"}
	if tasks, err := os.ReadDir(filepath.Join(dir, "task")); err == nil {
		for _, task := range tasks {
			links = append(links, filepath.Join("task", task.Name(), "cwd"))
		}
	}
	if maps, err := os.ReadFile(filepath.Join(dir, "maps")); err == nil {
		for _, line := range strings.Split(string(maps), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 6 && strings.HasPrefix(fields[5], "/") && usingPath(root, fields[5]) {
				return true, nil
			}
		}
	}
	fdDir := filepath.Join(dir, "fd")
	files, err := os.ReadDir(fdDir)
	nonDumpable := false
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			if fdInfo, statErr := os.Stat(fdDir); statErr == nil && fdInfo.Sys().(*syscall.Stat_t).Uid == 0 {
				nonDumpable = true
			} else {
				return false, err
			}
		} else {
			return false, err
		}
	} else {
		for _, f := range files {
			links = append(links, "fd/"+f.Name())
		}
	}
	for _, link := range links {
		target, err := os.Readlink(filepath.Join(dir, link))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			if nonDumpable && errors.Is(err, os.ErrPermission) {
				continue
			}
			return false, err
		}
		if usingPath(root, target) {
			return true, nil
		}
	}
	if nonDumpable {
		return false, fmt.Errorf("%w: %w", errNonDumpableFD, os.ErrPermission)
	}
	return false, nil
}
