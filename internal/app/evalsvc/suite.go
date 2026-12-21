package evalsvc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

const (
	maxSuiteCases     = 50
	maxCaseFiles      = 64
	maxCaseFileBytes  = 256 * 1024
	maxSuiteNameChars = 120
)

func safeRelPath(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsRune(rel, 0) || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", fmt.Errorf("invalid relative path: %q", rel)
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return "", fmt.Errorf("path escapes suite root: %q", rel)
	}
	return clean, nil
}

func computeSuiteDigest(s eval.Suite) string {
	type canonicalCase struct {
		ID           string            `json:"id"`
		Title        string            `json:"title"`
		Goal         string            `json:"goal"`
		OriginTaskID string            `json:"origin_task_id,omitempty"`
		Files        map[string]string `json:"files,omitempty"`
		Grader       eval.GraderSpec   `json:"grader"`
	}
	cases := make([]canonicalCase, len(s.Cases))
	for i, c := range s.Cases {
		cases[i] = canonicalCase{
			ID:           c.ID,
			Title:        c.Title,
			Goal:         c.Goal,
			OriginTaskID: c.OriginTaskID,
			Files:        c.Files,
			Grader:       c.Grader,
		}
	}
	return id.ContentDigestJSON(struct {
		SuiteID string          `json:"suite_id"`
		Name    string          `json:"name"`
		Cases   []canonicalCase `json:"cases"`
	}{SuiteID: s.ID, Name: s.Name, Cases: cases})
}

func validateGrader(g eval.GraderSpec) error {
	switch g.Kind {
	case "go_test":
		if len(g.TestPattern) > 120 {
			return errors.New("test_pattern 过长")
		}
		for _, r := range g.TestPattern {
			if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
				r == '_' || r == '|' || r == '^' || r == '$' || r == '.' || r == '(' || r == ')') {
				return errors.New("test_pattern 只能包含字母、数字和 _|^$.()")
			}
		}
		if g.TargetPath != "" {
			if _, err := safeRelPath(g.TargetPath); err != nil {
				return errors.New("target_path 必须是安全的相对路径")
			}
		}
		return nil
	case "artifact_match":
		if g.DeliverablePath != "" {
			if _, err := safeRelPath(g.DeliverablePath); err != nil {
				return errors.New("deliverable_path 必须是安全的相对路径")
			}
		}
		if len(g.RequiredSubstrings) == 0 && len(g.ForbiddenSubstrings) == 0 {
			return errors.New("artifact_match 至少需要一条包含或禁用断言")
		}
		return nil
	default:
		return errors.New("grader.kind 仅支持 go_test 或 artifact_match")
	}
}

func suiteSnapshotDir(dataDir, suiteID, digest string) string {
	return filepath.Join(dataDir, "eval", "suites", suiteID, strings.TrimPrefix(digest, "sha256:"))
}

func caseSnapshotDir(dataDir, suiteID, digest, caseID string) string {
	return filepath.Join(suiteSnapshotDir(dataDir, suiteID, digest), caseID)
}

func writeSuiteSnapshot(dataDir string, suite eval.Suite, caseFiles map[string]map[string][]byte, prevDigest string) error {
	if dataDir == "" {
		return errors.New("missing data directory")
	}
	target := suiteSnapshotDir(dataDir, suite.ID, suite.Digest)
	if st, err := os.Stat(target); err == nil && st.IsDir() {
		return nil
	}
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	for _, c := range suite.Cases {
		dstCase := filepath.Join(tmp, c.ID)
		if err := os.MkdirAll(dstCase, 0700); err != nil {
			return err
		}
		files, hasNew := caseFiles[c.ID]
		if !hasNew && prevDigest != "" {
			oldCase := caseSnapshotDir(dataDir, suite.ID, prevDigest, c.ID)
			if err := copyDirNoSymlink(oldCase, dstCase); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		for rel, content := range files {
			clean, err := safeRelPath(rel)
			if err != nil {
				return err
			}
			full := filepath.Join(dstCase, filepath.FromSlash(clean))
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				return err
			}
			if err := os.WriteFile(full, content, 0600); err != nil {
				return err
			}
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		if st, statErr := os.Stat(target); statErr == nil && st.IsDir() {
			return nil
		}
		return err
	}
	return nil
}

func validateFixtureFiles(raw map[string]string) (map[string][]byte, map[string]string, error) {
	if len(raw) > maxCaseFiles {
		return nil, nil, fmt.Errorf("单个用例文件数不能超过 %d", maxCaseFiles)
	}
	contents := make(map[string][]byte, len(raw))
	digests := make(map[string]string, len(raw))
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		clean, err := safeRelPath(k)
		if err != nil {
			return nil, nil, err
		}
		b := []byte(raw[k])
		if len(b) > maxCaseFileBytes {
			return nil, nil, fmt.Errorf("文件 %s 超过 %d 字节上限", clean, maxCaseFileBytes)
		}
		contents[clean] = b
		digests[clean] = id.ContentDigestString(string(b))
	}
	return contents, digests, nil
}

func copyDirNoSymlink(src, dst string) error {
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return filepath.WalkDir(resolved, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not allowed in regression fixtures: %s", path)
		}
		rel, err := filepath.Rel(resolved, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		clean, err := safeRelPath(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(clean))
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
}

func readWorkspaceFiles(root string, relPaths []string) (map[string][]byte, map[string]string, error) {
	if root == "" || len(relPaths) == 0 {
		return nil, nil, nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, nil, err
	}
	contents := map[string][]byte{}
	digests := map[string]string{}
	seen := map[string]bool{}
	for _, rel := range slices.Clone(relPaths) {
		clean, err := safeRelPath(rel)
		if err != nil {
			return nil, nil, err
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		full := filepath.Join(resolvedRoot, filepath.FromSlash(clean))
		info, err := os.Lstat(full)
		if err != nil {
			return nil, nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("fixture path must be a regular non-symlink file: %s", clean)
		}
		realPath, err := filepath.EvalSymlinks(full)
		if err != nil || !pathscope.ScopeContains(resolvedRoot, realPath) {
			return nil, nil, fmt.Errorf("fixture path escapes workspace root: %s", clean)
		}
		if info.Size() > maxCaseFileBytes {
			return nil, nil, fmt.Errorf("file %s exceeds %d byte limit", clean, maxCaseFileBytes)
		}
		b, err := os.ReadFile(realPath)
		if err != nil {
			return nil, nil, err
		}
		contents[clean] = b
		digests[clean] = id.ContentDigestString(string(b))
	}
	return contents, digests, nil
}
