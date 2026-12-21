//go:build darwin || linux

package bridge

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/AcSunday/cocogem/internal/proc"
)

func configureProcess(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	return nil
}

func terminateProcess(cmd *exec.Cmd) {
	_ = terminateProcessTree(cmd, proc.Identity{}, false)
}

// terminateProcessTree snapshots live descendants before killing the root
// process group so children in separate sessions/PGIDs (e.g. PTY shells) do
// not survive reparenting to PID 1.
func terminateProcessTree(cmd *exec.Cmd, identity proc.Identity, recorded bool) []proc.Identity {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return nil
	}
	pid := cmd.Process.Pid
	root := proc.Identity{PID: pid, PGID: pid}
	if recorded {
		if identity.PGID <= 0 || identity.PGID != pid {
			return nil
		}
		root = identity
		if identity.Start != "" {
			if current, err := proc.Inspect(pid); err == nil && current.Start != identity.Start {
				return nil
			}
		}
	}
	descendants, _ := proc.Descendants(root)
	selfPID := os.Getpid()
	selfPGID := syscall.Getpgrp()
	if pid != selfPGID {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	for _, d := range descendants {
		if d.PID == selfPID {
			continue
		}
		if d.PGID > 0 && d.PGID == d.PID && d.PGID != pid && d.PGID != selfPGID {
			_ = syscall.Kill(-d.PGID, syscall.SIGKILL)
			continue
		}
		if d.PID > 0 && d.PGID != pid {
			_ = syscall.Kill(d.PID, syscall.SIGKILL)
		}
	}
	return descendants
}
