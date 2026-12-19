package bridge

import (
	"bufio"
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/proc"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestRunProcessOnStartFinishRunsOnceOnNormalCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	gate := &Bridge{ctx: ctx, observe: discardObserve}
	cmd := exec.Command("sh", "-c", "printf 'ready\\n'; exec cat")

	var finishCalls int
	var stdoutLine string
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		NeedsStdin: true,
		OnStart: func(stdin io.WriteCloser) (func() error, error) {
			if stdin == nil {
				return nil, errors.New("expected non-nil stdin pipe when NeedsStdin is true")
			}
			return func() error {
				finishCalls++
				return stdin.Close()
			}, nil
		},
		ParseStdout: func(stdout io.Reader) error {
			line, err := bufio.NewReader(stdout).ReadString('\n')
			stdoutLine = line
			return err
		},
	})
	if err != nil {
		t.Fatalf("RunProcess() error = %v, want nil", err)
	}
	if stdoutLine != "ready\n" {
		t.Fatalf("stdout line = %q, want %q", stdoutLine, "ready\n")
	}
	if finishCalls != 1 {
		t.Fatalf("finish hook called %d times, want 1", finishCalls)
	}
}

func TestRunProcessOnStartFinishErrorPropagates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	gate := &Bridge{ctx: ctx, observe: discardObserve}
	cmd := exec.Command("sh", "-c", "printf 'ready\\n'; exec cat")
	wantErr := errors.New("control channel close failed")

	var finishCalls int
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		NeedsStdin: true,
		OnStart: func(stdin io.WriteCloser) (func() error, error) {
			return func() error {
				finishCalls++
				_ = stdin.Close()
				return wantErr
			}, nil
		},
		ParseStdout: func(stdout io.Reader) error {
			_, err := bufio.NewReader(stdout).ReadString('\n')
			return err
		},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("RunProcess() error = %v, want %v", err, wantErr)
	}
	if finishCalls != 1 {
		t.Fatalf("finish hook called %d times, want 1", finishCalls)
	}
}

func TestRunProcessParseStdoutErrorPreservedWithFinishHook(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	gate := &Bridge{ctx: ctx, observe: discardObserve}
	cmd := exec.Command("sh", "-c", "printf 'ready\\n'; exec cat")
	streamErr := errors.New("stdout parse failed")
	finishErr := errors.New("finish cleanup failed")

	var finishCalls int
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		NeedsStdin: true,
		OnStart: func(stdin io.WriteCloser) (func() error, error) {
			return func() error {
				finishCalls++
				_ = stdin.Close()
				return finishErr
			}, nil
		},
		ParseStdout: func(stdout io.Reader) error {
			if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
				return err
			}
			return streamErr
		},
	})
	if !errors.Is(err, streamErr) {
		t.Fatalf("RunProcess() error = %v, want %v", err, streamErr)
	}
	if errors.Is(err, finishErr) {
		t.Fatalf("RunProcess() error = %v, must preserve streamErr over finishErr", err)
	}
	if finishCalls != 1 {
		t.Fatalf("finish hook called %d times, want 1", finishCalls)
	}
}

func TestRunProcessEarlyReturnBeforeParseStdoutRunsFinishOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	observeErr := errors.New("observe native_process failed")
	gate := &Bridge{
		ctx: ctx,
		observe: func(kind string, _ map[string]any) error {
			if kind == "native_process" {
				return observeErr
			}
			return nil
		},
	}
	cmd := exec.Command("sh", "-c", "exec cat")

	var finishCalls int
	var parseCalled bool
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		NeedsStdin: true,
		OnStart: func(stdin io.WriteCloser) (func() error, error) {
			return func() error {
				finishCalls++
				return stdin.Close()
			}, nil
		},
		ParseStdout: func(stdout io.Reader) error {
			parseCalled = true
			return nil
		},
	})
	if !errors.Is(err, observeErr) {
		t.Fatalf("RunProcess() error = %v, want %v", err, observeErr)
	}
	if parseCalled {
		t.Fatal("ParseStdout was called after native_process observation failed")
	}
	if finishCalls != 1 {
		t.Fatalf("finish hook called %d times, want 1", finishCalls)
	}
}

func TestProcessTrackerRetriesDescendantPersistenceAfterFailure(t *testing.T) {
	var calls atomic.Int32
	gate := &Bridge{
		ctx: t.Context(),
		observe: func(kind string, _ map[string]any) error {
			if kind != "native_process_descendants" {
				return nil
			}
			if calls.Add(1) == 1 {
				return errors.New("transient sqlite busy")
			}
			return nil
		},
	}
	tracker := newProcessTracker(nil, proc.Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}, true, gate)
	tracker.tracked[200] = proc.Identity{PID: 200, PPID: 100, PGID: 200, Start: "Sat Dec 19 12:00:01 2026"}

	if err := tracker.persistEscaped(); err == nil {
		t.Fatal("first persistEscaped should have failed")
	}
	// Failure must not advance lastEmittedKey; second attempt must retry and succeed.
	if err := tracker.persistEscaped(); err != nil {
		t.Fatalf("second persistEscaped error = %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("persist calls = %d, want 2", calls.Load())
	}
	// Third attempt with identical set is now deduplicated.
	if err := tracker.persistEscaped(); err != nil {
		t.Fatalf("third persistEscaped error = %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected deduplication after successful persist, calls = %d", calls.Load())
	}
}

func TestRunProcessTerminalCloseStdoutLeaderHangs(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix signal test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	gate := &Bridge{ctx: ctx, observe: discardObserve}
	// Emit terminal line, close stdout explicitly (exec 1>&-), ignore SIGTERM,
	// and hang forever. RunProcess must still bound cmd.Wait() once MarkTerminal ran.
	cmd := exec.Command("sh", "-c", `trap '' TERM; printf 'done\n'; exec 1>&-; exec 2>&-; sleep 30`)

	started := time.Now()
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil {
				return err
			}
			if strings.TrimSpace(line) == "done" {
				gate.MarkTerminal()
			}
			// Drain until real EOF (stdout was closed by leader).
			_, _ = io.Copy(io.Discard, stdout)
			return nil
		},
	})
	if time.Since(started) > 5*time.Second {
		t.Fatalf("leader hanging after stdout EOF was not bounded: %s", time.Since(started))
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureProcess {
		t.Fatalf("force-killed hung leader returned %v (kind=%q), want FailureProcess", err, kind)
	}
	if alive, groupErr := proc.GroupAlive(cmd.Process.Pid); groupErr != nil || alive {
		t.Fatalf("hung leader group still alive: alive=%v err=%v", alive, groupErr)
	}
}

func TestRunProcessEscapedChildHoldingOnlyStderrReportsUncertain(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix setsid test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pidFile := filepath.Join(t.TempDir(), "stderr-child.pid")
	t.Cleanup(func() {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return
		}
		parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
		if len(parts) == 2 {
			if pid, err := strconv.Atoi(parts[0]); err == nil && pid > 1 {
				if cur, err := proc.Inspect(pid); err == nil && cur.Start == parts[1] {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		}
	})

	// Spawn a setsid child that closes stdout, inherits ONLY stderr, wait until
	// the grandchild records its pid+start to pidFile (so the test can never
	// vacuously pass before pidFile appears), then emit "done\n" and exit so
	// the child reparents before observation.
	py := `import os, subprocess, sys, time
pid_file = sys.argv[1]
child = subprocess.Popen(
    ["python3", "-c", "import os, subprocess, sys, time\np = os.getpid()\nstart = ' '.join(subprocess.check_output(['ps','-p',str(p),'-o','lstart='], env=dict(os.environ, LC_ALL='C')).decode().split())\nwith open(sys.argv[1]+'.tmp','w') as f: f.write(f'{p}\\n{start}\\n')\nos.replace(sys.argv[1]+'.tmp', sys.argv[1])\ntime.sleep(30)", pid_file],
    stdin=subprocess.DEVNULL,
    stdout=subprocess.DEVNULL,
    stderr=None,
    start_new_session=True,
)
deadline = time.time() + 5
while not os.path.exists(pid_file) and time.time() < deadline:
    time.sleep(0.01)
sys.stdout.write("done\n")
sys.stdout.flush()
`
	gate := &Bridge{ctx: ctx, observe: discardObserve}
	cmd := exec.Command("python3", "-c", py, pidFile)
	started := time.Now()
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil {
				return err
			}
			if strings.TrimSpace(line) == "done" {
				gate.MarkTerminal()
			}
			_, _ = io.Copy(io.Discard, stdout)
			return nil
		},
	})
	if time.Since(started) > 6*time.Second {
		t.Fatalf("stderr-holding escaped child blocked RunProcess: %s", time.Since(started))
	}
	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("expected stderr-holding child pid file to be recorded before exit: %v", readErr)
	}
	parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
	if len(parts) != 2 {
		t.Fatalf("malformed pid file %q", string(raw))
	}
	childPID, parseErr := strconv.Atoi(parts[0])
	if parseErr != nil || childPID <= 1 {
		t.Fatalf("invalid child pid in %q", string(raw))
	}
	if err == nil {
		if cur, inspErr := proc.Inspect(childPID); inspErr == nil && cur.Start == parts[1] {
			t.Fatalf("escaped stderr-holding child %d survived while RunProcess returned nil", childPID)
		}
		return
	}
	if kind := contract.FailureKindOf(err); kind != contract.FailureProcessUncertain {
		t.Fatalf("stderr-holding escaped child returned %v (kind=%q), want FailureProcessUncertain", err, kind)
	}
	if cur, inspErr := proc.Inspect(childPID); inspErr == nil && cur.Start == parts[1] {
		if !contract.HasUntrackedProcessUncertainty(err) {
			t.Fatalf("escaped untracked stderr-holding child did not carry UntrackedProcess flag: %v", err)
		}
	}
}

func TestProcessTrackerPostStopSnapshotFailureDoesNotKillGroup(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix signal test")
	}
	realPS, err := exec.LookPath("ps")
	if err != nil {
		t.Skip("ps unavailable")
	}

	// Verify both pre-StartWait (root handle fallback ONLY, never -pgid) and
	// post-StartWait (zero unverified SIGKILL) when the post-SIGSTOP snapshot fails.
	for _, afterStartWait := range []bool{false, true} {
		name := "pre_start_wait_no_pgid_kill"
		if afterStartWait {
			name = "post_start_wait_no_fallback_kill"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			childFile := filepath.Join(dir, "child.pid")
			countFile := filepath.Join(dir, "ps.count")

			// Spawn a leader shell in its own PGID with a child in the SAME PGID.
			script := `sleep 30 &
cpid=$!
cstart=$(LC_ALL=C "` + realPS + `" -p "$cpid" -o lstart= | awk '{$1=$1;print}')
printf '%s\n%s\n' "$cpid" "$cstart" > "` + childFile + `.tmp"
mv "` + childFile + `.tmp" "` + childFile + `"
wait`
			cmd := exec.Command("sh", "-c", script)
			if err := configureProcess(cmd); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}

			var childPID int
			var childStart string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
				if raw, err := os.ReadFile(childFile); err == nil {
					parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
					if len(parts) == 2 {
						if pid, convErr := strconv.Atoi(parts[0]); convErr == nil && pid > 1 && parts[1] != "" {
							childPID, childStart = pid, parts[1]
							break
						}
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			if childPID == 0 {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatal("same-PGID child did not start")
			}

			rootID, err := proc.Inspect(cmd.Process.Pid)
			if err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				t.Fatal(err)
			}

			var waitCh <-chan error
			t.Cleanup(func() {
				// Restore real PATH and cleanly resume/kill any stopped fixture processes.
				if childPID > 1 {
					if out, err := exec.Command(realPS, "-p", strconv.Itoa(childPID), "-o", "lstart=").Output(); err == nil {
						if strings.Join(strings.Fields(string(out)), " ") == childStart {
							_ = syscall.Kill(childPID, syscall.SIGKILL)
						}
					}
				}
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				if waitCh != nil {
					<-waitCh
				} else {
					_ = cmd.Wait()
				}
			})

			tracker := newProcessTracker(cmd, rootID, true, nil)
			if afterStartWait {
				waitCh = tracker.StartWait()
			}

			// Fake ps wrapper installed AFTER StartWait() (so StartWait's
			// initial unreaped snapshot uses real ps): succeed on calls 1
			// (snapshotInMemory) and 2 (pre-SIGSTOP resolve), then fail on
			// call 3 (post-SIGSTOP resolve).
			psScript := `#!/bin/sh
n=0
if [ -f "` + countFile + `" ]; then
    n=$(cat "` + countFile + `")
fi
n=$((n + 1))
printf '%s' "$n" > "` + countFile + `"
if [ "$n" -eq 3 ]; then
    echo "injected ps failure after SIGSTOP" >&2
    exit 1
fi
exec "` + realPS + `" "$@"
`
			if err := os.WriteFile(filepath.Join(dir, "ps"), []byte(psScript), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

			termErr := tracker.TerminateNow()
			if termErr == nil {
				t.Fatal("expected TerminateNow error when post-SIGSTOP snapshot failed")
			}

			// Verify with real ps that the same-PGID child was NOT killed by a
			// negative-PGID SIGKILL fallback (it should remain alive & stopped).
			out, err := exec.Command(realPS, "-p", strconv.Itoa(childPID), "-o", "stat=,lstart=").Output()
			if err != nil {
				t.Fatalf("same-PGID child %d was killed despite post-SIGSTOP snapshot failure: %v", childPID, err)
			}
			fields := strings.Fields(string(out))
			if len(fields) < 6 || strings.HasPrefix(fields[0], "Z") {
				t.Fatalf("same-PGID child %d exited unexpectedly (ps=%q); negative-PGID fallback leaked SIGKILL", childPID, string(out))
			}
			if afterStartWait {
				// After StartWait(), root must ALSO not receive an unverified SIGKILL.
				rootOut, rootErr := exec.Command(realPS, "-p", strconv.Itoa(rootID.PID), "-o", "stat=").Output()
				if rootErr != nil || strings.HasPrefix(strings.TrimSpace(string(rootOut)), "Z") {
					t.Fatalf("root %d was killed after StartWait despite post-SIGSTOP snapshot failure (out=%q err=%v)", rootID.PID, string(rootOut), rootErr)
				}
			}
		})
	}

	t.Run("unowned_wait_started_before_reaped_never_claims_root", func(t *testing.T) {
		unrelated := exec.Command("sleep", "20")
		if err := configureProcess(unrelated); err != nil {
			t.Fatal(err)
		}
		if err := unrelated.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = unrelated.Process.Kill()
			_ = unrelated.Wait()
		})
		// Exact P0-2 window: StartWait has started (waitStarted=true) while
		// reaped is still false (e.g. kernel wait4 reaped PID while cmd.Wait
		// is still draining stdin copy), and root.Start was never recorded.
		tracker := newProcessTracker(unrelated, proc.Identity{}, false, nil)
		tracker.waitStarted.Store(true)
		if err := tracker.TerminateNow(); !errors.Is(err, proc.ErrIdentityMismatch) {
			t.Fatalf("TerminateNow on waitStarted unowned PID = %v, want ErrIdentityMismatch", err)
		}
		if _, err := proc.Inspect(unrelated.Process.Pid); err != nil {
			t.Fatalf("unrelated process %d was signaled during waitStarted window: %v", unrelated.Process.Pid, err)
		}
	})

	t.Run("unowned_reaped_identity_mismatch_never_signals", func(t *testing.T) {
		unrelated := exec.Command("sleep", "20")
		if err := configureProcess(unrelated); err != nil {
			t.Fatal(err)
		}
		if err := unrelated.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = unrelated.Process.Kill()
			_ = unrelated.Wait()
		})
		// Simulate an unowned tracker whose PID was already reaped and reused by unrelated.
		tracker := newProcessTracker(unrelated, proc.Identity{}, false, nil)
		tracker.MarkReaped()
		if err := tracker.TerminateNow(); !errors.Is(err, proc.ErrIdentityMismatch) {
			t.Fatalf("TerminateNow on reaped unowned PID = %v, want ErrIdentityMismatch", err)
		}
		if _, err := proc.Inspect(unrelated.Process.Pid); err != nil {
			t.Fatalf("unrelated process %d was signaled despite ErrIdentityMismatch: %v", unrelated.Process.Pid, err)
		}
	})
}

func TestRunProcessBoundedWhenObserverBlocks(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	origPoll, origStop, origPersist := descendantPollInterval, stopPollingGrace, observerPersistGrace
	descendantPollInterval = 25 * time.Millisecond
	stopPollingGrace = 120 * time.Millisecond
	observerPersistGrace = 120 * time.Millisecond
	t.Cleanup(func() {
		descendantPollInterval, stopPollingGrace, observerPersistGrace = origPoll, origStop, origPersist
	})

	blockCh := make(chan struct{})
	entered := make(chan struct{}, 1)
	t.Cleanup(func() { close(blockCh) })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	gate := &Bridge{
		ctx: ctx,
		observe: func(kind string, _ map[string]any) error {
			if kind == "native_process_descendants" {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-blockCh
			}
			return nil
		},
	}

	// Spawn a leader that starts a setsid child so the poller triggers
	// native_process_descendants (which blocks on blockCh), wait for an
	// explicit releaseFile handshake (written only after observer actually
	// entered blocking state), then emit "done\n" and exit cleanly.
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	releaseFile := filepath.Join(t.TempDir(), "release")
	py := `import os, subprocess, sys, time
release_file = sys.argv[1]
c = subprocess.Popen(["sleep", "30"], start_new_session=True)
sys.stdout.write("ready\n")
sys.stdout.flush()
deadline = time.time() + 5
while not os.path.exists(release_file) and time.time() < deadline:
    time.sleep(0.01)
sys.stdout.write("done\n")
sys.stdout.flush()
`
	cmd := exec.Command("python3", "-c", py, releaseFile)
	started := time.Now()
	observerEntered := false
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			r := bufio.NewReader(stdout)
			terminalSeen := false
			for {
				line, readErr := r.ReadString('\n')
				if strings.TrimSpace(line) == "ready" {
					select {
					case <-entered:
						observerEntered = true
						_ = os.WriteFile(releaseFile, []byte("go"), 0600)
					case <-time.After(3 * time.Second):
						return errors.New("background observer never entered blocking state")
					}
				}
				if strings.TrimSpace(line) == "done" {
					terminalSeen = true
					gate.MarkTerminal()
				}
				if errors.Is(readErr, io.EOF) || (terminalSeen && errors.Is(readErr, os.ErrDeadlineExceeded)) {
					return nil
				}
				if readErr != nil {
					return readErr
				}
			}
		},
	})
	if err != nil {
		t.Fatalf("RunProcess() with blocking observer error = %v", err)
	}
	if !observerEntered {
		t.Fatal("test completed without proving observer entered blocking state")
	}
	if elapsed := time.Since(started); elapsed > 4*time.Second {
		t.Fatalf("RunProcess() stalled on blocked observer: %s", elapsed)
	}
}

func TestConvergeJoinsUntrackedWhenDescendantPersistenceFails(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	realPS, err := exec.LookPath("ps")
	if err != nil {
		t.Skip("ps unavailable")
	}
	dir := t.TempDir()
	// Always fail ps so Converge() returns a normal (non-untracked)
	// FailureProcessUncertain, then persistEscapedBounded fails via observer
	// error and MUST join UntrackedProcess uncertainty.
	psScript := "#!/bin/sh\necho 'ps broken' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "ps"), []byte(psScript), 0700); err != nil {
		t.Fatal(err)
	}
	_ = realPS
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	gate := &Bridge{
		ctx: t.Context(),
		observe: func(kind string, _ map[string]any) error {
			if kind == "native_process_descendants" {
				return errors.New("sqlite busy")
			}
			return nil
		},
	}
	cmd := &exec.Cmd{Process: &os.Process{Pid: 100}}
	tracker := newProcessTracker(cmd, proc.Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}, true, gate)
	tracker.tracked[200] = proc.Identity{PID: 200, PPID: 100, PGID: 200, Start: "Sat Dec 19 12:00:01 2026"}
	tracker.live[200] = tracker.tracked[200]

	err = tracker.Converge()
	if err == nil || contract.FailureKindOf(err) != contract.FailureProcessUncertain {
		t.Fatalf("Converge() = %v, want FailureProcessUncertain", err)
	}
	if !contract.HasUntrackedProcessUncertainty(err) {
		t.Fatalf("Converge() dropped UntrackedProcess flag when descendant persistence failed: %v", err)
	}
}

func TestSnapshotInMemoryAcrossStartWaitNeverClaimsReusedPGIDOrphan(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix process test")
	}
	dir := t.TempDir()
	enteredFile := filepath.Join(dir, "ps-entered")
	releaseFile := filepath.Join(dir, "ps-release")

	// Synthetic ps wrapper that blocks until releaseFile appears (allowing the
	// test to transition tracker through StartWait + reaped while ps is in
	// flight), then returns an unrelated orphan in historical PGID 100 with root gone.
	psScript := `#!/bin/sh
: > "` + enteredFile + `"
while [ ! -f "` + releaseFile + `" ]; do
    sleep 0.01
done
printf '  700     1   100 Ss   Sat Dec 19 14:00:00 2026\n'
`
	if err := os.WriteFile(filepath.Join(dir, "ps"), []byte(psScript), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	tracker := newProcessTracker(nil, proc.Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}, true, nil)
	done := make(chan []proc.Identity, 1)
	go func() {
		done <- tracker.snapshotInMemory()
	}()

	entered := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(enteredFile); err == nil {
			entered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !entered {
		_ = os.WriteFile(releaseFile, []byte("go"), 0600)
		<-done
		t.Fatal("background snapshot did not enter ps")
	}

	// Transition tracker through Wait + reap while ps is in flight.
	tracker.waitStarted.Store(true)
	tracker.MarkReaped()
	if err := os.WriteFile(releaseFile, []byte("go"), 0600); err != nil {
		t.Fatal(err)
	}

	got := <-done
	if len(got) != 0 {
		t.Fatalf("stale pre-Wait snapshot polluted tracked descendants after reap: %+v", got)
	}
	tracker.mu.Lock()
	trackedLen := len(tracker.tracked)
	tracker.mu.Unlock()
	if trackedLen != 0 {
		t.Fatalf("t.tracked len = %d, want 0", trackedLen)
	}
}

func TestRunProcessEarlyFailureDetectsUntrackedSetsidChildHoldingPipe(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix setsid test")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	for _, failAt := range []string{"on_start", "native_process"} {
		t.Run(failAt, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "early-child.pid")
			t.Cleanup(func() {
				raw, err := os.ReadFile(pidFile)
				if err != nil {
					return
				}
				parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
				if len(parts) == 2 {
					if pid, convErr := strconv.Atoi(parts[0]); convErr == nil && pid > 1 {
						if cur, inspErr := proc.Inspect(pid); inspErr == nil && cur.Start == parts[1] {
							_ = syscall.Kill(pid, syscall.SIGKILL)
						}
					}
				}
			})

			// Child inherits ONLY stdout and reparents immediately when parent exits.
			py := `import os, subprocess, sys, time
pid_file = sys.argv[1]
subprocess.Popen(
    ["python3", "-c", "import os, subprocess, sys, time\np = os.getpid()\nstart = ' '.join(subprocess.check_output(['ps','-p',str(p),'-o','lstart='], env=dict(os.environ, LC_ALL='C')).decode().split())\nwith open(sys.argv[1]+'.tmp','w') as f: f.write(f'{p}\\n{start}\\n')\nos.replace(sys.argv[1]+'.tmp', sys.argv[1])\ntime.sleep(30)", pid_file],
    stdin=subprocess.DEVNULL,
    stdout=None,
    stderr=subprocess.DEVNULL,
    start_new_session=True,
)
deadline = time.time() + 5
while not os.path.exists(pid_file) and time.time() < deadline:
    time.sleep(0.01)
`
			origErr := errors.New("injected " + failAt + " failure")
			waitChild := func() {
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
					if _, err := os.Stat(pidFile); err == nil {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			gate := &Bridge{
				ctx: ctx,
				observe: func(kind string, _ map[string]any) error {
					if failAt == "native_process" && kind == "native_process" {
						waitChild()
						return origErr
					}
					return nil
				},
			}
			cmd := exec.Command("python3", "-c", py, pidFile)
			hooks := ProcessHooks{
				ParseStdout: func(io.Reader) error { return nil },
			}
			if failAt == "on_start" {
				hooks.NeedsStdin = true
				hooks.OnStart = func(stdin io.WriteCloser) (func() error, error) {
					waitChild()
					_ = stdin.Close()
					return nil, origErr
				}
			}
			err := RunProcess(ctx, cmd, gate, nil, hooks)
			if !errors.Is(err, origErr) {
				t.Fatalf("original error lost: %v", err)
			}
			raw, readErr := os.ReadFile(pidFile)
			if readErr != nil {
				t.Fatalf("child pid file not recorded: %v", readErr)
			}
			parts := strings.SplitN(strings.TrimSpace(string(raw)), "\n", 2)
			childPID, _ := strconv.Atoi(parts[0])
			if cur, inspErr := proc.Inspect(childPID); inspErr == nil && cur.Start == parts[1] {
				if contract.FailureKindOf(err) != contract.FailureProcessUncertain || !contract.HasUntrackedProcessUncertainty(err) {
					t.Fatalf("surviving untracked stdout-holding child after %s failure did not report UntrackedProcess FailureProcessUncertain: %v", failAt, err)
				}
			}
		})
	}
}

func TestProcessTrackerPrioritizesLiveDescendantOver256HistoricalEntries(t *testing.T) {
	var emitted []map[string]any
	gate := &Bridge{
		ctx: t.Context(),
		observe: func(kind string, data map[string]any) error {
			if kind == "native_process_descendants" {
				if items, ok := data["descendants"].([]map[string]any); ok {
					emitted = items
				}
			}
			return nil
		},
	}
	tracker := newProcessTracker(nil, proc.Identity{PID: 100, PGID: 100, Start: "Sat Dec 19 12:00:00 2026"}, true, gate)
	// Seed 256 historical (dead) low-PID escaped descendants.
	for i := 0; i < 256; i++ {
		pid := 10000 + i
		tracker.tracked[pid] = proc.Identity{PID: pid, PPID: 1, PGID: pid, Start: "Mon Jan  1 00:00:00 2001"}
	}
	// Now record one currently-live high-PID escaped descendant (PID 99001).
	liveDesc := proc.Identity{PID: 99001, PPID: 100, PGID: 99001, Start: "Sat Dec 19 14:00:00 2026"}
	tracker.tracked[liveDesc.PID] = liveDesc
	tracker.live[liveDesc.PID] = liveDesc

	if err := tracker.persistEscaped(); err != nil {
		t.Fatalf("persistEscaped() error = %v", err)
	}
	if len(emitted) != 257 {
		t.Fatalf("emitted len = %d, want 257", len(emitted))
	}
	if emitted[0]["pid"] != liveDesc.PID {
		t.Fatalf("emitted[0].pid = %v, want live high-PID descendant %d placed strictly ahead of 256 historical entries", emitted[0]["pid"], liveDesc.PID)
	}
}
