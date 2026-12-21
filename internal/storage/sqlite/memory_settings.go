package sqlite

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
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

func (t *Tx) WorkspaceMemoryEnabled(workspaceID string) (bool, error) {
	if workspaceID == "" {
		return false, nil
	}
	var enabled int
	err := t.tx.QueryRowContext(t.ctx, `SELECT memory_enabled FROM workspace_learning_settings WHERE workspace_id=?`, workspaceID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return enabled == 1, err
}

func (t *Tx) SetWorkspaceMemoryEnabled(workspaceID string, enabled bool) error {
	if _, err := t.Workspace(workspaceID); err != nil {
		return err
	}
	flag := 0
	if enabled {
		flag = 1
	}
	return t.exec(`INSERT INTO workspace_learning_settings(workspace_id,memory_enabled,updated_at) VALUES(?,?,?)
		ON CONFLICT(workspace_id) DO UPDATE SET memory_enabled=excluded.memory_enabled,updated_at=excluded.updated_at`,
		workspaceID, flag, time.Now().UTC().Format(time.RFC3339Nano))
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
