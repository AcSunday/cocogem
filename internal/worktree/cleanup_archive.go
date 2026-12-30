package worktree

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// CleanupEvidence is the entire advisory input. It excludes data, raw file
// contents, absolute locations, repository URLs, identities and credentials.
type CleanupEvidence struct {
	WorkspaceID string         `json:"-"`
	Project     map[string]int `json:"tracked_file_types"`
	Ignored     map[string]int `json:"ignored_file_types"`
	Matching    int            `json:"matching_tracked_stems"`
	Files       int            `json:"files"`
	Bytes       int64          `json:"bytes"`
}

type archivedEntry struct {
	path, digest string
	mode         os.FileMode
	size         int64
}

type archivePlan struct {
	evidence CleanupEvidence
	files    []archivedEntry
	groups   []string
}

func advisoryName(name string) bool {
	return len(name) <= 192 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0 &&
		filepath.IsLocal(name) && !pathscope.SensitivePath(name)
}

func (m *Manager) proposeArchive(ctx context.Context, item domexec.WorkspaceExecution, extra []string) (*archivePlan, error) {
	entries, err := archiveInventory(ctx, item.Path, extra)
	if err != nil {
		return nil, err
	}
	tracked, err := m.gitBinary(ctx, item.Path, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	evidence := CleanupEvidence{WorkspaceID: item.WorkspaceID, Project: map[string]int{}, Ignored: map[string]int{}}
	stems := map[string]bool{}
	for _, name := range splitNUL(tracked) {
		if !pathscope.SensitivePath(name) {
			stems[addFileType(evidence.Project, name)] = true
		}
	}
	for _, entry := range entries {
		if entry.mode.IsRegular() {
			evidence.Files++
			evidence.Bytes += entry.size
			if stems[addFileType(evidence.Ignored, entry.path)] {
				evidence.Matching++
			}
		}
	}
	if evidence.Files == 0 {
		return nil, nil
	}
	return &archivePlan{evidence: evidence, files: entries, groups: slices.Clone(extra)}, nil
}

// Only aggregate short suffixes. The model never sees stems or paths, even
// for research datasets whose project or subject names are confidential.
func addFileType(counts map[string]int, name string) string {
	base := filepath.Base(name)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	label := strings.ToLower(ext)
	if stem == "" || len(ext) <= 1 || len(ext) > 9 || len(counts) >= 24 && counts[label] == 0 ||
		strings.Trim(label[1:], "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		label = "other"
	}
	counts[label]++
	return stem
}

// Only bounded sets of ordinary ignored files can be relocated. Reject
// nested repositories, sensitive names, links, devices and oversized data.
func archiveInventory(ctx context.Context, tree string, extra []string) ([]archivedEntry, error) {
	if len(extra) == 0 || len(extra) > 8 {
		return nil, errCandidateOwnership
	}
	var entries []archivedEntry
	var bytes int64
	for _, group := range extra {
		if !advisoryName(group) {
			return nil, errCandidateOwnership
		}
		base := filepath.Join(tree, group)
		if real, err := canonical(base); err != nil || real != base {
			return nil, errCandidateOwnership
		}
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			rel, err := filepath.Rel(tree, path)
			if err != nil || !advisoryName(rel) || len(entries) >= 1024 {
				return errCandidateOwnership
			}
			st, err := d.Info()
			if err != nil || st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				return errCandidateOwnership
			}
			record := archivedEntry{path: rel, mode: st.Mode()}
			if !st.IsDir() {
				bytes += st.Size()
				if !st.Mode().IsRegular() || bytes > 32<<20 {
					return errCandidateOwnership
				}
				digest, err := digestCopy(ctx, path, st)
				if err != nil {
					return err
				}
				record.digest, record.size = string(digest), st.Size()
			}
			entries = append(entries, record)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// The model cannot nominate paths or authorize deletion. Make an exclusive,
// private, recoverable copy and verify every byte before Git can unlink the
// original. Any error or stale advice leaves the original tree in place.
func (p *archivePlan) preserve(ctx context.Context, item domexec.WorkspaceExecution, extra []string) (string, error) {
	if p == nil || !slices.Equal(extra, p.groups) || !filepath.IsLocal(item.ID) || filepath.Base(item.ID) != item.ID || item.ID == "." {
		return "", errCandidateOwnership
	}
	current, err := archiveInventory(ctx, item.Path, extra)
	if err != nil || !slices.Equal(current, p.files) {
		return "", errCandidateOwnership
	}
	dir := filepath.Join(filepath.Dir(filepath.Dir(item.Path)), "retained")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return "", errCandidateOwnership
	}
	path := filepath.Join(dir, item.ID)
	if st, err := os.Lstat(path); err == nil {
		if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return "", errCandidateOwnership
		}
		if backups, err := archiveInventory(ctx, path, extra); err == nil && slices.Equal(backups, p.files) {
			return path, nil
		}
		// Never overwrite an existing retained directory whose contents do not match.
		return "", errCandidateOwnership
	} else if !os.IsNotExist(err) {
		return "", err
	}
	stage, err := os.MkdirTemp(dir, ".tmp-"+item.ID+"-*")
	if err != nil {
		return "", err
	}
	var dirModes []archivedEntry
	committed := false
	defer func() {
		if !committed {
			for i := len(dirModes) - 1; i >= 0; i-- {
				_ = os.Chmod(filepath.Join(stage, dirModes[i].path), 0700)
			}
			_ = os.RemoveAll(stage)
		}
	}()
	if err := os.Chmod(stage, 0700); err != nil {
		return "", err
	}
	src, err := os.OpenRoot(item.Path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenRoot(stage)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	for _, rec := range p.files {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err := dst.MkdirAll(filepath.Dir(rec.path), 0700); err != nil {
			return "", err
		}
		if rec.mode.IsDir() {
			if err := dst.Mkdir(rec.path, 0700); err != nil {
				return "", err
			}
			dirModes = append(dirModes, rec)
			continue
		}
		if err := preserveFile(src, dst, rec); err != nil {
			return "", err
		}
		if err := dst.Chmod(rec.path, rec.mode.Perm()); err != nil {
			return "", err
		}
	}
	// Apply directory modes post-order so read-only ignored directories (e.g. 0555)
	// stay writable until all children are copied.
	for i := len(dirModes) - 1; i >= 0; i-- {
		if err := dst.Chmod(dirModes[i].path, dirModes[i].mode.Perm()); err != nil {
			return "", err
		}
	}
	if backups, err := archiveInventory(ctx, stage, extra); err != nil || !slices.Equal(backups, p.files) {
		return "", errCandidateOwnership
	}
	if err := os.Rename(stage, path); err != nil {
		return "", err
	}
	committed = true
	return path, nil
}

func preserveFile(src, dst *os.Root, rec archivedEntry) error {
	in, err := src.Open(rec.path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dst.OpenFile(rec.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if n, err := io.Copy(out, io.LimitReader(in, rec.size+1)); err != nil || n != rec.size {
		return errCandidateOwnership
	}
	return out.Sync()
}
