//go:build darwin || linux

package proc

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestProcHelper(t *testing.T) {
	mode := os.Getenv("COCOGEM_PROC_TEST_MODE")
	if mode == "" {
		return
	}
	if mode == "grandchild" {
		signal.Ignore(syscall.SIGTERM)
		_ = os.WriteFile(os.Getenv("COCOGEM_PROC_TEST_GRANDCHILD_PID"), []byte(strconv.Itoa(os.Getpid())), 0600)
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
	if mode == "session_child" {
		signal.Ignore(syscall.SIGTERM)
		_ = os.WriteFile(os.Getenv("COCOGEM_PROC_TEST_PID"), []byte(strconv.Itoa(os.Getpid())), 0600)
		grand := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
		grand.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=grandchild")
		if err := grand.Start(); err != nil {
			os.Exit(3)
		}
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
	if mode == "session_leader" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
		cmd.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=session_child")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		time.Sleep(20 * time.Second)
		os.Exit(0)
	}
	if mode == "child" {
		signal.Ignore(syscall.SIGTERM)
		_ = os.WriteFile(os.Getenv("COCOGEM_PROC_TEST_PID"), []byte(strconv.Itoa(os.Getpid())), 0600)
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
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()
	var childPID int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(pidFile); err == nil {
			childPID, _ = strconv.Atoi(string(raw))
			if childPID > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("synthetic child did not start")
	}
	leader, err := Inspect(cmd.Process.Pid)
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

func waitPIDFile(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if raw, err := os.ReadFile(path); err == nil {
			if pid, _ := strconv.Atoi(string(raw)); pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for pid file %s", path)
	return 0
}

func TestTerminateStopsDescendantInSeparateSessionAndPGID(t *testing.T) {
	dir := t.TempDir()
	childFile := filepath.Join(dir, "child.pid")
	grandFile := filepath.Join(dir, "grandchild.pid")

	cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	cmd.Env = append(os.Environ(),
		"COCOGEM_PROC_TEST_MODE=session_leader",
		"COCOGEM_PROC_TEST_PID="+childFile,
		"COCOGEM_PROC_TEST_GRANDCHILD_PID="+grandFile,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var childPID, grandPID int
	defer func() {
		if grandPID > 0 {
			_ = syscall.Kill(grandPID, syscall.SIGKILL)
		}
		if childPID > 0 {
			_ = syscall.Kill(-childPID, syscall.SIGKILL)
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()

	childPID = waitPIDFile(t, childFile)
	grandPID = waitPIDFile(t, grandFile)

	leader, err := Inspect(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	child, err := Inspect(childPID)
	if err != nil {
		t.Fatal(err)
	}
	if child.PGID == leader.PGID {
		t.Fatalf("expected detached child in a separate PGID, got leader=%d child=%d", leader.PGID, child.PGID)
	}
	if err := Terminate(leader, 100*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(childPID); err == nil {
		t.Fatalf("detached session child %d remained alive after Terminate", childPID)
	}
	if _, err := Inspect(grandPID); err == nil {
		t.Fatalf("grandchild %d in detached session remained alive after Terminate", grandPID)
	}
}

func TestTerminateRefusesReusedPIDIdentity(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcHelper$")
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd.Env = append(os.Environ(), "COCOGEM_PROC_TEST_MODE=child", "COCOGEM_PROC_TEST_PID="+pidFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	}()
	waitPIDFile(t, pidFile)

	stale := Identity{PID: cmd.Process.Pid, PGID: cmd.Process.Pid, Start: "Mon Jan  1 00:00:00 1990"}
	if err := Terminate(stale, 50*time.Millisecond); err == nil {
		t.Fatal("expected identity mismatch error, got nil")
	}
	if _, err := Inspect(cmd.Process.Pid); err != nil {
		t.Fatalf("live process with mismatched identity was terminated: %v", err)
	}
}
