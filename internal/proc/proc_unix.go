//go:build darwin || linux

// Package proc verifies ownership of local child processes across restarts.
package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrNotRunning means the recorded process is gone or no longer matches.
var ErrNotRunning = errors.New("process is not running")

// ErrIdentityMismatch means a live PID has a different start time (or was
// already reaped and reused); callers must never signal that process.
var ErrIdentityMismatch = errors.New("process identity no longer matches")

// ErrOwnershipUnverified means remaining processes in a historical process
// group (or a root lacking Start identity after Wait began) cannot be proven
// to belong to this execution; callers must treat state as uncertain and never
// signal them.
var ErrOwnershipUnverified = errors.New("process ownership cannot be verified")

// psCommandTimeout bounds every external `ps` invocation so a wedged process
// table query can never stall cancellation or recovery indefinitely.
const psCommandTimeout = 3 * time.Second

// Test hooks for deterministic unit verification of PID reuse and snapshot errors.
var (
	snapshotFn = snapshotFromPS
	signalFn   = syscall.Kill
	selfPIDFn  = os.Getpid
	selfPGIDFn = syscall.Getpgrp
)

// Identity is a PID plus the facts needed to rule out PID reuse.
type Identity struct {
	PID        int    `json:"pid"`
	PPID       int    `json:"ppid,omitempty"`
	PGID       int    `json:"pgid,omitempty"`
	Start      string `json:"start,omitempty"`
	Executable string `json:"executable,omitempty"`
}

// TreeOptions refines ownership checks when the caller holds additional kernel
// knowledge about the root process lifecycle.
type TreeOptions struct {
	// RootReaped is true once the caller's cmd.Wait() has already reaped (or
	// may have reaped) root.PID. Any live process currently holding root.PID is
	// therefore guaranteed to be PID reuse (ErrIdentityMismatch), even when
	// root.Start was never recorded.
	RootReaped bool
	// RootUnreaped is true ONLY while the caller is the live parent holding an
	// unreaped child handle (cmd.Wait() has not started yet). While unreaped,
	// the kernel guarantees root.PID / root.PGID cannot have been recycled.
	RootUnreaped bool
	// IsRootReaped, when non-nil, is re-evaluated after Snapshot() returns and
	// before signaling root or its PGID so a concurrent cmd.Wait() completion
	// prevents signaling or claiming a newly reaped root PID/PGID.
	IsRootReaped func() bool
	// IsRootUnreaped, when non-nil, is re-evaluated after Snapshot() returns so
	// a concurrent snapshot started before cmd.Wait() cannot claim orphans in
	// root.PGID once StartWait() has begun.
	IsRootUnreaped func() bool
}

// Inspect reads the kernel's process start identity, parent PID, and process group.
func Inspect(pid int) (Identity, error) {
	if pid <= 0 {
		return Identity{}, ErrNotRunning
	}
	ctx, cancel := context.WithTimeout(context.Background(), psCommandTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "lstart=", "-o", "pgid=", "-o", "stat=", "-o", "ppid=")
	command.Env = append(os.Environ(), "LC_ALL=C")
	out, err := command.Output()
	if err != nil {
		if ctx.Err() != nil {
			return Identity{}, fmt.Errorf("inspect process %d: %w", pid, ctx.Err())
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return Identity{}, ErrNotRunning
		}
		return Identity{}, fmt.Errorf("inspect process %d: %w", pid, err)
	}
	fields := strings.Fields(string(out))
	// lstart is five tokens: Mon Jan  2 15:04:05 2006.
	if len(fields) < 8 {
		return Identity{}, ErrNotRunning
	}
	if !isValidProcessStat(fields[6]) {
		return Identity{}, fmt.Errorf("inspect process %d: invalid stat %q", pid, fields[6])
	}
	if strings.HasPrefix(fields[6], "Z") {
		return Identity{}, ErrNotRunning
	}
	pgid, err := strconv.Atoi(fields[5])
	if err != nil {
		return Identity{}, ErrNotRunning
	}
	ppid, err := strconv.Atoi(fields[7])
	if err != nil {
		return Identity{}, ErrNotRunning
	}
	return Identity{PID: pid, PPID: ppid, PGID: pgid, Start: strings.Join(fields[:5], " ")}, nil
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

// Snapshot returns live, non-zombie processes with PID, PPID, PGID, and lstart.
func Snapshot() ([]Identity, error) {
	return snapshotFn()
}

func snapshotFromPS() ([]Identity, error) {
	ctx, cancel := context.WithTimeout(context.Background(), psCommandTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,pgid=,stat=,lstart=")
	command.Env = append(os.Environ(), "LC_ALL=C")
	out, err := command.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("snapshot processes: %w", ctx.Err())
		}
		return nil, fmt.Errorf("snapshot processes: %w", err)
	}
	return parseSnapshot(string(out))
}

func isValidProcessStat(stat string) bool {
	if stat == "" || len(stat) > 12 {
		return false
	}
	// First rune is the primary process state on Linux/macOS (including Darwin
	// BSD's transient '?' state for newly forked or exiting processes).
	switch stat[0] {
	case 'D', 'I', 'R', 'S', 'T', 'U', 'W', 'X', 'Z', 't', '?':
	default:
		return false
	}
	for i := 1; i < len(stat); i++ {
		switch stat[i] {
		case '+', '<', '>', 'A', 'E', 'L', 'N', 'S', 'V', 'W', 'X', 'l', 's':
		default:
			return false
		}
	}
	return true
}

func parseSnapshot(raw string) ([]Identity, error) {
	var procs []Identity
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Fields(line)
		// pid ppid pgid stat + 5 tokens of lstart.
		if len(fields) != 9 {
			return nil, fmt.Errorf("parse process snapshot: malformed row %q", line)
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		pgid, err3 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || err3 != nil || pid <= 0 || ppid < 0 || pgid < 0 {
			return nil, fmt.Errorf("parse process snapshot: invalid ids in row %q", line)
		}
		if !isValidProcessStat(fields[3]) {
			return nil, fmt.Errorf("parse process snapshot: invalid stat %q in row %q", fields[3], line)
		}
		start := strings.Join(fields[4:9], " ")
		if _, ok := parseLstart(start); !ok {
			return nil, fmt.Errorf("parse process snapshot: invalid start time in row %q", line)
		}
		if strings.HasPrefix(fields[3], "Z") {
			continue
		}
		procs = append(procs, Identity{
			PID:   pid,
			PPID:  ppid,
			PGID:  pgid,
			Start: start,
		})
	}
	return procs, nil
}

// GroupMembers lists live, non-zombie processes in one owned process group.
func GroupMembers(pgid int) ([]int, error) {
	if pgid <= 0 {
		return nil, nil
	}
	snap, err := Snapshot()
	if err != nil {
		return nil, fmt.Errorf("inspect process group %d: %w", pgid, err)
	}
	members := []int{}
	for _, p := range snap {
		if p.PGID == pgid {
			members = append(members, p.PID)
		}
	}
	return members, nil
}

// GroupAlive reports whether the recorded group still has live members.
func GroupAlive(pgid int) (bool, error) {
	members, err := GroupMembers(pgid)
	return len(members) > 0, err
}

// Descendants discovers live descendants of root (including those in detached
// process groups or sessions) while root or its owned group is still alive.
// Results are ordered top-down (parents before children) and exclude root.PID.
func Descendants(root Identity) ([]Identity, error) {
	return DescendantsTree(root, nil)
}

// DescendantsTree discovers live descendants of root AND any already-tracked
// verified descendants (continuing to find grandchildren even after root exits).
func DescendantsTree(root Identity, tracked []Identity) ([]Identity, error) {
	return DescendantsTreeWithOptions(root, tracked, TreeOptions{})
}

// DescendantsTreeWithOptions discovers live descendants while honoring caller
// lifecycle knowledge such as opts.RootReaped.
func DescendantsTreeWithOptions(root Identity, tracked []Identity, opts TreeOptions) ([]Identity, error) {
	if root.PID <= 0 && root.PGID <= 0 && len(tracked) == 0 {
		return nil, nil
	}
	snap, err := Snapshot()
	if err != nil {
		return nil, err
	}
	owned, _, err := resolveOwnedTree(snap, root, tracked, opts, selfPIDFn(), selfPGIDFn())
	if err != nil {
		return nil, err
	}
	out := make([]Identity, 0, len(owned))
	for _, p := range owned {
		if p.PID == root.PID {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// TreeAlive reports whether root, its owned process group, or any verified
// tracked descendant is still running.
func TreeAlive(root Identity, tracked []Identity) (bool, error) {
	return TreeAliveWithOptions(root, tracked, TreeOptions{})
}

// TreeAliveWithOptions checks process tree liveness with explicit lifecycle options.
func TreeAliveWithOptions(root Identity, tracked []Identity, opts TreeOptions) (bool, error) {
	if root.PID <= 0 && root.PGID <= 0 && len(tracked) == 0 {
		return false, nil
	}
	snap, err := Snapshot()
	if err != nil {
		return false, err
	}
	return TreeAliveFromSnapshot(snap, root, tracked, opts)
}

// TreeAliveFromSnapshot evaluates liveness against a caller-supplied read-only
// Snapshot so callers checking many attempts share one `ps` scan.
func TreeAliveFromSnapshot(snap []Identity, root Identity, tracked []Identity, opts TreeOptions) (bool, error) {
	if root.PID <= 0 && root.PGID <= 0 && len(tracked) == 0 {
		return false, nil
	}
	owned, _, err := resolveOwnedTree(snap, root, tracked, opts, selfPIDFn(), selfPGIDFn())
	if err != nil {
		return false, err
	}
	return len(owned) > 0, nil
}

func parseLstart(value string) (time.Time, bool) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, false
	}
	// ps LC_ALL=C lstart format: "Mon Jan  2 15:04:05 2006" (single-space normalized).
	ts, err := time.Parse("Mon Jan 2 15:04:05 2006", strings.Join(strings.Fields(value), " "))
	if err != nil {
		return time.Time{}, false
	}
	return ts, true
}

func startedStrictlyBefore(candidate, reference string) bool {
	candTime, ok1 := parseLstart(candidate)
	refTime, ok2 := parseLstart(reference)
	if !ok1 || !ok2 {
		return false
	}
	return candTime.Before(refTime)
}

// resolveOwnedTree maps a process snapshot to the verified top-down list of
// owned processes (parents before children) and the process groups provably
// exclusively owned by this tree. It refuses to signal a reused root PID or
// any non-exclusive process group containing unrelated members.
func resolveOwnedTree(snap []Identity, root Identity, tracked []Identity, opts TreeOptions, selfPID, selfPGID int) ([]Identity, []int, error) {
	byPID := make(map[int]Identity, len(snap))
	byPPID := make(map[int][]Identity, len(snap))
	byPGID := make(map[int][]Identity)
	for _, p := range snap {
		byPID[p.PID] = p
		if p.PPID > 0 && p.PPID != p.PID {
			byPPID[p.PPID] = append(byPPID[p.PPID], p)
		}
		if p.PGID > 0 {
			byPGID[p.PGID] = append(byPGID[p.PGID], p)
		}
	}

	// Re-evaluate root lifecycle hooks AFTER Snapshot() has been collected so a
	// concurrent snapshot that began before StartWait() cannot claim orphans in
	// root.PGID once Wait/reaping has begun.
	rootReaped := opts.RootReaped || (opts.IsRootReaped != nil && opts.IsRootReaped())
	rootUnreaped := opts.RootUnreaped && !rootReaped && (opts.IsRootUnreaped == nil || opts.IsRootUnreaped())

	rootLive := false
	if root.PID > 0 {
		if cur, ok := byPID[root.PID]; ok {
			if rootReaped {
				return nil, nil, fmt.Errorf("%w: reaped process %d was reused", ErrIdentityMismatch, root.PID)
			}
			if root.Start == "" && !rootUnreaped {
				return nil, nil, fmt.Errorf("%w: process %d lacks recorded start identity", ErrOwnershipUnverified, root.PID)
			}
			if root.Start != "" && cur.Start != root.Start {
				return nil, nil, fmt.Errorf("%w: process %d", ErrIdentityMismatch, root.PID)
			}
			if root.PGID > 0 && cur.PGID != root.PGID {
				return nil, nil, fmt.Errorf("%w: process %d group changed (%d != %d)", ErrIdentityMismatch, root.PID, cur.PGID, root.PGID)
			}
			rootLive = true
		}
	}

	owned := make([]Identity, 0)
	ownedSet := make(map[int]Identity)
	queue := make([]int, 0)

	enqueue := func(p Identity) {
		if p.PID <= 1 {
			return
		}
		// Never sweep the server itself into a descendant set unless the caller
		// explicitly queried root.PID == selfPID (for example liveness tests).
		if p.PID == selfPID && p.PID != root.PID {
			return
		}
		if _, seen := ownedSet[p.PID]; seen {
			return
		}
		ownedSet[p.PID] = p
		owned = append(owned, p)
		// Never walk children of selfPID when root.PID == selfPID.
		if p.PID != selfPID {
			queue = append(queue, p.PID)
		}
	}

	drainQueue := func() {
		for head := 0; head < len(queue); head++ {
			parent := queue[head]
			for _, child := range byPPID[parent] {
				enqueue(child)
			}
		}
		queue = queue[:0]
	}

	if rootLive {
		enqueue(byPID[root.PID])
	}
	for _, t := range tracked {
		if t.PID <= 1 || t.Start == "" {
			continue
		}
		if cur, ok := byPID[t.PID]; ok && cur.Start == t.Start {
			enqueue(cur)
		}
	}
	drainQueue()

	rootGrouped := root.PGID > 0 && root.PGID == root.PID && root.PGID != selfPGID
	if rootGrouped {
		// Determine whether a same-PGID member has a live ancestor chain that
		// stays within ownedSet/root.PGID without descending from a live
		// external parent, selfPID, or any process started strictly before root.
		canBelongToRootGroup := func(member Identity) bool {
			visited := make(map[int]bool)
			cur := member
			for {
				if cur.PID <= 1 || cur.PID == selfPID {
					return false
				}
				if _, ok := ownedSet[cur.PID]; ok {
					return true
				}
				if visited[cur.PID] {
					return false
				}
				visited[cur.PID] = true
				if cur.PGID != root.PGID {
					return false
				}
				if root.Start != "" && startedStrictlyBefore(cur.Start, root.Start) {
					return false
				}
				if cur.PPID <= 1 {
					return true
				}
				if cur.PPID == selfPID {
					return false
				}
				parent, parentAlive := byPID[cur.PPID]
				if !parentAlive {
					return true
				}
				cur = parent
			}
		}
		if rootLive || rootUnreaped {
			// Either root itself is verified live as the group leader, or the
			// caller still holds root's unreaped child handle (so the kernel
			// cannot have recycled root.PID / root.PGID). Claim non-foreign
			// members safely.
			for _, member := range byPGID[root.PGID] {
				if _, already := ownedSet[member.PID]; already {
					continue
				}
				if !canBelongToRootGroup(member) {
					continue
				}
				enqueue(member)
			}
			drainQueue()
		} else {
			// Root has exited and is no longer held unreaped (e.g. post-Wait or
			// restart recovery). Untracked orphans in historical root.PGID
			// cannot be distinguished from a reused PGID whose new leader also
			// exited: never claim or signal them; report ErrOwnershipUnverified.
			for _, member := range byPGID[root.PGID] {
				if _, already := ownedSet[member.PID]; already {
					continue
				}
				if canBelongToRootGroup(member) {
					return nil, nil, fmt.Errorf("%w: untracked orphan %d in exited group %d", ErrOwnershipUnverified, member.PID, root.PGID)
				}
			}
		}
	}

	// Collect exclusively owned PGIDs. Both root PGID and escaped PGIDs must
	// prove that EVERY live member in the group belongs to ownedSet.
	pgidSeen := make(map[int]bool)
	var exclusivePGIDs []int
	tryAddExclusivePGID := func(pgid int, requireVerifiedLeader bool) {
		if pgid <= 1 || pgid == selfPGID || pgidSeen[pgid] {
			return
		}
		members := byPGID[pgid]
		if len(members) == 0 {
			return
		}
		if requireVerifiedLeader {
			leader, ok := ownedSet[pgid]
			if !ok || leader.PGID != pgid {
				return
			}
		}
		for _, member := range members {
			if _, memberOwned := ownedSet[member.PID]; !memberOwned {
				return
			}
		}
		pgidSeen[pgid] = true
		exclusivePGIDs = append(exclusivePGIDs, pgid)
	}

	if rootGrouped && (rootLive || rootUnreaped) {
		// Only signal -root.PGID while root is verified live or still unreaped
		// by this parent; after root exit/restart, verified tracked descendants
		// are signaled individually (and via their own verified-leader PGIDs).
		tryAddExclusivePGID(root.PGID, false)
	}
	for _, p := range owned {
		tryAddExclusivePGID(p.PGID, true)
	}

	return owned, exclusivePGIDs, nil
}

// Terminate verifies identity before signaling, then waits for the whole recorded group.
func Terminate(id Identity, grace time.Duration) error {
	return TerminateTreeWithOptions(id, nil, grace, TreeOptions{})
}

// TerminateTree verifies process identities before signaling, stops the owned
// root group and any verified descendants (including detached PTY/session
// groups), and proves none remain alive.
func TerminateTree(root Identity, tracked []Identity, grace time.Duration) error {
	return TerminateTreeWithOptions(root, tracked, grace, TreeOptions{})
}

// TerminateTreeWithOptions performs verified tree teardown using opts.
// When grace <= 0, it freezes owned parents/groups with SIGSTOP, re-verifies
// identities on a fresh snapshot (aborting on mismatch/error rather than
// falling back to stale targets), and only then issues SIGKILL.
func TerminateTreeWithOptions(root Identity, tracked []Identity, grace time.Duration, opts TreeOptions) error {
	if root.PID <= 0 && root.PGID <= 0 && len(tracked) == 0 {
		return nil
	}
	selfPID := selfPIDFn()
	selfPGID := selfPGIDFn()
	if root.PID > 0 && root.PID == selfPID {
		return errors.New("refusing to signal current server process")
	}

	known := make(map[int]Identity, len(tracked))
	for _, t := range tracked {
		if t.PID > 1 && t.Start != "" {
			known[t.PID] = t
		}
	}
	mergedTracked := func() []Identity {
		out := make([]Identity, 0, len(known))
		for _, t := range known {
			out = append(out, t)
		}
		return out
	}
	remember := func(owned []Identity) {
		for _, p := range owned {
			if p.PID > 1 && p.PID != root.PID && p.Start != "" {
				known[p.PID] = p
			}
		}
	}

	rootReapedNow := func() bool {
		return opts.RootReaped || (opts.IsRootReaped != nil && opts.IsRootReaped())
	}

	resolve := func() ([]Identity, []int, error) {
		snap, err := Snapshot()
		if err != nil {
			return nil, nil, err
		}
		curOpts := opts
		if rootReapedNow() {
			curOpts.RootReaped = true
			curOpts.RootUnreaped = false
		}
		owned, pgids, err := resolveOwnedTree(snap, root, mergedTracked(), curOpts, selfPID, selfPGID)
		if err != nil {
			return nil, nil, err
		}
		remember(owned)
		return owned, pgids, nil
	}

	signalTree := func(owned []Identity, pgids []int, sig syscall.Signal) {
		// Signal parents before children so shell wrappers are stopped/killed
		// before their children exit. Re-check root reaping lifecycle right
		// before signaling root or its PGID.
		for _, p := range owned {
			if p.PID <= 1 || p.PID == selfPID {
				continue
			}
			if p.PID == root.PID && rootReapedNow() {
				continue
			}
			_ = signalFn(p.PID, sig)
		}
		for _, pgid := range pgids {
			if pgid <= 1 || pgid == selfPGID {
				continue
			}
			if root.PGID > 0 && pgid == root.PGID && rootReapedNow() {
				continue
			}
			_ = signalFn(-pgid, sig)
		}
	}

	owned, pgids, err := resolve()
	if err != nil {
		return err
	}
	if len(owned) == 0 {
		return nil
	}

	if grace > 0 {
		signalTree(owned, pgids, syscall.SIGTERM)
		deadline := time.Now().Add(grace)
		for {
			owned, pgids, err = resolve()
			if err != nil {
				return err
			}
			if len(owned) == 0 {
				return nil
			}
			if !time.Now().Before(deadline) {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// Freeze first to prevent shell chains from advancing or forking, then
	// strictly re-verify before sending SIGKILL. Never fall back to stale
	// PIDs/PGIDs if the second snapshot fails, mismatches, or is empty.
	signalTree(owned, pgids, syscall.SIGSTOP)
	nextOwned, nextPGIDs, snapErr := resolve()
	if snapErr != nil {
		return snapErr
	}
	if len(nextOwned) == 0 {
		return nil
	}
	prevSet := make(map[int]bool, len(owned))
	for _, p := range owned {
		prevSet[p.PID] = true
	}
	var newcomers []Identity
	for _, p := range nextOwned {
		if !prevSet[p.PID] {
			newcomers = append(newcomers, p)
		}
	}
	if len(newcomers) > 0 {
		signalTree(newcomers, nil, syscall.SIGSTOP)
	}
	owned, pgids = nextOwned, nextPGIDs
	signalTree(owned, pgids, syscall.SIGKILL)

	for i := 0; i < 40; i++ {
		owned, pgids, err = resolve()
		if err != nil {
			return err
		}
		if len(owned) == 0 {
			return nil
		}
		signalTree(owned, pgids, syscall.SIGKILL)
		time.Sleep(50 * time.Millisecond)
	}

	owned, _, err = resolve()
	if err != nil {
		return err
	}
	if len(owned) == 0 {
		return nil
	}
	pids := make([]int, 0, len(owned))
	for _, p := range owned {
		pids = append(pids, p.PID)
	}
	slices.Sort(pids)
	return fmt.Errorf("owned process tree (root %d) still has live members %v", root.PID, pids)
}
