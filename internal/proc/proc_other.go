//go:build !darwin && !linux

package proc

import (
	"errors"
	"os"
	"time"
)

// ErrNotRunning means the recorded process is gone or no longer matches.
var ErrNotRunning = errors.New("process is not running")

// ErrIdentityMismatch means a live PID has a different start time than recorded.
var ErrIdentityMismatch = errors.New("process identity no longer matches")

// ErrOwnershipUnverified means remaining processes cannot be proven owned.
var ErrOwnershipUnverified = errors.New("process ownership cannot be verified")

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
	RootReaped     bool
	RootUnreaped   bool
	IsRootReaped   func() bool
	IsRootUnreaped func() bool
}

var errUnsupportedPlatform = errors.New("process ownership checks support macOS and Linux only")

func Inspect(pid int) (Identity, error)        { return Identity{}, errUnsupportedPlatform }
func Self() (Identity, error)                  { return Inspect(os.Getpid()) }
func (id Identity) Alive() bool                { return false }
func Snapshot() ([]Identity, error)            { return nil, errUnsupportedPlatform }
func GroupMembers(int) ([]int, error)          { return nil, errUnsupportedPlatform }
func GroupAlive(int) (bool, error)             { return false, errUnsupportedPlatform }
func Descendants(Identity) ([]Identity, error) { return nil, errUnsupportedPlatform }
func DescendantsTree(Identity, []Identity) ([]Identity, error) {
	return nil, errUnsupportedPlatform
}
func DescendantsTreeWithOptions(Identity, []Identity, TreeOptions) ([]Identity, error) {
	return nil, errUnsupportedPlatform
}
func TreeAlive(Identity, []Identity) (bool, error) { return false, errUnsupportedPlatform }
func TreeAliveWithOptions(Identity, []Identity, TreeOptions) (bool, error) {
	return false, errUnsupportedPlatform
}
func TreeAliveFromSnapshot([]Identity, Identity, []Identity, TreeOptions) (bool, error) {
	return false, errUnsupportedPlatform
}
func Terminate(Identity, time.Duration) error { return errUnsupportedPlatform }
func TerminateTree(Identity, []Identity, time.Duration) error {
	return errUnsupportedPlatform
}
func TerminateTreeWithOptions(Identity, []Identity, time.Duration, TreeOptions) error {
	return errUnsupportedPlatform
}
