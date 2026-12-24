// Package learningfs manages the native Markdown + YAML frontmatter truth
// source under $COCOGEM_DATA_DIR/{habits,memories} and learning-settings.json.
package learningfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// ScannedFile holds metadata and parsed Entry for one truth-source file.
type ScannedFile struct {
	RelPath string
	AbsPath string
	MtimeNS int64
	Size    int64
	SHA256  string
	Entry   domlearn.Entry
	Err     string
}

// Store owns atomic Markdown reads/writes, secret redaction, broken-file
// isolation, bounded <=200-line index files, and workspace cascade deletion.
type Store struct {
	mu      sync.Mutex
	dataDir string
}

// New constructs a Store rooted at dataDir and ensures base directories exist.
func New(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("dataDir is required")
	}
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	s := &Store{dataDir: abs}
	for _, sub := range []string{
		filepath.Join("habits", "global"),
		filepath.Join("habits", "skills"),
		filepath.Join("habits", "projects"),
		filepath.Join("memories", "global", "topics"),
		filepath.Join("memories", "projects"),
	} {
		if err := ensureRealDir(filepath.Join(abs, sub)); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// DataDir returns the absolute root data directory.
func (s *Store) DataDir() string { return s.dataDir }

// RelativePath returns the canonical relative path for an Entry inside dataDir.
func (s *Store) RelativePath(e domlearn.Entry) (string, error) {
	if !domlearn.IsValidEntryID(e.ID) {
		return "", fmt.Errorf("invalid entry id %q", e.ID)
	}
	if e.Type == domlearn.TypeHabit {
		switch e.Scope {
		case domlearn.ScopeGlobal:
			return filepath.ToSlash(filepath.Join("habits", "global", e.ID+".md")), nil
		case domlearn.ScopeSkill:
			if !domlearn.IsValidEntryID(e.SkillID) {
				return "", fmt.Errorf("invalid skill id %q", e.SkillID)
			}
			return filepath.ToSlash(filepath.Join("habits", "skills", e.SkillID, e.ID+".md")), nil
		case domlearn.ScopeProject:
			if !domlearn.IsValidEntryID(e.WorkspaceID) {
				return "", fmt.Errorf("invalid workspace id %q", e.WorkspaceID)
			}
			return filepath.ToSlash(filepath.Join("habits", "projects", e.WorkspaceID, e.ID+".md")), nil
		}
	}
	if e.Type == domlearn.TypeFact {
		switch e.Scope {
		case domlearn.ScopeGlobal, domlearn.ScopeSkill:
			return filepath.ToSlash(filepath.Join("memories", "global", "topics", e.ID+".md")), nil
		case domlearn.ScopeProject:
			if !domlearn.IsValidEntryID(e.WorkspaceID) {
				return "", fmt.Errorf("invalid workspace id %q", e.WorkspaceID)
			}
			return filepath.ToSlash(filepath.Join("memories", "projects", e.WorkspaceID, "topics", e.ID+".md")), nil
		}
	}
	return "", fmt.Errorf("unsupported type/scope combination: %s/%s", e.Type, e.Scope)
}

// SaveEntry redacts secrets, writes the entry atomically, cleans up any old
// path if its scope changed, and updates bounded <=200-line index files.
func (s *Store) SaveEntry(e domlearn.Entry) (ScannedFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveEntryLocked(e, true)
}

// SaveEntryNoIndex persists an entry (e.g. counter-only updates) without
// rewriting HABITS.md/MEMORY.md, avoiding repeated index fsyncs per turn.
func (s *Store) SaveEntryNoIndex(e domlearn.Entry) (ScannedFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveEntryLocked(e, false)
}

func (s *Store) saveEntryLocked(e domlearn.Entry, rebuildIndex bool) (ScannedFile, error) {
	var sf ScannedFile
	if e.ID == "" {
		e.ID = domid.NewID()
	}
	now := domid.Now()
	if e.CreatedAt == "" {
		e.CreatedAt = now
	}
	e.UpdatedAt = now
	if e.Activation == "" {
		switch {
		case e.Status == domlearn.StatusActive && e.Type == domlearn.TypeHabit && e.Scope == domlearn.ScopeSkill:
			e.Activation = domlearn.ActivationScoped
		case e.Status == domlearn.StatusActive && e.Type == domlearn.TypeHabit:
			e.Activation = domlearn.ActivationAlwaysOn
		default:
			e.Activation = domlearn.ActivationQuery
		}
	}
	// Secret redaction guard before ANY disk persistence.
	e.Title, _ = domlearn.RedactSecrets(strings.TrimSpace(e.Title))
	e.Body, _ = domlearn.RedactSecrets(strings.TrimSpace(e.Body))
	if len(e.Hints) > 0 {
		redacted := make([]string, 0, len(e.Hints))
		for _, h := range e.Hints {
			clean, _ := domlearn.RedactSecrets(strings.TrimSpace(h))
			if clean != "" {
				redacted = append(redacted, clean)
			}
		}
		e.Hints = redacted
	}
	rel, err := s.RelativePath(e)
	if err != nil {
		return sf, err
	}
	target := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	if err := ensureRealDir(filepath.Dir(target)); err != nil {
		return sf, err
	}
	encoded, err := EncodeEntry(e)
	if err != nil {
		return sf, err
	}
	// Locate any prior file with the same ID before moving across scopes.
	var oldPaths []string
	if files, _, scanErr := s.scanAllLocked(); scanErr == nil {
		for _, f := range files {
			if f.Err == "" && f.Entry.ID == e.ID && f.RelPath != rel {
				oldPaths = append(oldPaths, f.AbsPath)
			}
		}
	}
	if err := writeFileAtomic(target, encoded); err != nil {
		return sf, err
	}
	for _, old := range oldPaths {
		_ = os.Remove(old)
	}
	if rebuildIndex || len(oldPaths) > 0 {
		_ = s.rebuildIndexesLocked()
	}
	info, err := os.Lstat(target)
	if err != nil {
		return sf, err
	}
	sum := sha256.Sum256(encoded)
	return ScannedFile{
		RelPath: rel,
		AbsPath: target,
		MtimeNS: info.ModTime().UnixNano(),
		Size:    info.Size(),
		SHA256:  hex.EncodeToString(sum[:]),
		Entry:   e,
	}, nil
}

// EntryExists reports whether a valid Markdown file for id already exists.
func (s *Store) EntryExists(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, _, err := s.scanAllLocked()
	if err != nil {
		return false
	}
	for _, f := range files {
		if f.Err == "" && f.Entry.ID == id {
			return true
		}
	}
	return false
}

// LoadEntry reads one entry by ID from disk.
func (s *Store) LoadEntry(id string) (domlearn.Entry, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, _, err := s.scanAllLocked()
	if err != nil {
		return domlearn.Entry{}, "", err
	}
	for _, f := range files {
		if f.Err == "" && f.Entry.ID == id {
			return f.Entry, f.RelPath, nil
		}
	}
	return domlearn.Entry{}, "", os.ErrNotExist
}

// ScanAll enumerates every entry Markdown file under habits/ and memories/.
// Single broken files are isolated into diagnostics and never abort scanning.
func (s *Store) ScanAll() ([]ScannedFile, []domlearn.FileDiagnostic, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanAllLocked()
}

func (s *Store) scanAllLocked() ([]ScannedFile, []domlearn.FileDiagnostic, error) {
	var files []ScannedFile
	var diags []domlearn.FileDiagnostic
	for _, root := range []string{"habits", "memories"} {
		absRoot := filepath.Join(s.dataDir, root)
		if info, err := os.Lstat(absRoot); err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if d.Type()&os.ModeSymlink != 0 {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(name, ".md") || name == "HABITS.md" || name == "MEMORY.md" {
				return nil
			}
			rel, relErr := filepath.Rel(s.dataDir, path)
			if relErr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			stat, err := os.Lstat(path)
			if err != nil || stat.Mode()&os.ModeSymlink != 0 || !stat.Mode().IsRegular() {
				diags = append(diags, domlearn.FileDiagnostic{Path: rel, Error: "not a regular file (symlinks rejected)"})
				files = append(files, ScannedFile{RelPath: rel, AbsPath: path, Err: "not a regular file (symlinks rejected)"})
				return nil
			}
			if stat.Size() > 256<<10 {
				msg := "file exceeds 256 KiB safety limit"
				diags = append(diags, domlearn.FileDiagnostic{Path: rel, Error: msg})
				files = append(files, ScannedFile{RelPath: rel, AbsPath: path, MtimeNS: stat.ModTime().UnixNano(), Size: stat.Size(), Err: msg})
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				msg := err.Error()
				diags = append(diags, domlearn.FileDiagnostic{Path: rel, Error: msg})
				files = append(files, ScannedFile{RelPath: rel, AbsPath: path, Err: msg})
				return nil
			}
			sum := sha256.Sum256(raw)
			sha := hex.EncodeToString(sum[:])
			entry, parseErr := DecodeEntry(raw)
			if parseErr != nil {
				msg := parseErr.Error()
				diags = append(diags, domlearn.FileDiagnostic{Path: rel, Error: msg})
				files = append(files, ScannedFile{RelPath: rel, AbsPath: path, MtimeNS: stat.ModTime().UnixNano(), Size: stat.Size(), SHA256: sha, Err: msg})
				return nil
			}
			files = append(files, ScannedFile{
				RelPath: rel,
				AbsPath: path,
				MtimeNS: stat.ModTime().UnixNano(),
				Size:    stat.Size(),
				SHA256:  sha,
				Entry:   entry,
			})
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	slices.SortFunc(files, func(a, b ScannedFile) int { return strings.Compare(a.RelPath, b.RelPath) })
	slices.SortFunc(diags, func(a, b domlearn.FileDiagnostic) int { return strings.Compare(a.Path, b.Path) })
	return files, diags, nil
}

// RebuildIndexes regenerates HABITS.md and MEMORY.md short indexes (<=200 lines each).
func (s *Store) RebuildIndexes() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rebuildIndexesLocked()
}

// DeleteWorkspace removes all project-scoped habit and memory files for workspaceID.
func (s *Store) DeleteWorkspace(workspaceID string) error {
	if !domlearn.IsValidEntryID(workspaceID) {
		return fmt.Errorf("invalid workspace id %q", workspaceID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, path := range []string{
		filepath.Join(s.dataDir, "habits", "projects", workspaceID),
		filepath.Join(s.dataDir, "memories", "projects", workspaceID),
	} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return s.rebuildIndexesLocked()
}

func ensureRealDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%q must be a real directory", path)
	}
	return nil
}

func writeFileAtomic(target string, data []byte) error {
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("%q must be a regular file", target)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".learning-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}
