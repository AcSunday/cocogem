package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type procSelf struct {
	uid         uint32
	gid         uint32
	capPrm      string
	capEff      string
	uidMap      string
	attrCurrent string
}

func currentProcSelf() procSelf {
	self := procSelf{
		uid: uint32(os.Geteuid()),
		gid: uint32(os.Getegid()),
	}
	if data, err := os.ReadFile("/proc/self/status"); err == nil {
		parsed := parseProcStatus(data)
		self.capPrm = parsed.capPrm
		self.capEff = parsed.capEff
	}
	if data, err := os.ReadFile("/proc/self/uid_map"); err == nil {
		self.uidMap = strings.TrimSpace(string(data))
	}
	if data, err := os.ReadFile("/proc/self/attr/current"); err == nil {
		self.attrCurrent = strings.TrimSpace(string(data))
	}
	return self
}

type procStatus struct {
	uids   []uint32
	gids   []uint32
	capPrm string
	capEff string
}

func parseProcStatus(data []byte) procStatus {
	var st procStatus
	for line := range strings.SplitSeq(string(data), "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "Uid":
			st.uids = parseIDs(val)
		case "Gid":
			st.gids = parseIDs(val)
		case "CapPrm":
			st.capPrm = val
		case "CapEff":
			st.capEff = val
		}
	}
	return st
}

func parseIDs(val string) []uint32 {
	fields := strings.Fields(val)
	if len(fields) != 4 {
		return nil
	}
	ids := make([]uint32, 4)
	for i, f := range fields {
		n, err := strconv.ParseUint(f, 10, 32)
		if err != nil {
			return nil
		}
		ids[i] = uint32(n)
	}
	return ids
}

func statusUninspectable(data []byte, self procSelf) bool {
	st := parseProcStatus(data)
	for _, id := range st.uids {
		if id != self.uid {
			return true
		}
	}
	for _, id := range st.gids {
		if id != self.gid {
			return true
		}
	}
	if st.capPrm != "" && strings.Trim(st.capPrm, "0") != "" && st.capPrm != self.capPrm {
		return true
	}
	if st.capEff != "" && strings.Trim(st.capEff, "0") != "" && st.capEff != self.capEff {
		return true
	}
	return false
}

func isUninspectableProcess(dir, fdDir string, self procSelf) bool {
	if fdInfo, err := os.Stat(fdDir); err == nil {
		st := fdInfo.Sys().(*syscall.Stat_t)
		if st.Uid != self.uid || st.Gid != self.gid {
			return true
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "status")); err == nil && statusUninspectable(data, self) {
		return true
	}
	if self.uidMap != "" {
		if data, err := os.ReadFile(filepath.Join(dir, "uid_map")); err == nil && strings.TrimSpace(string(data)) != self.uidMap {
			return true
		}
	}
	if self.attrCurrent != "" {
		data, err := os.ReadFile(filepath.Join(dir, "attr", "current"))
		if errors.Is(err, os.ErrPermission) || (err == nil && strings.TrimSpace(string(data)) != self.attrCurrent) {
			return true
		}
	}
	return false
}

func mapsPath(line string) string {
	rest := line
	for range 5 {
		rest = strings.TrimLeft(rest, " \t")
		idx := strings.IndexAny(rest, " \t")
		if idx < 0 {
			return ""
		}
		rest = rest[idx:]
	}
	rest = strings.TrimSpace(rest)
	return strings.TrimSuffix(rest, " (deleted)")
}

func externalUse(ctx context.Context, root string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	self := currentProcSelf()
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
			return inspectProcess(dir, self, root)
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

func inspectProcess(dir string, self procSelf, root string) (bool, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return false, err
	}
	if info.Sys().(*syscall.Stat_t).Uid != self.uid {
		return false, nil
	}
	links := []string{"cwd", "exe", "root"}
	if tasks, err := os.ReadDir(filepath.Join(dir, "task")); err == nil {
		for _, task := range tasks {
			links = append(links, filepath.Join("task", task.Name(), "cwd"))
		}
	}
	if maps, err := os.ReadFile(filepath.Join(dir, "maps")); err == nil {
		for line := range strings.SplitSeq(string(maps), "\n") {
			if p := mapsPath(line); strings.HasPrefix(p, "/") && usingPath(root, p) {
				return true, nil
			}
		}
	}
	fdDir := filepath.Join(dir, "fd")
	files, err := os.ReadDir(fdDir)
	private := false
	if err != nil {
		if errors.Is(err, os.ErrPermission) && isUninspectableProcess(dir, fdDir, self) {
			private = true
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
			if errors.Is(err, os.ErrPermission) && (private || isUninspectableProcess(dir, fdDir, self)) {
				private = true
				continue
			}
			return false, err
		}
		if usingPath(root, target) {
			return true, nil
		}
	}
	return false, nil
}
