//go:build darwin || linux

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
)

const (
	processHelperEnv   = "COCOGEM_PROCESS_HELPER"
	processModeEnv     = "COCOGEM_PROCESS_MODE"
	processChildEnv    = "COCOGEM_PROCESS_CHILD_PID"
	processReleaseEnv  = "COCOGEM_PROCESS_RELEASE"
	processInitFrame   = `{"type":"system","subtype":"init","session_id":"12345678-1234-4234-8234-123456789abc","tools":[]}`
	processResultFrame = `{"type":"result","subtype":"success","is_error":false}`
	processAuthFrame   = `{"type":"error","error":{"type":"authentication_error","message":"invalid key"}}`
)

func TestManagedCodexWaitsBeforeRefreshingAnActiveSession(t *testing.T) {
	sessionKey := "codex-lock-" + t.Name()
	unlock, err := bridge.AcquireManagedSessionLock(t.Context(), sessionKey, "codex")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unlock)
	request := testRequest()
	request.Executor, request.Model = "codex", "fixture-model"
	request.SessionKey, request.SessionMode, request.SessionID = sessionKey, "resume", fakeSession
	request.ExecutionMode = "full_access"
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	execute := func(context.Context, string, json.RawMessage) (string, error) {
		return "", errors.New("unexpected host tool")
	}
	err = fakeProvider("notice").run(ctx, request, execute, discardObserve, runOptions{SkipCheck: true})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("attempt overlapping the same session: %v", err)
	}
	unlock()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	if err := fakeProvider("notice").run(t.Context(), request, execute, discardObserve, runOptions{SkipCheck: true}); err != nil {
		t.Fatalf("resume after release: %v", err)
	}
}

func TestPiAndCodexSerializeManagedSessionLaunches(t *testing.T) {
	for _, executor := range []string{"pi", "codex"} {
		t.Run(executor, func(t *testing.T) {
			sessionKey := "serialize-" + executor + "-" + t.Name()
			unlock, err := bridge.AcquireManagedSessionLock(t.Context(), sessionKey, executor)
			if err != nil {
				t.Fatalf("first launch: err=%v", err)
			}
			defer unlock()
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			secondUnlock, err := bridge.AcquireManagedSessionLock(ctx, sessionKey, executor)
			if secondUnlock != nil {
				secondUnlock()
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("overlapping launch: %v", err)
			}
		})
	}
}

// TestNativeProcessHelper is a synthetic native CLI. Modes either leave a
// child behind with detached output or wait to be canceled.
func TestNativeProcessHelper(t *testing.T) {
	if os.Getenv(processHelperEnv) != "1" {
		return
	}
	pidFile := os.Getenv(processChildEnv)
	spawn := func() {
		child := exec.Command("sleep", "30")
		// Nil files detach stdio; the child keeps only the inherited group.
		if err := child.Start(); err != nil {
			os.Exit(41)
		}
		if pidFile != "" {
			// Rename keeps the parent from reading a partial pid.
			tmp := pidFile + ".tmp"
			if os.WriteFile(tmp, []byte(strconv.Itoa(child.Process.Pid)), 0600) == nil {
				_ = os.Rename(tmp, pidFile)
			}
		}
	}
	frames := func(text string) {
		if _, err := os.Stdout.WriteString(text); err != nil {
			os.Exit(42)
		}
	}
	releaseFile := os.Getenv(processReleaseEnv)
	waitRelease := func() {
		if releaseFile == "" {
			return
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(releaseFile); err == nil {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
	}
	switch os.Getenv(processModeEnv) {
	case "setsid_stdout_child":
		signal.Ignore(syscall.SIGTERM, syscall.SIGHUP)
		if pidFile != "" {
			if self, err := proc.Inspect(os.Getpid()); err == nil {
				tmp := pidFile + ".tmp"
				if os.WriteFile(tmp, []byte(strconv.Itoa(self.PID)+"\n"+self.Start+"\n"), 0600) == nil {
					_ = os.Rename(tmp, pidFile)
				}
			}
		}
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "cancel_setsid_stdout":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		// Inherit parent stdout & stderr so killing only the parent PGID cannot close the pipe.
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(43)
		}
		frames(processInitFrame + "\n")
		time.Sleep(30 * time.Second)
	case "success_setsid_stdout_observed":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(44)
		}
		frames(processInitFrame + "\n")
		// Wait until the host confirms it snapshotted the setsid child, then emit
		// terminal result and exit cleanly while the child keeps stdout open.
		waitRelease()
		frames(processResultFrame + "\n")
		os.Exit(0)
	case "success_setsid_stdout_escaped":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(44)
		}
		frames(processInitFrame + "\n" + processResultFrame + "\n")
		// Exit immediately so the setsid child reparents before observation.
		os.Exit(0)
	case "auth_error_escaped_stdout":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		// Hold ONLY stdout (leave stderr detached as /dev/null) so stdout EOF
		// verification is proven independently of stderr EOF verification.
		child.Stdout = os.Stdout
		child.Stderr = nil
		if err := child.Start(); err != nil {
			os.Exit(47)
		}
		frames(processInitFrame + "\n" + processAuthFrame + "\n")
		os.Exit(0)
	case "codex_result_stdout_open":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(48)
		}
		frames(`{"type":"thread.started","thread_id":"12345678-1234-4234-8234-123456789abc"}` + "\n" +
			`{"type":"turn.started"}` + "\n")
		waitRelease()
		frames(`{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"done"}}` + "\n" +
			`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}` + "\n")
		os.Exit(0)
	case "pi_result_stdout_open":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(49)
		}
		frames(`{"type":"session","id":"12345678-1234-4234-8234-123456789abc"}` + "\n")
		waitRelease()
		frames(`{"type":"message_start","message":{"role":"assistant"}}` + "\n" +
			`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"done"}}` + "\n" +
			`{"type":"message_end","message":{"role":"assistant","stopReason":"stop"}}` + "\n" +
			`{"type":"agent_settled","aborted":false}` + "\n")
		os.Exit(0)
	case "agy_planner_only_hang":
		frames(`{"event":"init","conversation_id":"12345678-1234-4234-8234-123456789abc"}` + "\n" +
			`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"planner_response","text_delta":"waiting for background command"}}` + "\n")
		time.Sleep(30 * time.Second)
	case "agy_result_stdout_open":
		child := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
		child.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"=setsid_stdout_child", processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(46)
		}
		frames(`{"event":"init","conversation_id":"12345678-1234-4234-8234-123456789abc"}` + "\n")
		waitRelease()
		frames(`{"event":"result","result":{"conversation_id":"12345678-1234-4234-8234-123456789abc","status":"SUCCESS","response":"done"}}` + "\n")
		os.Exit(0)
	case "success_leader_hangs":
		signal.Ignore(syscall.SIGTERM)
		frames(processInitFrame + "\n" + processResultFrame + "\n")
		time.Sleep(30 * time.Second)
	case "cancel_real_pty":
		// Allocate a real PTY session leader (matching agy's run_command PTY
		// topology) that ignores HUP/TERM and keeps parent stdout open.
		py := `import os, pty, signal, subprocess, sys, time
pid_file = sys.argv[1]
pid, fd = pty.fork()
if pid == 0:
    signal.signal(signal.SIGHUP, signal.SIG_IGN)
    signal.signal(signal.SIGTERM, signal.SIG_IGN)
    p = os.getpid()
    start = ' '.join(subprocess.check_output(["ps", "-p", str(p), "-o", "lstart="], env=dict(os.environ, LC_ALL="C")).decode().split())
    tmp = pid_file + ".tmp"
    with open(tmp, "w") as f:
        f.write(f"{p}\n{start}\n")
    os.replace(tmp, pid_file)
    time.sleep(30)
else:
    time.sleep(30)
`
		child := exec.Command("python3", "-c", py, pidFile)
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			os.Exit(45)
		}
		frames(processInitFrame + "\n")
		time.Sleep(30 * time.Second)
	case "success_child":
		spawn()
		frames(processInitFrame + "\n" + processResultFrame + "\n")
		os.Exit(0)
	case "cancel_child":
		spawn()
		frames(processInitFrame + "\n")
		time.Sleep(30 * time.Second)
	case "auth_cancel":
		// One write keeps both frames available even if cancellation kills
		// this process immediately after the test sees the session event.
		frames(processInitFrame + "\n" + processAuthFrame + "\n")
		time.Sleep(30 * time.Second)
	case "leader_child_exit":
		spawn()
		os.Exit(0)
	}
	os.Exit(0)
}

func processHelper(mode, pidFile string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestNativeProcessHelper$")
	cmd.Env = append(os.Environ(), processHelperEnv+"=1", processModeEnv+"="+mode, processChildEnv+"="+pidFile, "GORACE=atexit_sleep_ms=0")
	return cmd
}

// cleanupProcess kills only the group and child this test created.
func cleanupProcess(t *testing.T, cmd *exec.Cmd, pidFile string) {
	t.Helper()
	t.Cleanup(func() {
		if raw, err := os.ReadFile(pidFile); err == nil && cmd.Process != nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
			// Only signal a child still proven to belong to this test's group.
			if current, err := proc.Inspect(pid); err == nil && current.PGID == cmd.Process.Pid {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	})
}

func readChildPID(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(path); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("synthetic child pid was not recorded in %s", path)
	return 0
}

func assertGroupGone(t *testing.T, cmd *exec.Cmd, childPID int) {
	t.Helper()
	if _, err := proc.Inspect(childPID); !errors.Is(err, proc.ErrNotRunning) {
		t.Fatalf("detached child %d survived streamProcess: %v", childPID, err)
	}
	members, err := proc.GroupMembers(cmd.Process.Pid)
	if err != nil {
		t.Fatalf("inspect owned group: %v", err)
	}
	if len(members) != 0 {
		t.Fatalf("owned process group %d still has members %v after streamProcess returned", cmd.Process.Pid, members)
	}
}

func TestStreamProcessReapsDetachedChildAfterSuccessfulTerminal(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate, err := bridge.New(ctx, nil, nil, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd := processHelper("success_child", pidFile)
	cleanupProcess(t, cmd, pidFile)
	if err := streamProcess(ctx, "claude", cmd, gate, live); err != nil {
		t.Fatalf("successful terminal with a detached child failed: %v", err)
	}
	assertGroupGone(t, cmd, readChildPID(t, pidFile))
}

func TestStreamProcessCancellationConvergesGroupBeforeReturn(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observe := func(kind string, _ map[string]any) error {
		if kind == "native_session" {
			cancel()
		}
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd := processHelper("cancel_child", pidFile)
	cleanupProcess(t, cmd, pidFile)
	started := time.Now()
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was not reported: %v", err)
	}
	if kind := contract.FailureKindOf(err); kind != "" {
		t.Fatalf("EOF caused by cancellation was promoted to %s: %v", kind, err)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("cancellation did not converge promptly: %s", time.Since(started))
	}
	assertGroupGone(t, cmd, readChildPID(t, pidFile))
}

func TestStreamProcessKeepsConfirmedFailureNextToCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observe := func(kind string, _ map[string]any) error {
		if kind == "native_session" {
			cancel()
		}
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	pidFile := filepath.Join(t.TempDir(), "unused.pid")
	cmd := processHelper("auth_cancel", "")
	cleanupProcess(t, cmd, pidFile)
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was dropped from the joined failure: %v", err)
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureAuthentication {
		t.Fatalf("structured authentication failure was masked by cancellation: %v", err)
	}
	var failure *contract.Failure
	if !errors.As(err, &failure) || !failure.IsConfirmed() {
		t.Fatalf("failure provenance was lost: %v", err)
	}
}

func TestConvergeProcessGroupWithoutRecordedIdentity(t *testing.T) {
	t.Parallel()
	t.Run("snapshot_before_wait_reaps_unrecorded_leader_child", func(t *testing.T) {
		t.Parallel()
		pidFile := filepath.Join(t.TempDir(), "child.pid")
		cmd := processHelper("leader_child_exit", pidFile)
		if err := bridge.ConfigureProcess(cmd); err != nil {
			t.Fatal(err)
		}
		cleanupProcess(t, cmd, pidFile)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		childPID := readChildPID(t, pidFile)
		// RunProcess creates ProcessTracker before StartWait; StartWait snapshots
		// root's PGID while root is still unreaped, so even a fast-exiting leader
		// whose Start was never recorded cleanly converges its verified child.
		tracker := bridge.NewProcessTracker(cmd, proc.Identity{}, false, nil)
		if err := <-tracker.StartWait(); err != nil {
			t.Fatal(err)
		}
		if err := tracker.Converge(); err != nil {
			t.Fatalf("tracker.Converge() after pre-Wait snapshot failed: %v", err)
		}
		assertGroupGone(t, cmd, childPID)
	})

	t.Run("post_wait_without_snapshot_refuses_blind_signal", func(t *testing.T) {
		t.Parallel()
		pidFile := filepath.Join(t.TempDir(), "child-post-wait.pid")
		cmd := processHelper("leader_child_exit", pidFile)
		if err := bridge.ConfigureProcess(cmd); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		childPID := readChildPID(t, pidFile)
		childID, err := proc.Inspect(childPID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cur, inspErr := proc.Inspect(childID.PID); inspErr == nil && cur.Start == childID.Start {
				_ = syscall.Kill(childID.PID, syscall.SIGKILL)
			}
		})
		// Without a pre-Wait snapshot or recorded Start identity, a reaped root
		// cannot prove ownership continuity of orphans in its historical PGID:
		// ConvergeProcessGroup must refuse to signal and report UntrackedProcess.
		err = bridge.ConvergeProcessGroup(cmd, proc.Identity{}, false)
		if kind := contract.FailureKindOf(err); kind != contract.FailureProcessUncertain || !contract.HasUntrackedProcessUncertainty(err) {
			t.Fatalf("post-Wait unrecorded ConvergeProcessGroup = %v (kind=%q), want UntrackedProcess FailureProcessUncertain", err, kind)
		}
		if cur, inspErr := proc.Inspect(childID.PID); inspErr != nil || cur.Start != childID.Start {
			t.Fatalf("unverified orphan %d was signaled despite missing ownership proof: err=%v", childID.PID, inspErr)
		}
	})
}

func TestConvergeProcessGroupRejectsUnverifiableOwnership(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd := processHelper("leader_child_exit", pidFile)
	if err := bridge.ConfigureProcess(cmd); err != nil {
		t.Fatal(err)
	}
	cleanupProcess(t, cmd, pidFile)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	// A recorded group id that is not the started leader cannot be proven ours.
	err := bridge.ConvergeProcessGroup(cmd, proc.Identity{PID: cmd.Process.Pid, PGID: cmd.Process.Pid + 1}, true)
	if kind := contract.FailureKindOf(err); kind != contract.FailureProcessUncertain {
		t.Fatalf("unverifiable ownership returned %v, want %s", err, contract.FailureProcessUncertain)
	}
}

func TestWatchCancelWaitsForRunningCallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	started, release := make(chan struct{}), make(chan struct{})
	join := bridge.WatchCancel(ctx, func() {
		close(started)
		<-release
	})
	cancel()
	<-started
	returned := make(chan struct{})
	go func() {
		join()
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("join returned while the cancellation callback still ran")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("join did not return after the callback finished")
	}
	join()
}

func TestWatchCancelStopsUnusedCallback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	called := make(chan struct{}, 1)
	join := bridge.WatchCancel(ctx, func() { called <- struct{}{} })
	join()
	join()
	cancel()
	select {
	case <-called:
		t.Fatal("cancellation callback ran after the join stopped it")
	case <-time.After(50 * time.Millisecond):
	}
}

func parseDetachedIdentity(raw string) (int, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(raw), "\n", 2)
	if len(parts) < 2 {
		return 0, "", false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	start := strings.TrimSpace(parts[1])
	if err != nil || pid <= 1 || start == "" {
		return 0, "", false
	}
	return pid, start, true
}

// waitDetachedChild returns an error rather than calling t.Fatalf so it is safe
// to call from parser/observer goroutines without deadlocking RunProcess.
func waitDetachedChild(path string, timeout time.Duration) (int, string, error) {
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(path); err == nil {
			if pid, start, ok := parseDetachedIdentity(string(raw)); ok {
				return pid, start, nil
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0, "", errors.New("detached child identity was not recorded in " + path)
}

func cleanupDetachedPID(t *testing.T, pidFile string) {
	t.Helper()
	t.Cleanup(func() {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		pid, start, ok := parseDetachedIdentity(string(raw))
		if !ok {
			return
		}
		// Always verify Start identity before signaling in test cleanup too.
		cur, err := proc.Inspect(pid)
		if err != nil || cur.Start != start {
			return
		}
		if cur.PGID == pid {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	})
}

func TestStreamProcessCancellationReapsSetsidChildHoldingStdout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pidFile := filepath.Join(t.TempDir(), "setsid-child.pid")
	observe := func(kind string, _ map[string]any) error {
		if kind == "native_session" {
			if _, _, err := waitDetachedChild(pidFile, 5*time.Second); err != nil {
				return err
			}
			cancel()
		}
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	cmd := processHelper("cancel_setsid_stdout", pidFile)
	cleanupProcess(t, cmd, pidFile)
	cleanupDetachedPID(t, pidFile)

	started := time.Now()
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation was not reported: %v", err)
	}
	if time.Since(started) > 6*time.Second {
		t.Fatalf("cancellation blocked on setsid child holding stdout: %s", time.Since(started))
	}
	childPID, _, err := waitDetachedChild(pidFile, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	assertGroupGone(t, cmd, childPID)
}

func TestStreamProcessCancellationReapsRealPTYDescendant(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable for real PTY fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pidFile := filepath.Join(t.TempDir(), "pty-child.pid")
	observe := func(kind string, _ map[string]any) error {
		if kind == "native_session" {
			if _, _, err := waitDetachedChild(pidFile, 5*time.Second); err != nil {
				return err
			}
			cancel()
		}
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	cmd := processHelper("cancel_real_pty", pidFile)
	cleanupProcess(t, cmd, pidFile)
	cleanupDetachedPID(t, pidFile)

	started := time.Now()
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("PTY cancellation was not reported: %v", err)
	}
	if time.Since(started) > 6*time.Second {
		t.Fatalf("PTY cancellation did not converge promptly: %s", time.Since(started))
	}
	childPID, _, err := waitDetachedChild(pidFile, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	assertGroupGone(t, cmd, childPID)
}

func TestStreamProcessPostTerminalBoundsAndReapsObservedSetsidChildHoldingStdout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "post-term-observed-child.pid")
	releaseFile := filepath.Join(dir, "release")
	observe := func(kind string, _ map[string]any) error {
		if kind == "native_process_descendants" {
			_ = os.WriteFile(releaseFile, []byte("go"), 0600)
		}
		return nil
	}
	gate, err := bridge.New(ctx, nil, nil, observe)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	cmd := processHelper("success_setsid_stdout_observed", pidFile)
	cmd.Env = append(cmd.Env, processReleaseEnv+"="+releaseFile)
	cleanupProcess(t, cmd, pidFile)
	cleanupDetachedPID(t, pidFile)

	started := time.Now()
	if err := streamProcess(ctx, "claude", cmd, gate, live); err != nil {
		t.Fatalf("successful terminal with observed setsid child holding stdout failed: %v", err)
	}
	if time.Since(started) > 10*time.Second {
		t.Fatalf("post-terminal drain was not bounded: %s", time.Since(started))
	}
	childPID, _, err := waitDetachedChild(pidFile, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	assertGroupGone(t, cmd, childPID)
}

func TestStreamProcessPostTerminalReportsUncertainWhenUntrackedChildHoldsStdout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	gate, err := bridge.New(ctx, nil, nil, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	pidFile := filepath.Join(t.TempDir(), "post-term-escaped-child.pid")
	cmd := processHelper("success_setsid_stdout_escaped", pidFile)
	cleanupProcess(t, cmd, pidFile)
	cleanupDetachedPID(t, pidFile)

	started := time.Now()
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if time.Since(started) > 8*time.Second {
		t.Fatalf("post-terminal drain was not bounded: %s", time.Since(started))
	}
	childPID, _, waitErr := waitDetachedChild(pidFile, time.Second)
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	if err == nil {
		assertGroupGone(t, cmd, childPID)
		return
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureProcessUncertain {
		t.Fatalf("escaped stdout-holding child returned %v (kind=%q), want FailureProcessUncertain", err, kind)
	}
}

func TestStreamProcessProtocolErrorWithEscapedChildHoldingStdout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	gate, err := bridge.New(ctx, nil, nil, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	pidFile := filepath.Join(t.TempDir(), "auth-escaped-child.pid")
	cmd := processHelper("auth_error_escaped_stdout", pidFile)
	cleanupProcess(t, cmd, pidFile)
	cleanupDetachedPID(t, pidFile)

	started := time.Now()
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if time.Since(started) > 8*time.Second {
		t.Fatalf("auth error with escaped stdout child was not bounded: %s", time.Since(started))
	}
	childPID, _, waitErr := waitDetachedChild(pidFile, 2*time.Second)
	if waitErr != nil {
		t.Fatal(waitErr)
	}
	// Confirmed authentication error must always survive.
	if !strings.Contains(err.Error(), string(contract.FailureAuthentication)) {
		t.Fatalf("confirmed auth failure was lost: %v", err)
	}
	// If the escaped child survived cleanup, FailureProcessUncertain with
	// UntrackedProcess MUST also be joined (even though stdout Read never hit
	// a deadline and stderr was already closed).
	if _, inspErr := proc.Inspect(childPID); inspErr == nil {
		if !strings.Contains(err.Error(), string(contract.FailureProcessUncertain)) || !contract.HasUntrackedProcessUncertainty(err) {
			t.Fatalf("escaped stdout-holding child survived after protocol error without UntrackedProcess FailureProcessUncertain: %v", err)
		}
	}
}

func TestStreamProcessPostTerminalBoundsHungLeader(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	gate, err := bridge.New(ctx, nil, nil, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
	cmd := processHelper("success_leader_hangs", "")
	cleanupProcess(t, cmd, "")

	started := time.Now()
	err = streamProcess(ctx, "claude", cmd, gate, live)
	if time.Since(started) > 8*time.Second {
		t.Fatalf("hung leader after terminal result did not settle in bounded time: %s", time.Since(started))
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureProcess {
		t.Fatalf("hung force-killed leader returned %v (kind=%q), want FailureProcess", err, kind)
	}
	members, groupErr := proc.GroupMembers(cmd.Process.Pid)
	if groupErr != nil || len(members) != 0 {
		t.Fatalf("hung leader group still has members=%v err=%v", members, groupErr)
	}
}

func TestStreamProcessAgyCodexPiPostTerminalReapsSetsidChild(t *testing.T) {
	t.Parallel()
	cases := []struct {
		executor string
		mode     string
	}{
		{executor: "agy", mode: "agy_result_stdout_open"},
		{executor: "codex", mode: "codex_result_stdout_open"},
		{executor: "pi", mode: "pi_result_stdout_open"},
	}
	for _, tc := range cases {
		t.Run(tc.executor, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, tc.executor+"-setsid.pid")
			releaseFile := filepath.Join(dir, "release")
			observe := func(kind string, _ map[string]any) error {
				if kind == "native_process_descendants" {
					_ = os.WriteFile(releaseFile, []byte("go"), 0600)
				}
				return nil
			}
			gate, err := bridge.New(ctx, nil, nil, observe)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(gate.Close)
			live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
			cmd := processHelper(tc.mode, pidFile)
			cmd.Env = append(cmd.Env, processReleaseEnv+"="+releaseFile)
			cleanupProcess(t, cmd, pidFile)
			cleanupDetachedPID(t, pidFile)

			started := time.Now()
			if err := streamProcess(ctx, tc.executor, cmd, gate, live); err != nil {
				t.Fatalf("%s post-terminal with observed setsid child failed: %v", tc.executor, err)
			}
			if time.Since(started) > 10*time.Second {
				t.Fatalf("%s post-terminal drain was not bounded: %s", tc.executor, time.Since(started))
			}
			childPID, _, err := waitDetachedChild(pidFile, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			assertGroupGone(t, cmd, childPID)
		})
	}

	t.Run("agy_missing_result_planner_only_canceled", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		observe := func(kind string, _ map[string]any) error {
			if kind == "thinking" {
				cancel()
			}
			return nil
		}
		gate, err := bridge.New(ctx, nil, nil, observe)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(gate.Close)
		live := bridge.NewLiveness(ctx, cancel, discardObserve, 0, 0, "warn")
		cmd := processHelper("agy_planner_only_hang", "")
		cleanupProcess(t, cmd, "")

		err = streamProcess(ctx, "agy", cmd, gate, live)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("missing-result agy run must report cancellation and never succeed: %v", err)
		}
	})
}
