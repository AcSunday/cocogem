// Package permissionsvc owns global execution-mode settings, live tool-access
// policy evaluation, conversation grants, disclosure inheritance, and the
// in-memory channel wakeup hub for pending permission decisions.
package permissionsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Error carries a stable machine-readable application contract error code.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string     { return e.Message }
func (e *Error) ErrorCode() string { return e.Code }

// Errorf builds a coded application error.
func Errorf(code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func errorf(code, format string, args ...any) error {
	return Errorf(code, format, args...)
}

// IsCode reports whether err carries the given stable application error code.
func IsCode(err error, code string) bool {
	var appErr *Error
	return errors.As(err, &appErr) && appErr.Code == code
}

// ParseRevision parses an HTTP If-Match header as a positive revision integer.
func ParseRevision(value string) (int, error) {
	var revision int
	if _, err := fmt.Sscanf(value, "%d", &revision); err != nil || revision < 1 {
		return 0, errorf("revision_conflict", "If-Match must contain a positive task revision")
	}
	return revision, nil
}

// Digest returns the canonical SHA-256 hex digest of a JSON-serializable snapshot.
func Digest(value any) string {
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// TaskActions derives the objective action ceiling from the global execution mode.
func TaskActions(mode string, _ domexec.RunInput) []string {
	actions := []string{"read", "publish_artifact", "collaborate", "network", "external"}
	switch mode {
	case domperm.ExecutionWorkspaceAutonomous, domperm.ExecutionFullAccess:
		actions = append(actions, "write", "run_test", "execute", "native_read", "native_write", "native_execute")
	}
	return actions
}

// Service owns global settings, live permission policy evaluation, and the
// in-process decision wakeup hub so WaitForDecision wakes immediately on commit.
type Service struct {
	store          *store.Store
	now            func() string
	defaultRuntime domws.RuntimePolicy
	Skills         *skill.Registry

	waitMu sync.Mutex
	signal chan struct{}
}

// New constructs a permission service with product runtime defaults.
func New(db *store.Store) *Service {
	return NewWithDefaults(db, domws.DefaultRuntimePolicy())
}

// NewWithDefaults constructs a permission service with explicit startup runtime defaults.
func NewWithDefaults(db *store.Store, runtime domws.RuntimePolicy) *Service {
	if runtime.MaxParallelRuns == 0 && runtime.StallAction == "" && runtime.HistoryMessages == 0 && runtime.HistoryTokens == 0 {
		runtime = domws.DefaultRuntimePolicy()
	}
	return &Service{
		store:          db,
		now:            domid.Now,
		defaultRuntime: runtime,
		signal:         make(chan struct{}),
	}
}

// SetClock overrides the service clock (used by deterministic tests).
func (s *Service) SetClock(fn func() string) {
	if fn == nil {
		s.now = domid.Now
		return
	}
	s.now = fn
}

// Now returns the current RFC3339Nano UTC timestamp from the service clock.
func (s *Service) Now() string {
	if s != nil && s.now != nil {
		return s.now()
	}
	return domid.Now()
}

// DefaultRuntimePolicy returns the server's startup/env runtime baseline.
func (s *Service) DefaultRuntimePolicy() domws.RuntimePolicy {
	if s.defaultRuntime.MaxParallelRuns == 0 && s.defaultRuntime.StallAction == "" && s.defaultRuntime.HistoryMessages == 0 && s.defaultRuntime.HistoryTokens == 0 {
		return domws.DefaultRuntimePolicy()
	}
	return s.defaultRuntime
}

// NormalizeSettings resolves an unset RuntimePolicy against startup defaults.
func (s *Service) NormalizeSettings(settings domws.Settings) domws.Settings {
	settings.CollaborationBudget = domtask.NormalizeBudgetPolicy(settings.CollaborationBudget)
	settings.RuntimePolicy = domws.NormalizeRuntimePolicy(settings.RuntimePolicy, s.DefaultRuntimePolicy())
	settings = domws.NormalizeAcceptanceSettings(settings)
	return settings
}

// Settings returns the effective global settings merged with startup defaults.
func (s *Service) Settings(ctx context.Context) (domws.Settings, error) {
	var value domws.Settings
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		value, err = tx.Settings()
		return err
	})
	if err != nil {
		return value, err
	}
	return s.NormalizeSettings(value), nil
}

// waitSignal returns the current broadcast channel before checking SQLite state.
// Closing the channel on commit guarantees zero lost wakeups.
func (s *Service) waitSignal() <-chan struct{} {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	if s.signal == nil {
		s.signal = make(chan struct{})
	}
	return s.signal
}

// Notify wakes all in-process WaitForDecision callers immediately after a
// permission decision, grant change, cancellation, or epoch transition commits.
func (s *Service) Notify() {
	if s == nil {
		return
	}
	s.waitMu.Lock()
	if s.signal != nil {
		close(s.signal)
	}
	s.signal = make(chan struct{})
	s.waitMu.Unlock()
}
