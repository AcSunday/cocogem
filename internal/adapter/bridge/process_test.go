package bridge

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/proc"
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

func TestBridgeProcessHelper(t *testing.T) {
	mode := os.Getenv("COCOGEM_BRIDGE_PROC_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "detached_child":
		signal.Ignore(syscall.SIGTERM)
		_ = os.WriteFile(os.Getenv("COCOGEM_BRIDGE_CHILD_PID"), []byte(strconv.Itoa(os.Getpid())), 0600)
		_, _ = fmt.Fprintln(os.Stdout, "ready")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "detached_leader":
		child := exec.Command(os.Args[0], "-test.run=^TestBridgeProcessHelper$")
		child.Env = append(os.Environ(), "COCOGEM_BRIDGE_PROC_HELPER=detached_child")
		child.Stdout = os.Stdout
		child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "hanging_after_line":
		_, _ = fmt.Fprintln(os.Stdout, "done")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
}

func TestRunProcessCancelStopsDetachedSessionDescendantHoldingStdout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd := exec.Command(os.Args[0], "-test.run=^TestBridgeProcessHelper$")
	cmd.Env = append(os.Environ(),
		"COCOGEM_BRIDGE_PROC_HELPER=detached_leader",
		"COCOGEM_BRIDGE_CHILD_PID="+pidFile,
	)

	gate := &Bridge{ctx: ctx, observe: discardObserve}
	var childPID int
	defer func() {
		if childPID > 0 {
			_ = syscall.Kill(-childPID, syscall.SIGKILL)
		}
	}()

	started := time.Now()
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			scanner := bufio.NewScanner(stdout)
			for scanner.Scan() {
				if scanner.Text() == "ready" {
					if raw, rerr := os.ReadFile(pidFile); rerr == nil {
						childPID, _ = strconv.Atoi(string(raw))
					}
					cancel()
				}
			}
			return scanner.Err()
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunProcess() error = %v, want context.Canceled", err)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatalf("RunProcess() took %s to cancel with detached stdout holder", time.Since(started))
	}
	if childPID <= 0 {
		t.Fatal("detached child pid was not recorded")
	}
	if _, err := proc.Inspect(childPID); !errors.Is(err, proc.ErrNotRunning) {
		t.Fatalf("detached session child %d survived RunProcess cancellation: err=%v", childPID, err)
	}
}

func TestRunProcessTerminatesHangingLeaderAfterParseStdoutReturns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.Command(os.Args[0], "-test.run=^TestBridgeProcessHelper$")
	cmd.Env = append(os.Environ(), "COCOGEM_BRIDGE_PROC_HELPER=hanging_after_line")
	gate := &Bridge{ctx: ctx, observe: discardObserve}

	started := time.Now()
	var line string
	err := RunProcess(ctx, cmd, gate, nil, ProcessHooks{
		ParseStdout: func(stdout io.Reader) error {
			var rerr error
			line, rerr = bufio.NewReader(stdout).ReadString('\n')
			return rerr
		},
	})
	if line != "done\n" {
		t.Fatalf("stdout line = %q, want %q", line, "done\n")
	}
	if err == nil {
		t.Fatalf("expected non-nil error after killing hanging leader")
	}
	if time.Since(started) > 6*time.Second {
		t.Fatalf("RunProcess() hung waiting for leader exit: %s", time.Since(started))
	}
	if _, ierr := proc.Inspect(cmd.Process.Pid); !errors.Is(ierr, proc.ErrNotRunning) {
		t.Fatalf("hanging leader %d survived RunProcess return: err=%v", cmd.Process.Pid, ierr)
	}
}
