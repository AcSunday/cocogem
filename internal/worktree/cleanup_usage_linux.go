package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

func externalUse(ctx context.Context, root string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	self, err := os.Stat("/proc/self")
	if err != nil {
		return true
	}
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
		procInfo, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return true
		}
		if procInfo.Sys().(*syscall.Stat_t).Uid != self.Sys().(*syscall.Stat_t).Uid {
			continue
		}
		links := []string{"cwd", "exe"}
		files, err := os.ReadDir(filepath.Join(dir, "fd"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return true
		}
		for _, f := range files {
			links = append(links, "fd/"+f.Name())
		}
		for _, link := range links {
			target, err := os.Readlink(filepath.Join(dir, link))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || usingPath(root, target) {
				return true
			}
		}
	}
	return false
}
