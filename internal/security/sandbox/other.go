//go:build !darwin && !linux

package sandbox

import (
	"context"
	"errors"
	"fmt"
)

func Executable() error {
	return fmt.Errorf("%w: OS-level native isolation is only implemented and verified on macOS", ErrUnavailable)
}

func PrepareCommand(context.Context, string, Policy, []string) (Plan, error) {
	return Plan{}, fmt.Errorf("%w: this platform has no verified test sandbox", ErrUnavailable)
}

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
