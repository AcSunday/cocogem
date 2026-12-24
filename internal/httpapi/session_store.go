package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	sessionFileVersion = 1
	maxSessions        = 64
	maxSessionFileSize = 64 * 1024
)

type sessionFile struct {
	Version             int                         `json:"version"`
	PasswordFingerprint string                      `json:"password_fingerprint"`
	Sessions            map[string]persistedSession `json:"sessions"`
}

type persistedSession struct {
	CSRF    string    `json:"csrf"`
	Expires time.Time `json:"expires"`
}

func sessionKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func isSessionKey(key string) bool {
	if len(key) != sha256.Size*2 {
		return false
	}
	for i := range len(key) {
		c := key[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func passwordFingerprint(record *passwordRecord) string {
	if record == nil {
		return ""
	}
	h := sha256.New()
	h.Write(record.Salt)
	h.Write(record.Hash)
	return hex.EncodeToString(h.Sum(nil))
}

func sessionStorePath(authPath string) string {
	return filepath.Join(filepath.Dir(authPath), "sessions.json")
}

// readSessions loads persisted sessions matching the current password record.
// Missing, corrupt, oversized, symlinked, or mismatched files fail closed to
// an empty map so the server stays bootable and requires unlock.
func readSessions(path string, password *passwordRecord, now time.Time) map[string]localSession {
	sessions := map[string]localSession{}
	if path == "" || password == nil {
		return sessions
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSessionFileSize {
		return sessions
	}
	if err := os.Chmod(path, 0600); err != nil {
		return sessions
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return sessions
	}
	var file sessionFile
	if err := json.Unmarshal(data, &file); err != nil {
		return sessions
	}
	if file.Version != sessionFileVersion || !sameSecret(file.PasswordFingerprint, passwordFingerprint(password)) {
		return sessions
	}
	for key, entry := range file.Sessions {
		if !isSessionKey(key) || entry.CSRF == "" || !now.Before(entry.Expires) {
			continue
		}
		if len(sessions) >= maxSessions {
			evictEarliestSession(sessions)
		}
		sessions[key] = localSession{csrf: entry.CSRF, expires: entry.Expires}
	}
	return sessions
}

func evictEarliestSession(sessions map[string]localSession) {
	var oldestKey string
	var oldestExpiry time.Time
	first := true
	for key, session := range sessions {
		if first || session.expires.Before(oldestExpiry) || (session.expires.Equal(oldestExpiry) && key < oldestKey) {
			oldestKey = key
			oldestExpiry = session.expires
			first = false
		}
	}
	if !first {
		delete(sessions, oldestKey)
	}
}

func saveSessions(path string, password *passwordRecord, sessions map[string]localSession) error {
	if path == "" || password == nil {
		return errors.New("session store requires an initialized password")
	}
	persisted := make(map[string]persistedSession, len(sessions))
	for key, session := range sessions {
		persisted[key] = persistedSession{CSRF: session.csrf, Expires: session.expires.UTC()}
	}
	data, err := json.Marshal(sessionFile{
		Version:             sessionFileVersion,
		PasswordFingerprint: passwordFingerprint(password),
		Sessions:            persisted,
	})
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".sessions-*")
	if err != nil {
		return err
	}
	tmpPath := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("save sessions: %w", err)
	}
	cleanup = false
	return nil
}
