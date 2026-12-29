// Package learningsvc orchestrates Cocogem's personalized global RSI and
// long-term memory subsystem: Markdown truth storage, rebuildable SQLite FTS5
// + optional HTTP embedding RAG, bounded read-only model-backed learning,
// pure token daily budgets, QuotaWaits pause, conflict superseding, dormant
// shields, legacy memory migration, and workspace deletion cascades.
package learningsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/adapter/embedding"
	"github.com/AcSunday/cocogem/internal/skill"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
	"github.com/AcSunday/cocogem/internal/storage/learningfs"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// DefaultIdleCooldown is the required idle window after the last run finished
// before background inferred learning executes.
const DefaultIdleCooldown = 2 * time.Minute

// Config configures a learningsvc.Service instance.
type Config struct {
	DataDir      string
	StateDB      *store.Store
	Skills       *skill.Registry
	Model        contract.Model
	Runners      map[string]contract.Runner
	Fallback     contract.Runner
	IdleCooldown time.Duration
	Now          func() time.Time
}

// Service owns the lifecycle of personalized global habits and long-term memory.
type Service struct {
	dataDir      string
	stateDB      *store.Store
	skills       *skill.Registry
	skillSync    *skill.GlobalSyncManager
	fs           *learningfs.Store
	db           *learningdb.Store
	embed        *embedding.Client
	model        contract.Model
	runners      map[string]contract.Runner
	fallback     contract.Runner
	idleCooldown time.Duration
	nowFn        func() time.Time

	modelMu     sync.Mutex // One budgeted background inference at a time.
	settingsMu  sync.Mutex // Serialize partial updates of learning-settings.json.
	mu          sync.Mutex
	onUpdated   func(ctx context.Context, runID, threadID string)
	learningNow atomic.Bool
	lastState   string
	wake        chan struct{}
	done        chan struct{}
	started     atomic.Bool
}

// SetOnUpdated registers a callback fired after a background learning job
// mutates habits or facts (used to emit live SSE learning_updated events).
func (s *Service) SetOnUpdated(fn func(ctx context.Context, runID, threadID string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onUpdated = fn
	s.mu.Unlock()
}

func (s *Service) emitUpdated(ctx context.Context, runID, threadID string) {
	s.mu.Lock()
	fn := s.onUpdated
	s.mu.Unlock()
	if fn != nil {
		fn(ctx, runID, threadID)
	}
}

// New initializes Markdown truth storage, learning.sqlite, global skill sync,
// and the fail-open HTTP embedding client.
func New(cfg Config) (*Service, error) {
	if strings.TrimSpace(cfg.DataDir) == "" {
		return nil, errors.New("learningsvc: DataDir is required")
	}
	fsStore, err := learningfs.New(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("open learningfs: %w", err)
	}
	dbStore, err := learningdb.Open(filepath.Join(cfg.DataDir, "learning.sqlite"))
	if err != nil {
		return nil, fmt.Errorf("open learningdb: %w", err)
	}
	cooldown := cfg.IdleCooldown
	if cooldown <= 0 {
		if raw := strings.TrimSpace(os.Getenv("COCOGEM_LEARNING_IDLE_COOLDOWN")); raw != "" {
			if parsed, pErr := time.ParseDuration(raw); pErr == nil && parsed >= 0 {
				cooldown = parsed
			}
		}
	}
	if cooldown <= 0 {
		cooldown = DefaultIdleCooldown
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	s := &Service{
		dataDir:      fsStore.DataDir(),
		stateDB:      cfg.StateDB,
		skills:       cfg.Skills,
		skillSync:    skill.NewGlobalSyncManager(cfg.Skills),
		fs:           fsStore,
		db:           dbStore,
		embed:        embedding.New(),
		model:        cfg.Model,
		runners:      cfg.Runners,
		fallback:     cfg.Fallback,
		idleCooldown: cooldown,
		nowFn:        nowFn,
		lastState:    "idle",
		wake:         make(chan struct{}, 1),
		done:         make(chan struct{}),
	}
	return s, nil
}

// Close releases learning.sqlite after Wait() returns.
func (s *Service) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Bootstrap reconciles unpacked built-in skills, rebuilds/syncs learning.sqlite
// from Markdown truth storage, runs one-time idempotent legacy memory migration,
// requeues interrupted jobs, and performs initial maintenance.
func (s *Service) Bootstrap(ctx context.Context) error {
	if s.skills != nil && s.skills.DataDir() != "" {
		if _, err := s.skillSync.Sync(); err != nil {
			return fmt.Errorf("sync global skills: %w", err)
		}
	}
	if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
		return fmt.Errorf("sync learning index: %w", err)
	}
	if err := s.db.RequeueInterruptedJobs(ctx); err != nil {
		return fmt.Errorf("requeue interrupted learning jobs: %w", err)
	}
	if s.stateDB != nil {
		if _, err := s.MigrateLegacyMemories(ctx); err != nil {
			return fmt.Errorf("migrate legacy memories: %w", err)
		}
	}
	_, _ = s.Maintain(ctx)
	return nil
}

// Notify wakes the background learning loop without blocking callers.
func (s *Service) Notify() {
	if s == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Start runs the bounded background learning worker until ctx is cancelled.
func (s *Service) Start(ctx context.Context) {
	if s == nil || !s.started.CompareAndSwap(false, true) {
		return
	}
	defer close(s.done)
	ticker := time.NewTicker(2 * time.Second)
	maintTicker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	defer maintTicker.Stop()
	for {
		for {
			processed, err := s.ProcessNext(ctx)
			if err != nil || !processed || ctx.Err() != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		case <-maintTicker.C:
			_, _ = s.Maintain(ctx)
		}
	}
}

// Wait blocks until the Start goroutine exits (only when Start was called).
func (s *Service) Wait() {
	if s == nil || !s.started.Load() {
		return
	}
	<-s.done
}

// FS returns the underlying Markdown truth store (used in diagnostics/tests).
func (s *Service) FS() *learningfs.Store { return s.fs }

// DB returns the underlying rebuildable SQLite index store (used in tests).
func (s *Service) DB() *learningdb.Store { return s.db }

// DataDir returns the configured COCOGEM_DATA_DIR.
func (s *Service) DataDir() string { return s.dataDir }

func (s *Service) todayKey() string {
	return s.nowFn().UTC().Format("2006-01-02")
}
