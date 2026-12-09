package bridge

import (
	"context"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"path/filepath"
	"sync"
)

var (
	managedSessionLocksMu sync.Mutex
	managedSessionLocks   = map[string]chan struct{}{}
)

// acquireManagedSessionLock serializes concurrent Pi/Codex launches that share
// one opaque SessionKey in memory, without creating fake session directories on disk.
func acquireManagedSessionLock(ctx context.Context, sessionKey, executor string) (func(), error) {
	if sessionKey == "" {
		return func() {}, nil
	}
	switch executor {
	case "pi", "codex", "agy":
	default:
		return func() {}, nil
	}
	key := executor + ":" + sessionKey
	managedSessionLocksMu.Lock()
	ch, ok := managedSessionLocks[key]
	if !ok {
		ch = make(chan struct{}, 1)
		managedSessionLocks[key] = ch
	}
	managedSessionLocksMu.Unlock()

	select {
	case ch <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-ch })
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// nativeStateRoot resolves the CLI's own persistent state directory. The host
// never overrides it with a temporary CODEX_HOME/CLAUDE_CONFIG_DIR: OAuth token
// refresh, prompt-cache hits and the user's own terminal history all live there,
// so moving it would fork the user's identity. Each CLI keeps its documented
// location, and a user-set environment variable wins.
//
// A reviewer's disposable verify_dir run opts out (SessionKey == "" and
// ephemeral flags) so a destroyed directory never pollutes that same history.
func nativeStateRoot(executor string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	switch executor {
	case "claude":
		if value := os.Getenv("CLAUDE_CONFIG_DIR"); value != "" {
			return value
		}
		return filepath.Join(home, ".claude")
	case "agy":
		return filepath.Join(home, ".gemini", "antigravity")
	case "codex":
		if value := os.Getenv("CODEX_HOME"); value != "" {
			return value
		}
		return filepath.Join(home, ".codex")
	case "pi":
		if value := os.Getenv("PI_HOME"); value != "" {
			return value
		}
		return filepath.Join(home, ".pi")
	case "opencode":
		if value := os.Getenv("XDG_DATA_HOME"); value != "" {
			return filepath.Join(value, "opencode")
		}
		return filepath.Join(home, ".local", "share", "opencode")
	}
	return ""
}

// managedNativeSession reports whether this attempt may resume a native session
// in the CLI's own state directory. A one-shot reviewer run is explicitly
// ephemeral even when the adapter supports resume.
func managedNativeSession(request contract.Request) bool {
	if request.SessionKey == "" {
		return false
	}
	if request.EphemeralSession {
		return false
	}
	return true
}
