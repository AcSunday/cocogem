package bridge

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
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
