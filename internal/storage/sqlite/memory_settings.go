package sqlite

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/memory"
)

func (t *Tx) MemorySourceMAC(digest string) (string, error) {
	var raw string
	err := t.tx.QueryRowContext(t.ctx, `SELECT value FROM schema_meta WHERE key='memory_tombstone_salt'`).Scan(&raw)
	if err != nil {
		return "", err
	}
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return "", errors.New("invalid memory tombstone salt")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(digest))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (t *Tx) WorkspaceLearningSettings(workspaceID string) (memory.LearningSettings, error) {
	out := memory.LearningSettings{ReflectionDailyBudget: memory.DefaultReflectionDailyBudget}
	if workspaceID == "" {
		return out, nil
	}
	var memEnabled, refEnabled, budget int
	err := t.tx.QueryRowContext(t.ctx, `SELECT memory_enabled, reflection_enabled, reflection_daily_budget FROM workspace_learning_settings WHERE workspace_id=?`, workspaceID).
		Scan(&memEnabled, &refEnabled, &budget)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.MemoryEnabled = memEnabled == 1
	out.ReflectionEnabled = refEnabled == 1
	out.ReflectionDailyBudget = budget
	return out, nil
}

func (t *Tx) SetWorkspaceLearningSettings(workspaceID string, settings memory.LearningSettings) error {
	if _, err := t.Workspace(workspaceID); err != nil {
		return err
	}
	memFlag, refFlag := 0, 0
	if settings.MemoryEnabled {
		memFlag = 1
	}
	if settings.ReflectionEnabled {
		refFlag = 1
	}
	budget := settings.ReflectionDailyBudget
	if budget < 0 || budget > memory.MaxReflectionDailyBudget {
		return errors.New("reflection daily budget out of range")
	}
	return t.exec(`INSERT INTO workspace_learning_settings(workspace_id,memory_enabled,reflection_enabled,reflection_daily_budget,updated_at) VALUES(?,?,?,?,?)
		ON CONFLICT(workspace_id) DO UPDATE SET memory_enabled=excluded.memory_enabled,reflection_enabled=excluded.reflection_enabled,reflection_daily_budget=excluded.reflection_daily_budget,updated_at=excluded.updated_at`,
		workspaceID, memFlag, refFlag, budget, time.Now().UTC().Format(time.RFC3339Nano))
}

func (t *Tx) WorkspaceMemoryEnabled(workspaceID string) (bool, error) {
	s, err := t.WorkspaceLearningSettings(workspaceID)
	return s.MemoryEnabled, err
}

func (t *Tx) WorkspaceReflectionEnabled(workspaceID string) (bool, error) {
	s, err := t.WorkspaceLearningSettings(workspaceID)
	return s.ReflectionEnabled, err
}

func (t *Tx) SetWorkspaceMemoryEnabled(workspaceID string, enabled bool) error {
	current, err := t.WorkspaceLearningSettings(workspaceID)
	if err != nil {
		return err
	}
	current.MemoryEnabled = enabled
	return t.SetWorkspaceLearningSettings(workspaceID, current)
}

// SealSessionsForMemory seals only managed execution sessions that consumed
// the invalidated memory revision, preserving prompt cache on unaffected turns.
func (t *Tx) SealSessionsForMemory(memoryID string, throughRev int) error {
	const affected = `SELECT a.id FROM attempts a JOIN memory_uses u ON u.attempt_id=a.id
		WHERE u.memory_id=? AND u.rev<=? AND u.event IN ('presented','selected','read','unknown')`
	return t.exec(`UPDATE execution_sessions SET status='sealed',
		body=json_remove(json_set(body,'$.status','sealed','$.acknowledgement','sealed'),'$.native_session_id')
		WHERE thread_id IN (SELECT r.thread_id FROM attempts a JOIN runs r ON r.id=a.run_id WHERE a.id IN (`+affected+`))`, memoryID, throughRev)
}

// SealExecutionSessionsForWorkspace seals all managed execution sessions in an isolated evaluation workspace.
func (t *Tx) SealExecutionSessionsForWorkspace(workspaceID string) error {
	return t.exec(`UPDATE execution_sessions SET status='sealed',
		body=json_remove(json_set(body,'$.status','sealed','$.acknowledgement','sealed'),'$.native_session_id')
		WHERE thread_id IN (SELECT id FROM threads WHERE workspace_id=?)`, workspaceID)
}
