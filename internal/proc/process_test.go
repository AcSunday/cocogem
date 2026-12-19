//go:build darwin || linux

package proc

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestProcHelper(t *testing.T) {
	mode := os.Getenv("COCOGEM_PROC_TEST_MODE")
	if mode == "" {
		return
	}
	writeIdentity := func(path string) {
		if path == "" {
			return
		}
		if self, err := Inspect(os.Getpid()); err == nil {
			tmp := path + ".tmp"
			if os.WriteFile(tmp, []byte(strconv.Itoa(self.PID)+"\n"+self.Start+"\n"), 0600) == nil {
				_ = os.Rename(tmp, path)
			}
		}
	}
	switch mode {
	case "child":
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP)
		writeIdentity(os.Getenv("COCOGEM_PROC_TEST_PID"))
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "setsid_child":
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP)
		writeIdentity(os.Getenv("COCOGEM_PROC_TEST_PID"))
		gc := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
		gc.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=child", "COCOGEM_PROC_TEST_PID="+os.Getenv("COCOGEM_PROC_TEST_GCPID"))
		if err := gc.Start(); err != nil {
			os.Exit(3)
		}
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "setsid_leader":
		child := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
		child.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=setsid_child")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	cmd.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=child")
	if err := cmd.Start(); err != nil {
		os.Exit(2)
	}
	time.Sleep(20 * time.Second)
	os.Exit(0)
}

func TestTerminateStopsEntireOwnedProcessGroup(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	cmd.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=leader", "COCOGEM_PROC_TEST_PID="+pidFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var leader Identity
	defer func() {
		if leader.PID > 0 {
			_ = TerminateTree(leader, nil, 0)
		} else if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	childPID, _ := waitPIDAndStart(t, pidFile)
	var err error
	leader, err = Inspect(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	child, err := Inspect(childPID)
	if err != nil {
		t.Fatal(err)
	}
	if child.PGID != leader.PGID {
		t.Fatal("fixture child is not in the owned group")
	}
	if err := Terminate(leader, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(childPID); err == nil {
		t.Fatalf("Terminate returned success while owned child %d remained alive", childPID)
	}
}

func waitPIDAndStart(t *testing.T, path string) (int, string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(path); err == nil {
			parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
			if len(parts) == 2 {
				pid, err := strconv.Atoi(strings.TrimSpace(parts[0]))
				start := strings.TrimSpace(parts[1])
				if err == nil && pid > 1 && start != "" {
					return pid, start
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("process identity was not recorded in %s", path)
	return 0, ""
}

func cleanupVerifiedIdentityFile(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
	if len(parts) < 2 {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	start := strings.TrimSpace(parts[1])
	if err != nil || pid <= 1 || start == "" {
		return
	}
	cur, err := Inspect(pid)
	if err != nil || cur.Start != start {
		return
	}
	_ = TerminateTree(cur, nil, 0)
}

func TestTerminateTreeStopsDetachedSessionAndGrandchildIgnoringSignals(t *testing.T) {
	dir := t.TempDir()
	childFile := filepath.Join(dir, "child.pid")
	gcFile := filepath.Join(dir, "gc.pid")

	cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	cmd.Env = append(os.Environ(),
		"COCOGEM_PROC_TEST_MODE=setsid_leader",
		"COCOGEM_PROC_TEST_PID="+childFile,
		"COCOGEM_PROC_TEST_GCPID="+gcFile,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var leader Identity
	t.Cleanup(func() {
		cleanupVerifiedIdentityFile(childFile)
		cleanupVerifiedIdentityFile(gcFile)
		if leader.PID > 0 {
			_ = TerminateTree(leader, nil, 0)
		} else if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	childPID, _ := waitPIDAndStart(t, childFile)
	gcPID, _ := waitPIDAndStart(t, gcFile)

	var err error
	leader, err = Inspect(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	child, err := Inspect(childPID)
	if err != nil {
		t.Fatal(err)
	}
	if child.PGID == leader.PGID {
		t.Fatalf("fixture setsid child did not create a distinct PGID: leader=%d child=%d", leader.PGID, child.PGID)
	}

	desc, err := Descendants(leader)
	if err != nil {
		t.Fatal(err)
	}
	var descPIDs []int
	for _, d := range desc {
		descPIDs = append(descPIDs, d.PID)
	}
	if !slices.Contains(descPIDs, childPID) || !slices.Contains(descPIDs, gcPID) {
		t.Fatalf("Descendants(leader) = %v, want child %d and grandchild %d", descPIDs, childPID, gcPID)
	}

	if err := TerminateTree(leader, nil, 0); err != nil {
		t.Fatalf("TerminateTree() error = %v", err)
	}
	for _, pid := range []int{leader.PID, childPID, gcPID} {
		if _, err := Inspect(pid); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("process %d survived TerminateTree: %v", pid, err)
		}
	}
	if alive, err := TreeAlive(leader, desc); err != nil || alive {
		t.Fatalf("TreeAlive after TerminateTree: alive=%v err=%v", alive, err)
	}
}

func TestTerminateTreeStopsShellBeforeCommandChainAdvances(t *testing.T) {
	dir := t.TempDir()
	readyFile := filepath.Join(dir, "ready")
	markerFile := filepath.Join(dir, "marker")

	// Use ';' (not '&&') so killing sleep alone WOULD let an unfrozen parent
	// shell advance and create markerFile; freezing the parent shell with
	// SIGSTOP before killing sleep is strictly required to prevent markerFile.
	script := `touch "` + readyFile + `"; sleep 30; touch "` + markerFile + `"`
	cmd := exec.Command("sh", "-c", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var leader Identity
	t.Cleanup(func() {
		if leader.PID > 0 {
			_ = TerminateTree(leader, nil, 0)
		} else if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(readyFile); err == nil {
			ready = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ready {
		t.Fatal("shell fixture did not reach ready marker")
	}
	var err error
	leader, err = Inspect(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	// Wait until the sleep child actually appears in Descendants(leader).
	childSeen := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if desc, err := Descendants(leader); err == nil && len(desc) > 0 {
			childSeen = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !childSeen {
		t.Fatal("shell fixture did not spawn sleep child")
	}
	if err := TerminateTree(leader, nil, 0); err != nil {
		t.Fatalf("TerminateTree() error = %v", err)
	}
	_ = cmd.Wait()
	if _, err := os.Stat(markerFile); err == nil {
		t.Fatal("shell command chain advanced after TerminateTree")
	}
}

func TestTerminateTreeFreezesParentBeforeKillingChild(t *testing.T) {
	origSnap, origSig, origSelf, origSelfPGID := snapshotFn, signalFn, selfPIDFn, selfPGIDFn
	t.Cleanup(func() {
		snapshotFn, signalFn, selfPIDFn, selfPGIDFn = origSnap, origSig, origSelf, origSelfPGID
	})
	selfPIDFn = func() int { return 998 }
	selfPGIDFn = func() int { return 999 }

	root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
	snap := []Identity{
		{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"},
		{PID: 101, PPID: 100, PGID: 200, Start: "Sat Dec 19 12:00:01 2026"},
	}
	calls := 0
	snapshotFn = func() ([]Identity, error) {
		calls++
		if calls <= 2 {
			return snap, nil
		}
		return nil, nil
	}
	type sigEvent struct {
		target int
		sig    syscall.Signal
	}
	var events []sigEvent
	signalFn = func(pid int, sig syscall.Signal) error {
		events = append(events, sigEvent{target: pid, sig: sig})
		return nil
	}
	if err := TerminateTree(root, nil, 0); err != nil {
		t.Fatalf("TerminateTree() error = %v", err)
	}
	parentStopIdx, childKillIdx := -1, -1
	for i, ev := range events {
		if ev.target == 100 && ev.sig == syscall.SIGSTOP && parentStopIdx == -1 {
			parentStopIdx = i
		}
		if ev.target == 101 && ev.sig == syscall.SIGKILL && childKillIdx == -1 {
			childKillIdx = i
		}
	}
	if parentStopIdx < 0 || childKillIdx < 0 || parentStopIdx >= childKillIdx {
		t.Fatalf("expected parent SIGSTOP before child SIGKILL, got events=%+v", events)
	}
}

func TestTerminateTreeRefusesIdentityMismatch(t *testing.T) {
	cmd := exec.Command("sleep", "20")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	stale := Identity{PID: cmd.Process.Pid, PGID: cmd.Process.Pid, Start: "Mon Jan  1 00:00:00 2001"}
	if _, err := TreeAlive(stale, nil); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("TreeAlive with stale start = %v, want ErrIdentityMismatch", err)
	}
	if err := TerminateTree(stale, nil, 0); !errors.Is(err, ErrIdentityMismatch) {
		t.Fatalf("TerminateTree with stale start = %v, want ErrIdentityMismatch", err)
	}
	if _, err := Inspect(cmd.Process.Pid); err != nil {
		t.Fatalf("live process %d was signaled despite identity mismatch: %v", cmd.Process.Pid, err)
	}
}

func TestResolveOwnedTreeDoesNotClaimSharedPGID(t *testing.T) {
	snap := []Identity{
		{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"},
		// Escaped descendant joined an existing foreign group 500 led by unrelated PID 500.
		{PID: 200, PPID: 100, PGID: 500, Start: "Sat Dec 19 12:00:01 2026"},
		{PID: 500, PPID: 1, PGID: 500, Start: "Sat Dec 19 11:00:00 2026"},
		// Escaped descendant created its own exclusive group 300 with child 301.
		{PID: 300, PPID: 100, PGID: 300, Start: "Sat Dec 19 12:00:02 2026"},
		{PID: 301, PPID: 300, PGID: 300, Start: "Sat Dec 19 12:00:03 2026"},
	}
	root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
	owned, pgids, err := resolveOwnedTree(snap, root, nil, TreeOptions{}, 998, 999)
	if err != nil {
		t.Fatalf("resolveOwnedTree() error = %v", err)
	}
	var ownedPIDs []int
	for _, p := range owned {
		ownedPIDs = append(ownedPIDs, p.PID)
	}
	if !slices.Contains(ownedPIDs, 200) || slices.Contains(ownedPIDs, 500) {
		t.Fatalf("owned PIDs = %v, want 200 and not foreign 500", ownedPIDs)
	}
	if slices.Contains(pgids, 500) {
		t.Fatalf("foreign shared PGID 500 was claimed as exclusive: %v", pgids)
	}
	if !slices.Contains(pgids, 100) || !slices.Contains(pgids, 300) {
		t.Fatalf("expected exclusive PGIDs 100 and 300, got %v", pgids)
	}
}

func TestResolveOwnedTreeProtectsRootPGIDWithForeignMemberAndReapedRoot(t *testing.T) {
	t.Run("root_alive_foreign_live_parent_later_start", func(t *testing.T) {
		// Foreign member 700 started AFTER root 100, so Start time alone does
		// not exclude it; the external live parent 600 (PGID 600) must exclude
		// 700 and deny PGID 100 exclusivity.
		snap := []Identity{
			{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"},
			{PID: 101, PPID: 100, PGID: 100, Start: "Sat Dec 19 12:00:01 2026"},
			{PID: 600, PPID: 1, PGID: 600, Start: "Sat Dec 19 12:00:02 2026"},
			{PID: 700, PPID: 600, PGID: 100, Start: "Sat Dec 19 12:00:03 2026"},
		}
		root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
		owned, pgids, err := resolveOwnedTree(snap, root, nil, TreeOptions{}, 998, 999)
		if err != nil {
			t.Fatalf("resolveOwnedTree() error = %v", err)
		}
		var ownedPIDs []int
		for _, p := range owned {
			ownedPIDs = append(ownedPIDs, p.PID)
		}
		if slices.Contains(ownedPIDs, 700) {
			t.Fatalf("foreign member 700 in root PGID was claimed: %v", ownedPIDs)
		}
		if slices.Contains(pgids, 100) {
			t.Fatalf("non-exclusive root PGID 100 was claimed for group kill: %v", pgids)
		}
		if !slices.Contains(ownedPIDs, 100) || !slices.Contains(ownedPIDs, 101) {
			t.Fatalf("expected owned root 100 and child 101, got %v", ownedPIDs)
		}
	})

	t.Run("root_exited_foreign_live_parent_later_start", func(t *testing.T) {
		// Exact P0-1 regression: original root 100 (12:00) has exited/been reaped.
		// External live parent 600 (PGID 600) has child 700 in PGID 100 started
		// AFTER root (12:01). Neither 700 nor -100 may be claimed or signaled.
		snap := []Identity{
			{PID: 600, PPID: 1, PGID: 600, Start: "Sat Dec 19 10:00:00 2026"},
			{PID: 700, PPID: 600, PGID: 100, Start: "Sat Dec 19 12:01:00 2026"},
			{PID: 701, PPID: 700, PGID: 100, Start: "Sat Dec 19 12:01:01 2026"},
		}
		root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
		owned, pgids, err := resolveOwnedTree(snap, root, nil, TreeOptions{RootReaped: true}, 998, 999)
		if err != nil {
			t.Fatalf("resolveOwnedTree() error = %v", err)
		}
		if len(owned) != 0 {
			t.Fatalf("foreign processes were claimed after root exit: %+v", owned)
		}
		if len(pgids) != 0 {
			t.Fatalf("non-exclusive root PGID was claimed after root exit: %v", pgids)
		}
	})

	t.Run("root_unreaped_genuine_orphan_subtree", func(t *testing.T) {
		// While the spawning parent still holds root's unreaped child handle
		// (RootUnreaped: true), the kernel guarantees root.PGID has not been
		// recycled. A reparented child (PPID=1) and its grandchild (PPID=101)
		// in root PGID 100 are provably owned even when iterated grandchild-first.
		snap := []Identity{
			{PID: 102, PPID: 101, PGID: 100, Start: "Sat Dec 19 12:01:02 2026"},
			{PID: 101, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:01:01 2026"},
		}
		root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
		owned, pgids, err := resolveOwnedTree(snap, root, nil, TreeOptions{RootUnreaped: true}, 998, 999)
		if err != nil {
			t.Fatalf("resolveOwnedTree() error = %v", err)
		}
		var ownedPIDs []int
		for _, p := range owned {
			ownedPIDs = append(ownedPIDs, p.PID)
		}
		if !slices.Contains(ownedPIDs, 101) || !slices.Contains(ownedPIDs, 102) {
			t.Fatalf("genuine orphan subtree missed: %v", ownedPIDs)
		}
		if !slices.Contains(pgids, 100) {
			t.Fatalf("expected exclusive root PGID 100 for unreaped orphan subtree, got %v", pgids)
		}
	})

	t.Run("root_exited_recovery_refuses_untracked_orphan_in_historical_pgid", func(t *testing.T) {
		// Exact P0-1 recovery regression: after restart/reap (RootUnreaped=false),
		// an untracked orphan (PPID=1) in historical PGID 100 could belong to a
		// reused PGID whose new leader also exited. Must return ErrOwnershipUnverified
		// and send zero signals.
		origSnap, origSig, origSelf, origSelfPGID := snapshotFn, signalFn, selfPIDFn, selfPGIDFn
		t.Cleanup(func() {
			snapshotFn, signalFn, selfPIDFn, selfPGIDFn = origSnap, origSig, origSelf, origSelfPGID
		})
		selfPIDFn = func() int { return 998 }
		selfPGIDFn = func() int { return 999 }
		snap := []Identity{
			{PID: 700, PPID: 1, PGID: 100, Start: "Sat Dec 19 14:00:00 2026"},
		}
		snapshotFn = func() ([]Identity, error) { return snap, nil }
		signaled := false
		signalFn = func(int, syscall.Signal) error {
			signaled = true
			return nil
		}
		root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
		if _, _, err := resolveOwnedTree(snap, root, nil, TreeOptions{}, 998, 999); !errors.Is(err, ErrOwnershipUnverified) {
			t.Fatalf("recovery resolveOwnedTree() error = %v, want ErrOwnershipUnverified", err)
		}
		if err := TerminateTree(root, nil, 0); !errors.Is(err, ErrOwnershipUnverified) {
			t.Fatalf("TerminateTree() error = %v, want ErrOwnershipUnverified", err)
		}
		if signaled {
			t.Fatal("TerminateTree sent a signal despite ErrOwnershipUnverified")
		}
	})

	t.Run("unrecorded_root_without_unreaped_handle_refuses_claim", func(t *testing.T) {
		// Exact P0-2 regression: once RootUnreaped is false (Wait started or
		// restart), a root without recorded Start identity cannot claim a live PID.
		snap := []Identity{
			{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:05:00 2026"},
		}
		unrecordedRoot := Identity{PID: 100, PGID: 100}
		if _, _, err := resolveOwnedTree(snap, unrecordedRoot, nil, TreeOptions{}, 998, 999); !errors.Is(err, ErrOwnershipUnverified) {
			t.Fatalf("unrecorded root without RootUnreaped error = %v, want ErrOwnershipUnverified", err)
		}
	})

	t.Run("concurrent_snapshot_rechecks_unreaped_lifecycle_after_ps", func(t *testing.T) {
		// Exact Round 4 P0-1 regression: a background snapshot obtained
		// RootUnreaped=true before StartWait(), then Wait/reap finished while
		// ps was running. After ps returns (with root gone and an unrelated
		// orphan in historical PGID 100), resolveOwnedTree MUST re-check
		// IsRootUnreaped/IsRootReaped and return ErrOwnershipUnverified.
		origSnap, origSelf, origSelfPGID := snapshotFn, selfPIDFn, selfPGIDFn
		t.Cleanup(func() {
			snapshotFn, selfPIDFn, selfPGIDFn = origSnap, origSelf, origSelfPGID
		})
		selfPIDFn = func() int { return 998 }
		selfPGIDFn = func() int { return 999 }

		reaped := false
		snapshotFn = func() ([]Identity, error) {
			// Simulate root being reaped while ps was running.
			reaped = true
			return []Identity{
				{PID: 700, PPID: 1, PGID: 100, Start: "Sat Dec 19 14:00:00 2026"},
			}, nil
		}
		root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
		opts := TreeOptions{
			RootUnreaped:   true,
			IsRootReaped:   func() bool { return reaped },
			IsRootUnreaped: func() bool { return !reaped },
		}
		desc, err := DescendantsTreeWithOptions(root, nil, opts)
		if !errors.Is(err, ErrOwnershipUnverified) || len(desc) != 0 {
			t.Fatalf("DescendantsTreeWithOptions across reap = (%+v, %v), want (nil, ErrOwnershipUnverified)", desc, err)
		}
	})

	t.Run("root_reaped_pid_reuse_same_pgid", func(t *testing.T) {
		// Keep PGID identical (100) and root.Start empty so ONLY opts.RootReaped
		// triggers ErrIdentityMismatch here.
		reusedSnap := []Identity{
			{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:05:00 2026"},
		}
		unrecordedRoot := Identity{PID: 100, PGID: 100}
		if _, _, err := resolveOwnedTree(reusedSnap, unrecordedRoot, nil, TreeOptions{RootReaped: true}, 998, 999); !errors.Is(err, ErrIdentityMismatch) {
			t.Fatalf("reaped root PID reuse (same PGID) error = %v, want ErrIdentityMismatch", err)
		}
	})
}

func TestTerminateTreeRefusesStaleTargetsOnSecondSnapshotMismatchOrErrorOrEmpty(t *testing.T) {
	origSnap, origSig, origSelf, origSelfPGID := snapshotFn, signalFn, selfPIDFn, selfPGIDFn
	t.Cleanup(func() {
		snapshotFn, signalFn, selfPIDFn, selfPGIDFn = origSnap, origSig, origSelf, origSelfPGID
	})
	selfPIDFn = func() int { return 998 }
	selfPGIDFn = func() int { return 999 }

	root := Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}
	initialSnap := []Identity{
		{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"},
		{PID: 101, PPID: 100, PGID: 100, Start: "Sat Dec 19 12:00:01 2026"},
	}

	type sigCall struct {
		target int
		sig    syscall.Signal
	}

	cases := []struct {
		name      string
		second    func() ([]Identity, error)
		wantErr   error
		expectErr bool
	}{
		{
			name: "second_snapshot_pid_reuse",
			second: func() ([]Identity, error) {
				return []Identity{{PID: 100, PPID: 1, PGID: 100, Start: "Sat Dec 19 12:05:00 2026"}}, nil
			},
			wantErr:   ErrIdentityMismatch,
			expectErr: true,
		},
		{
			name: "second_snapshot_ps_error",
			second: func() ([]Identity, error) {
				return nil, errors.New("ps failed")
			},
			expectErr: true,
		},
		{
			name: "second_snapshot_empty",
			second: func() ([]Identity, error) {
				return nil, nil
			},
			expectErr: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			snapshotFn = func() ([]Identity, error) {
				calls++
				if calls == 1 {
					return initialSnap, nil
				}
				return tc.second()
			}
			var sigs []sigCall
			signalFn = func(pid int, sig syscall.Signal) error {
				sigs = append(sigs, sigCall{target: pid, sig: sig})
				return nil
			}
			err := TerminateTree(root, nil, 0)
			if tc.expectErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected err = %v", err)
			}
			for _, sc := range sigs {
				if sc.sig == syscall.SIGKILL {
					t.Fatalf("SIGKILL was sent to stale target %d after second snapshot %s", sc.target, tc.name)
				}
			}
		})
	}
}

func TestParseSnapshotRejectsUnparseableNonEmptyOutput(t *testing.T) {
	if _, err := parseSnapshot("ps: illegal option -- A\nusage: ps ...\n"); err == nil {
		t.Fatal("malformed non-empty ps output was silently treated as empty process table")
	}
	if _, err := parseSnapshot("  100     1   100 Ss   Sat Dec 19 12:00:00 2026\nmalformed partial line\n"); err == nil {
		t.Fatal("mixed valid and malformed ps rows were silently accepted as a complete snapshot")
	}
	if _, err := parseSnapshot("  100     1   100 Ss   Sat Dec 19 12:00:00 2026\n  200     1   200 Ss   not a valid start time\n"); err == nil {
		t.Fatal("mixed valid row and invalid lstart row were silently accepted")
	}
	for _, badStat := range []string{"ZOMBIE", "Z?", "Q", "123"} {
		row := "  100     1   100 Ss   Sat Dec 19 12:00:00 2026\n  101   100   100 " + badStat + "   Sat Dec 19 12:00:01 2026\n"
		if _, err := parseSnapshot(row); err == nil {
			t.Fatalf("invalid stat %q was silently accepted or skipped", badStat)
		}
	}
	procs, err := parseSnapshot("  100     1   100 Ss   Sat Dec 19 12:00:00 2026\n  101   100   100 Z+   Sat Dec 19 12:00:01 2026\n  102   100   100 ?E+  Sat Dec 19 12:00:02 2026\n")
	if err != nil || len(procs) != 2 || procs[0].PID != 100 || procs[1].PID != 102 {
		t.Fatalf("valid + zombie + darwin transient snapshot = (%+v, %v), want live PIDs 100 and 102", procs, err)
	}
	if procs, err := parseSnapshot(""); err != nil || len(procs) != 0 {
		t.Fatalf("empty output = (%v, %v), want empty nil", procs, err)
	}
}
