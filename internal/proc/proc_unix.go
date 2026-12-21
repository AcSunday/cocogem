//go:build darwin || linux

// Package proc verifies ownership of local child processes across restarts.
package proc

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrNotRunning means the recorded process is gone or no longer matches.
var ErrNotRunning = errors.New("process is not running")

// Identity is a PID plus the facts needed to rule out PID reuse.
type Identity struct {
	PID        int    `json:"pid"`
	PGID       int    `json:"pgid,omitempty"`
	Start      string `json:"start,omitempty"`
	Executable string `json:"executable,omitempty"`
}

// Inspect reads the kernel's process start identity and process group.
func Inspect(pid int) (Identity, error) {
	if pid <= 0 {
		return Identity{}, ErrNotRunning
	}
	command := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "lstart=", "-o", "pgid=", "-o", "stat=")
	command.Env = append(os.Environ(), "LC_ALL=C")
	out, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return Identity{}, ErrNotRunning
		}
		return Identity{}, fmt.Errorf("inspect process %d: %w", pid, err)
	}
	fields := strings.Fields(string(out))
	// lstart is five tokens: Mon Jan  2 15:04:05 2006.
	if len(fields) < 7 {
		return Identity{}, ErrNotRunning
	}
	if strings.HasPrefix(fields[6], "Z") {
		return Identity{}, ErrNotRunning
	}
	pgid, err := strconv.Atoi(fields[5])
	if err != nil {
		return Identity{}, ErrNotRunning
	}
	return Identity{PID: pid, PGID: pgid, Start: strings.Join(fields[:5], " ")}, nil
}

// Self returns the current server's process identity.
func Self() (Identity, error) {
	return Inspect(os.Getpid())
}

// Alive reports whether this exact process instance still exists.
func (id Identity) Alive() bool {
	if id.PID <= 0 {
		return false
	}
	current, err := Inspect(id.PID)
	if err != nil {
		return false
	}
	return current.Start == id.Start
}

type processEntry struct {
	pid   int
	ppid  int
	pgid  int
	stat  string
	start string
}

func listProcesses() ([]processEntry, error) {
	command := exec.Command("ps", "-A", "-o", "pid=", "-o", "ppid=", "-o", "pgid=", "-o", "stat=", "-o", "lstart=")
	command.Env = append(os.Environ(), "LC_ALL=C")
	out, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	entries := []processEntry{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		// pid, ppid, pgid, stat, followed by 5-token lstart.
		if len(fields) < 9 || strings.HasPrefix(fields[3], "Z") {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		pgid, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil || pid <= 0 {
			continue
		}
		entries = append(entries, processEntry{
			pid:   pid,
			ppid:  ppid,
			pgid:  pgid,
			stat:  fields[3],
			start: strings.Join(fields[4:9], " "),
		})
	}
	return entries, nil
}

// GroupMembers lists live, non-zombie processes in one owned process group.
func GroupMembers(pgid int) ([]int, error) {
	if pgid <= 0 {
		return nil, nil
	}
	entries, err := listProcesses()
	if err != nil {
		return nil, fmt.Errorf("inspect process group %d: %w", pgid, err)
	}
	members := []int{}
	for _, entry := range entries {
		if entry.pgid == pgid {
			members = append(members, entry.pid)
		}
	}
	return members, nil
}

// GroupAlive reports whether the recorded group still has live members.
func GroupAlive(pgid int) (bool, error) {
	members, err := GroupMembers(pgid)
	return len(members) > 0, err
}

func indexProcesses(entries []processEntry) (map[int]processEntry, map[int][]int) {
	byPID := make(map[int]processEntry, len(entries))
	children := make(map[int][]int, len(entries))
	for _, e := range entries {
		byPID[e.pid] = e
		children[e.ppid] = append(children[e.ppid], e.pid)
	}
	return byPID, children
}

func walkDescendants(byPID map[int]processEntry, children map[int][]int, seeds []int, rootPID, selfPID int) []Identity {
	visited := make(map[int]bool, len(seeds))
	queue := make([]int, 0, len(seeds))
	enqueue := func(pid int) {
		if pid <= 0 || visited[pid] {
			return
		}
		visited[pid] = true
		queue = append(queue, pid)
	}
	for _, pid := range seeds {
		enqueue(pid)
	}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, child := range children[pid] {
			enqueue(child)
		}
	}
	out := make([]Identity, 0, len(visited))
	for pid := range visited {
		if pid == rootPID || pid == selfPID {
			continue
		}
		e := byPID[pid]
		out = append(out, Identity{PID: e.pid, PGID: e.pgid, Start: e.start})
	}
	return out
}

// Descendants snapshots live, non-zombie descendants of root (and of its owned
// process group when PGID == PID), including processes that created their own
// session or process group.
func Descendants(root Identity) ([]Identity, error) {
	if root.PID <= 0 && root.PGID <= 0 {
		return nil, nil
	}
	entries, err := listProcesses()
	if err != nil {
		return nil, err
	}
	byPID, children := indexProcesses(entries)
	if root.PID > 0 {
		if current, ok := byPID[root.PID]; ok && root.Start != "" && current.start != root.Start {
			return nil, fmt.Errorf("process %d identity no longer matches", root.PID)
		}
	}
	var seeds []int
	if root.PID > 0 {
		if _, ok := byPID[root.PID]; ok {
			seeds = append(seeds, root.PID)
		}
	}
	if root.PGID > 0 && root.PGID == root.PID {
		for _, e := range entries {
			if e.pgid == root.PGID {
				seeds = append(seeds, e.pid)
			}
		}
	}
	return walkDescendants(byPID, children, seeds, root.PID, os.Getpid()), nil
}

// Terminate verifies identity before signaling, then waits for the whole
// recorded group and any verified descendants to exit.
func Terminate(id Identity, grace time.Duration) error {
	return TerminateWithDescendants(id, nil, grace)
}

// TerminateWithDescendants stops id (its group when PGID == PID) together with
// any previously captured and newly discovered verified descendants.
func TerminateWithDescendants(id Identity, extra []Identity, grace time.Duration) error {
	if id.PID <= 0 && id.PGID <= 0 && len(extra) == 0 {
		return nil
	}
	grouped := id.PGID > 0 && id.PGID == id.PID
	selfPID := os.Getpid()
	selfPGID := syscall.Getpgrp()

	targets := map[int]Identity{}
	ownedPGIDs := map[int]Identity{}
	record := func(list []Identity) {
		for _, d := range list {
			if d.PID <= 0 || d.PID == id.PID || d.PID == selfPID {
				continue
			}
			if _, ok := targets[d.PID]; !ok {
				targets[d.PID] = d
			}
			if d.PGID > 0 && d.PGID == d.PID && d.PGID != id.PGID && d.PGID != selfPGID {
				if _, ok := ownedPGIDs[d.PGID]; !ok {
					ownedPGIDs[d.PGID] = d
				}
			}
		}
	}
	record(extra)

	inspectAndCheck := func() ([]processEntry, bool, error) {
		entries, err := listProcesses()
		if err != nil {
			return nil, false, err
		}
		byPID, children := indexProcesses(entries)
		// A live leader with a different start time is a different process; never signal it.
		if id.PID > 0 && id.Start != "" {
			if current, ok := byPID[id.PID]; ok && current.start != id.Start {
				return nil, false, fmt.Errorf("process %d identity no longer matches", id.PID)
			}
		}
		// Discover any descendants spawned from verified live targets or owned groups.
		var seeds []int
		if id.PID > 0 {
			if current, ok := byPID[id.PID]; ok && (id.Start == "" || current.start == id.Start) {
				seeds = append(seeds, id.PID)
			}
		}
		if grouped {
			for _, e := range entries {
				if e.pgid == id.PGID {
					seeds = append(seeds, e.pid)
				}
			}
		}
		for _, t := range targets {
			if current, ok := byPID[t.PID]; ok && (t.Start == "" || current.start == t.Start) {
				seeds = append(seeds, t.PID)
			}
		}
		for pgid, leader := range ownedPGIDs {
			if current, ok := byPID[pgid]; ok && leader.Start != "" && current.start != leader.Start {
				continue
			}
			for _, e := range entries {
				if e.pgid == pgid && e.pid != selfPID {
					seeds = append(seeds, e.pid)
				}
			}
		}
		record(walkDescendants(byPID, children, seeds, id.PID, selfPID))

		alive := false
		if grouped {
			for _, e := range entries {
				if e.pgid == id.PGID && e.pid != selfPID {
					alive = true
					break
				}
			}
		} else if id.PID > 0 {
			if current, ok := byPID[id.PID]; ok && (id.Start == "" || current.start == id.Start) {
				alive = true
			}
		}
		if !alive {
			for _, t := range targets {
				if current, ok := byPID[t.PID]; ok && (t.Start == "" || current.start == t.Start) {
					alive = true
					break
				}
			}
		}
		if !alive {
			for pgid, leader := range ownedPGIDs {
				if current, ok := byPID[pgid]; ok && leader.Start != "" && current.start != leader.Start {
					continue
				}
				for _, e := range entries {
					if e.pgid == pgid && e.pid != selfPID {
						alive = true
						break
					}
				}
				if alive {
					break
				}
			}
		}
		return entries, alive, nil
	}

	signalAll := func(entries []processEntry, sig syscall.Signal) {
		byPID := make(map[int]processEntry, len(entries))
		for _, e := range entries {
			byPID[e.pid] = e
		}
		if grouped {
			if id.PGID != selfPGID {
				_ = syscall.Kill(-id.PGID, sig)
			}
		} else if id.PID > 0 && id.PID != selfPID {
			if current, ok := byPID[id.PID]; ok && (id.Start == "" || current.start == id.Start) {
				_ = syscall.Kill(id.PID, sig)
			}
		}
		for pgid, leader := range ownedPGIDs {
			if pgid == selfPGID || pgid == id.PGID {
				continue
			}
			if current, ok := byPID[pgid]; ok && leader.Start != "" && current.start != leader.Start {
				continue
			}
			_ = syscall.Kill(-pgid, sig)
		}
		for _, t := range targets {
			if t.PID == selfPID {
				continue
			}
			current, ok := byPID[t.PID]
			if !ok || (t.Start != "" && current.start != t.Start) {
				continue
			}
			if grouped && current.pgid == id.PGID {
				continue
			}
			if _, ok := ownedPGIDs[current.pgid]; ok {
				continue
			}
			_ = syscall.Kill(t.PID, sig)
		}
	}

	entries, alive, err := inspectAndCheck()
	if err != nil {
		return err
	}
	if !alive {
		return nil
	}
	signalAll(entries, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		entries, alive, err = inspectAndCheck()
		if err != nil {
			return err
		}
		if !alive {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	signalAll(entries, syscall.SIGKILL)
	for i := 0; i < 40; i++ {
		entries, alive, err = inspectAndCheck()
		if err != nil {
			return err
		}
		if !alive {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	if grouped {
		members, _ := GroupMembers(id.PGID)
		if len(members) > 0 {
			return fmt.Errorf("process group %d still has live members %v", id.PGID, members)
		}
		return fmt.Errorf("process group %d descendants did not stop", id.PGID)
	}
	if id.PID > 0 {
		return fmt.Errorf("process %d or its descendants did not stop", id.PID)
	}
	return errors.New("captured descendant processes did not stop")
}
