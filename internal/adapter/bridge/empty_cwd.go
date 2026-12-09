package bridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	emptyCWDMu   sync.Mutex
	emptyCWDPath string
)

// EmptyCWD returns a fixed, per-user, read-only (0500) empty directory used as
// cmd.Dir for non-code chats (WorkspaceRoot == ""). Keeping the path constant
// prevents random MkdirTemp paths from busting CLI KV prompt caches and native
// project-indexed session directories, while mode 0500 ensures concurrent CLI
// processes sharing the directory cannot write or interfere with each other.
func EmptyCWD() (string, error) {
	emptyCWDMu.Lock()
	defer emptyCWDMu.Unlock()

	if emptyCWDPath != "" {
		if err := verifyEmptyCWD(emptyCWDPath); err == nil {
			return emptyCWDPath, nil
		}
		emptyCWDPath = ""
	}

	base, err := resolvedTempRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, fmt.Sprintf("cocogem-empty-cwd-%d", os.Getuid()))
	if err := ensureEmptyCWD(dir); err != nil {
		return "", err
	}
	emptyCWDPath = dir
	return dir, nil
}

// ResolveCommandCWD resolves a CLI subprocess working directory, falling back
// to the global fixed read-only EmptyCWD when no workspace root is bound.
func ResolveCommandCWD(workspaceRoot, workingDir string, trustedNative bool) (string, error) {
	if workspaceRoot != "" {
		return workspaceRoot, nil
	}
	if trustedNative && workingDir != "" {
		return workingDir, nil
	}
	emptyDir, err := EmptyCWD()
	if err != nil {
		return "", errors.New("prepare fixed read-only empty CLI working directory")
	}
	return emptyDir, nil
}

func resolvedTempRoot() (string, error) {
	raw := os.TempDir()
	if raw == "" {
		return "", errors.New("temporary directory is unavailable for fixed empty cwd")
	}
	if resolved, err := filepath.EvalSymlinks(raw); err == nil && resolved != "" {
		raw = resolved
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", errors.New("resolve temporary directory for fixed empty cwd")
	}
	return abs, nil
}

func ensureEmptyCWD(dir string) error {
	// Create directly with mode 0500 so we never chmod before verifying
	// Lstat/ownership on a pre-existing path (avoids TOCTOU symlink-follow chmod).
	if mkErr := os.Mkdir(dir, 0500); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
		return fmt.Errorf("create fixed empty cwd: %w", mkErr)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect fixed empty cwd: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("fixed empty cwd path is not a regular directory")
	}
	if err := checkOwnedByCurrentUser(info); err != nil {
		return err
	}
	if info.Mode().Perm()&0222 != 0 {
		if chmodErr := os.Chmod(dir, 0500); chmodErr != nil {
			return fmt.Errorf("lock fixed empty cwd read-only: %w", chmodErr)
		}
	}
	return verifyEmptyCWD(dir)
}

func verifyEmptyCWD(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("fixed empty cwd is not a regular directory")
	}
	if err := checkOwnedByCurrentUser(info); err != nil {
		return err
	}
	if info.Mode().Perm()&0222 != 0 {
		return errors.New("fixed empty cwd must remain read-only")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("fixed empty cwd must remain empty")
	}
	return nil
}

// EnsurePrivateDir ensures dir exists as a non-symlink directory owned by the
// current user with mode 0700 (never following symlinks before chmod).
func EnsurePrivateDir(dir string) error {
	if mkErr := os.Mkdir(dir, 0700); mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
		return fmt.Errorf("create private directory: %w", mkErr)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect private directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("private directory path is not a regular directory")
	}
	if err := checkOwnedByCurrentUser(info); err != nil {
		return err
	}
	if info.Mode().Perm() != 0700 {
		if chmodErr := os.Chmod(dir, 0700); chmodErr != nil {
			return fmt.Errorf("lock private directory permissions: %w", chmodErr)
		}
	}
	return nil
}

// RuntimeCacheDir returns a private per-user runtime directory for stable
// adapter artifacts (such as content-addressed read-only agy rules dirs and
// session-scoped agy config dirs) kept outside user project roots.
// When COCOGEM_DATA_DIR is set (including isolated tests), runtime caches stay
// hermetically scoped inside it instead of writing to the host user cache dir.
func RuntimeCacheDir(parts ...string) (string, error) {
	var base string
	if dataDir := strings.TrimSpace(os.Getenv("COCOGEM_DATA_DIR")); dataDir != "" {
		abs, err := filepath.Abs(dataDir)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(abs, 0700); err != nil {
			return "", err
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != "" {
			abs = resolved
		}
		base = abs
	} else {
		userCache, err := os.UserCacheDir()
		if err != nil || strings.TrimSpace(userCache) == "" {
			return "", errors.New("user cache directory is unavailable for private runtime cache")
		}
		if err := os.MkdirAll(userCache, 0700); err != nil {
			return "", err
		}
		if resolved, rErr := filepath.EvalSymlinks(userCache); rErr == nil && resolved != "" {
			userCache = resolved
		}
		base = userCache
	}
	cur := filepath.Join(base, fmt.Sprintf("cocogem-runtime-%d", os.Getuid()))
	if err := EnsurePrivateDir(cur); err != nil {
		return "", err
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("invalid runtime cache segment: %q", part)
		}
		cur = filepath.Join(cur, part)
		if err := EnsurePrivateDir(cur); err != nil {
			return "", err
		}
	}
	return cur, nil
}
