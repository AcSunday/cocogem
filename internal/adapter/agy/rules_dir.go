package agy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
)

const agyMaxRuleBytes = 24000

var agyRulesDirMu sync.Mutex

// ensureAgyRulesDir materializes staticSystem into a content-addressed,
// read-only (0500 dir, 0400 AGENTS.md) directory outside the workspace so
// repeated turns of the same member pass an identical --add-dir path without
// concurrent write contention or tampering. Oversized prompts exceeding agy's
// 24,000-byte AGENTS.md limit return "" so the driver falls back to passing
// the complete system prompt inline without silent truncation.
func ensureAgyRulesDir(staticSystem string) (string, error) {
	trimmed := strings.TrimSpace(staticSystem)
	if trimmed == "" || len(trimmed) > agyMaxRuleBytes {
		return "", nil
	}
	base, err := bridge.RuntimeCacheDir("agy-rules")
	if err != nil {
		return "", errors.New("locate Antigravity static rules directory")
	}
	sum := sha256.Sum256([]byte(trimmed))
	key := hex.EncodeToString(sum[:12])
	target := filepath.Join(base, key)

	agyRulesDirMu.Lock()
	defer agyRulesDirMu.Unlock()

	if verifyRulesDir(target, trimmed) == nil {
		return target, nil
	}
	// Self-heal a stale/corrupt regular directory before publishing a clean copy.
	if info, statErr := os.Lstat(target); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", errors.New("Antigravity static rules path is not a regular directory")
		}
		if err := os.Chmod(target, 0700); err != nil {
			return "", errors.New("unlock stale Antigravity static rules directory")
		}
		if err := os.RemoveAll(target); err != nil {
			return "", errors.New("clear stale Antigravity static rules directory")
		}
	}

	tmpDir, err := os.MkdirTemp(base, "agy-rules-tmp-*")
	if err != nil {
		return "", errors.New("create staging directory for Antigravity static rules")
	}
	tmpFile := filepath.Join(tmpDir, "AGENTS.md")
	if err := os.WriteFile(tmpFile, []byte(trimmed), 0400); err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", errors.New("write Antigravity static AGENTS.md")
	}
	if err := os.Chmod(tmpDir, 0500); err != nil {
		_ = os.Chmod(tmpDir, 0700)
		_ = os.RemoveAll(tmpDir)
		return "", errors.New("lock Antigravity static rules directory read-only")
	}
	if err := os.Rename(tmpDir, target); err != nil {
		_ = os.Chmod(tmpDir, 0700)
		_ = os.RemoveAll(tmpDir)
		// Another process may have materialized the exact same hash concurrently.
		if verifyRulesDir(target, trimmed) == nil {
			return target, nil
		}
		return "", errors.New("publish Antigravity static rules directory")
	}
	if verifyRulesDir(target, trimmed) != nil {
		return "", errors.New("verify Antigravity static rules directory")
	}
	return target, nil
}

// verifyRulesDir checks that target is a non-symlink read-only directory owned
// by the current user containing solely one regular non-symlink AGENTS.md with
// the exact expected content.
func verifyRulesDir(target, expected string) error {
	dirInfo, err := os.Lstat(target)
	if err != nil {
		return err
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return errors.New("rules directory is not a regular directory")
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].Name() != "AGENTS.md" {
		return errors.New("rules directory must contain only AGENTS.md")
	}
	agentsFile := filepath.Join(target, "AGENTS.md")
	fileInfo, err := os.Lstat(agentsFile)
	if err != nil {
		return err
	}
	if fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() {
		return errors.New("AGENTS.md must be a regular file")
	}
	existing, err := os.ReadFile(agentsFile)
	if err != nil || string(existing) != expected {
		return errors.New("AGENTS.md content mismatch")
	}
	if fileInfo.Mode().Perm()&0277 != 0 {
		if err := os.Chmod(target, 0700); err != nil {
			return err
		}
		if err := os.Chmod(agentsFile, 0400); err != nil {
			return err
		}
	}
	if dirInfo.Mode().Perm()&0277 != 0 {
		if err := os.Chmod(target, 0500); err != nil {
			return err
		}
	}
	return nil
}

// acquireAgySessionConfigDir returns a deterministic per-SessionKey directory
// for agy's ephemeral .agents/{mcp_config.json,hooks.json}, gate-hook.sh and
// settings.json. Keeping the --add-dir path constant across turns preserves
// agy's cross-turn KV prompt cache, while cleanup wipes every token and config
// file immediately when the attempt exits. Concurrent launches sharing one
// SessionKey are already serialized by bridge.StartSession.
func acquireAgySessionConfigDir(sessionKey string) (string, func(), error) {
	base, err := bridge.RuntimeCacheDir("agy-session-cfg")
	if err != nil {
		return "", nil, errors.New("locate Antigravity session configuration directory")
	}
	sum := sha256.Sum256([]byte(sessionKey))
	dir := filepath.Join(base, hex.EncodeToString(sum[:12]))
	if err := bridge.EnsurePrivateDir(dir); err != nil {
		return "", nil, errors.New("create Antigravity session configuration directory")
	}
	wipeDirContents(dir)
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			wipeDirContents(dir)
		})
	}
	return dir, cleanup, nil
}

func wipeDirContents(dir string) {
	info, err := os.Lstat(dir)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
	}
}
