//go:build linux

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Executable reports that OS-level native isolation is not yet verified on Linux.
func Executable() error {
	return fmt.Errorf("%w: OS-level native isolation is only implemented and verified on macOS", ErrUnavailable)
}

// ProbeLinuxBubblewrap runs one minimal scratch command through bubblewrap and
// reports whether the host kernel allows unprivileged user namespaces.
func ProbeLinuxBubblewrap(ctx context.Context) error {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return fmt.Errorf("%w: linux_bubblewrap_missing: bwrap is not installed", ErrUnavailable)
	}
	scratch, err := os.MkdirTemp("", "cocogem-bwrap-probe-*")
	if err != nil {
		return fmt.Errorf("%w: linux_bwrap_probe_unavailable: a private probe directory could not be created", ErrUnavailable)
	}
	defer os.RemoveAll(scratch)
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, bwrap,
		"--die-with-parent", "--unshare-all", "--new-session",
		"--ro-bind", "/", "/",
		"--bind", scratch, scratch,
		"--tmpfs", "/tmp",
		"/bin/echo", "cocogem-bwrap-probe",
	)
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "cocogem-bwrap-probe") {
		return fmt.Errorf("%w: linux_bwrap_userns_unavailable: the host kernel refused an unprivileged bubblewrap namespace, so no verified Linux test sandbox is available; run_test requests an approval instead of claiming isolation", ErrUnavailable)
	}
	return nil
}

// PrepareCommand fails closed on Linux after running the honest bwrap probe.
func PrepareCommand(ctx context.Context, _ string, _ Policy, _ []string) (Plan, error) {
	if err := ProbeLinuxBubblewrap(ctx); err != nil {
		return Plan{}, err
	}
	return Plan{}, fmt.Errorf("%w: linux_bwrap_userns_unavailable: the kernel permits a probe namespace, but this cross-build has not passed the required real-host boundary tests; run_test stays blocked rather than run with an unverified boundary", ErrUnavailable)
}

// NewNative fails closed on Linux until a verified Linux boundary exists.
func NewNative(string) (*Native, error) {
	return nil, errors.New("native execution isolation is only implemented and verified on macOS")
}

func (s *Native) SetAllowedAddrs([]string)                           {}
func (s *Native) SetHardlinkDenies([]string, bool)                   {}
func (s *Native) SetCA([]byte) error                                 { return ErrUnavailable }
func (s *Native) AddProjectRoots(...string)                          {}
func (s *Native) AddWriteRoots(...string)                            {}
func (s *Native) AddReadOnlyRoot(string)                             {}
func (s *Native) AddDenyWrites(...string)                            {}
func (s *Native) Env() map[string]string                             { return nil }
func (s *Native) Profile(string, []string, []string) (string, error) { return "", ErrUnavailable }
func (s *Native) Wrap(string, string, string) string                 { return "" }
func (s *Native) CanWrap() bool                                      { return false }
