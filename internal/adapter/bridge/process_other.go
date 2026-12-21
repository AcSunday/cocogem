//go:build !darwin && !linux

package bridge

import (
	"errors"
	"os/exec"

	"github.com/AcSunday/cocogem/internal/proc"
)

func configureProcess(*exec.Cmd) error { return errors.New("native CLI supports macOS and Linux only") }
func terminateProcess(*exec.Cmd)       {}
func terminateProcessTree(*exec.Cmd, proc.Identity, bool) []proc.Identity {
	return nil
}
