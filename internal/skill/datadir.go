package skill

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// LocalSkillStatus reports the validation and digest state of one built-in
// skill directory inside the runtime dataDir/skills directory.
type LocalSkillStatus struct {
	Exists     bool
	Valid      bool
	Digest     string
	Info       Info
	Resources  map[string]string
	RawSkillMD string
	Err        string
}

// CustomSkillStatus reports one user-created global skill directory inside
// dataDir/skills whose ID does not collide with a built-in skill.
type CustomSkillStatus struct {
	SkillID    string
	Info       Info
	RawSkillMD string
	Err        string
}

// ValidID reports whether id is a safe lowercase kebab-case skill identifier.
func ValidID(id string) bool {
	return validID(id)
}

// OfficialSkillContentDigest computes the canonical SHA-256 hex digest over a
// built-in skill's own sorted Markdown resources (SKILL.md + references/*.md),
// excluding BOOTSTRAP.md and _shared so three-way update detection only triggers
// when that specific skill actually changes.
func (r *Registry) OfficialSkillContentDigest(id string) string {
	res, ok := r.resources[id]
	if !ok {
		return ""
	}
	return computeSkillResourcesDigest(res)
}

// OfficialSkillResources returns a copy of built-in skill id's official files.
func (r *Registry) OfficialSkillResources(id string) (map[string]string, bool) {
	res, ok := r.resources[id]
	if !ok {
		return nil, false
	}
	cp := make(map[string]string, len(res))
	for k, v := range res {
		cp[k] = v
	}
	return cp, true
}

// OfficialIDs returns all built-in skill IDs in catalogue order.
func (r *Registry) OfficialIDs() []string {
	out := make([]string, 0, len(r.infos))
	for _, info := range r.infos {
		out = append(out, info.ID)
	}
	return out
}

// HasBuiltin reports whether id is a built-in skill compiled into the binary.
func (r *Registry) HasBuiltin(id string) bool {
	_, ok := r.resources[id]
	return ok
}

// DataDir returns the configured global skills directory under COCOGEM_DATA_DIR.
func (r *Registry) DataDir() string {
	if r == nil {
		return ""
	}
	return r.dataDir
}

// ReadOfficial returns the immutable built-in SKILL.md compiled into the binary.
func (r *Registry) ReadOfficial(id string) (string, error) {
	return r.Read(id, "SKILL.md")
}

// ReadGlobal returns the active global SKILL.md content for built-in id from
// dataDir/skills when configured, or from the binary official library otherwise.
func (r *Registry) ReadGlobal(id string) (string, error) {
	if r == nil {
		return "", ErrNotFound
	}
	if r.dataDir != "" {
		st := InspectLocalSkill(r.dataDir, id)
		if !st.Exists {
			return "", ErrNotFound
		}
		if !st.Valid {
			return "", errors.New(st.Err)
		}
		return st.RawSkillMD, nil
	}
	return r.ReadOfficial(id)
}

func computeSkillResourcesDigest(resources map[string]string) string {
	h := sha256.New()
	for _, k := range sortedKeys(resources) {
		norm := strings.ReplaceAll(resources[k], "\r\n", "\n")
		fmt.Fprintf(h, "%s\x00%s\x00", k, norm)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func computeVersionWithShared(sharedDigest string, resources map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", sharedDigest)
	for _, k := range sortedKeys(resources) {
		fmt.Fprintf(h, "%s\x00%s\x00", k, resources[k])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// InspectLocalSkill reads and validates dataDir/<id> without following symlinks
// and without crashing on malformed user edits.
func InspectLocalSkill(dataDir, id string) LocalSkillStatus {
	st := LocalSkillStatus{}
	if !validID(id) {
		st.Err = fmt.Sprintf("invalid skill ID %q", id)
		return st
	}
	skillDir := filepath.Join(dataDir, id)
	dirInfo, err := os.Lstat(skillDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			st.Exists = true
			st.Err = fmt.Sprintf("cannot inspect skill directory: %v", err)
		}
		return st
	}
	st.Exists = true
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		st.Err = "skill path must be a regular directory (symlinks are rejected)"
		return st
	}

	resources := map[string]string{}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	skillInfo, err := os.Lstat(skillPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.Err = "missing SKILL.md"
		} else {
			st.Err = fmt.Sprintf("cannot inspect SKILL.md: %v", err)
		}
		return st
	}
	if skillInfo.Mode()&os.ModeSymlink != 0 || !skillInfo.Mode().IsRegular() {
		st.Err = "SKILL.md must be a regular file (symlinks are rejected)"
		return st
	}
	if skillInfo.Size() > 128<<10 {
		st.Err = "SKILL.md exceeds 128 KiB limit"
		return st
	}
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		st.Err = fmt.Sprintf("cannot read SKILL.md: %v", err)
		return st
	}
	normSkill := strings.ReplaceAll(string(raw), "\r\n", "\n")
	st.RawSkillMD = normSkill
	resources["SKILL.md"] = normSkill

	refsDir := filepath.Join(skillDir, "references")
	if refsInfo, err := os.Lstat(refsDir); err == nil {
		if refsInfo.Mode()&os.ModeSymlink != 0 || !refsInfo.IsDir() {
			st.Err = "references path must be a regular directory"
			return st
		}
		entries, err := os.ReadDir(refsDir)
		if err != nil {
			st.Err = fmt.Sprintf("cannot read references directory: %v", err)
			return st
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			refPath := filepath.Join(refsDir, entry.Name())
			refStat, err := os.Lstat(refPath)
			if err != nil || refStat.Mode()&os.ModeSymlink != 0 || !refStat.Mode().IsRegular() {
				st.Err = fmt.Sprintf("references/%s must be a regular file", entry.Name())
				return st
			}
			if refStat.Size() > 128<<10 {
				st.Err = fmt.Sprintf("references/%s exceeds 128 KiB limit", entry.Name())
				return st
			}
			refBytes, err := os.ReadFile(refPath)
			if err != nil {
				st.Err = fmt.Sprintf("cannot read references/%s: %v", entry.Name(), err)
				return st
			}
			resources["references/"+entry.Name()] = strings.ReplaceAll(string(refBytes), "\r\n", "\n")
		}
	}

	st.Resources = resources
	st.Digest = computeSkillResourcesDigest(resources)
	info, err := parseInfoWithMarkers(id, normSkill, false)
	if err != nil {
		st.Err = err.Error()
		return st
	}
	st.Info = info
	st.Valid = true
	return st
}

// InspectCustomGlobalSkills scans non-built-in valid subdirectories under
// dataDir/skills (up to maxUserSkills) returning metadata, raw content, and any
// validation error so Settings -> Skills -> Advanced can manage them cleanly.
func InspectCustomGlobalSkills(dataDir string, builtinIDs map[string]bool) []CustomSkillStatus {
	out := []CustomSkillStatus{}
	if dataDir == "" {
		return out
	}
	dirInfo, err := os.Lstat(dataDir)
	if err != nil || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return out
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return out
	}
	ids := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !validID(name) || name == SharedSkillID || builtinIDs[name] {
			continue
		}
		ids = append(ids, name)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if len(out) >= maxUserSkills {
			break
		}
		skillDir := filepath.Join(dataDir, id)
		rel, relErr := filepath.Rel(dataDir, filepath.Join(skillDir, "SKILL.md"))
		if relErr != nil || pathscope.SensitivePath(rel) {
			continue
		}
		st := InspectLocalSkill(dataDir, id)
		if !st.Exists {
			continue
		}
		item := CustomSkillStatus{
			SkillID:    id,
			Info:       st.Info,
			RawSkillMD: st.RawSkillMD,
			Err:        st.Err,
		}
		if st.Valid {
			item.Info.Version = contentDigest(st.RawSkillMD)
			item.Info.Project = true
		}
		out = append(out, item)
	}
	return out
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
		return fmt.Errorf("%q must be a real directory (symlinks are rejected)", path)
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
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".skill-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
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

// UnpackOfficialSkill writes a built-in skill's official Markdown resources
// atomically into dataDir/<id> and removes stale official reference files.
func UnpackOfficialSkill(dataDir, id string, resources map[string]string) error {
	if dataDir == "" {
		return errors.New("skills data directory is required")
	}
	if !validID(id) {
		return fmt.Errorf("invalid skill ID %q", id)
	}
	if err := ensureRealDir(dataDir); err != nil {
		return err
	}
	skillDir := filepath.Join(dataDir, id)
	if err := ensureRealDir(skillDir); err != nil {
		return err
	}
	expectedRefs := map[string]bool{}
	for _, rel := range sortedKeys(resources) {
		if rel != "SKILL.md" && !(strings.HasPrefix(rel, "references/") && strings.HasSuffix(rel, ".md")) {
			return fmt.Errorf("unsupported skill resource %q", rel)
		}
		if !fs.ValidPath(rel) || strings.Contains(rel, "\\") {
			return fmt.Errorf("invalid resource path %q", rel)
		}
		target := filepath.Join(skillDir, filepath.FromSlash(rel))
		if err := ensureRealDir(filepath.Dir(target)); err != nil {
			return err
		}
		norm := strings.ReplaceAll(resources[rel], "\r\n", "\n")
		if err := writeFileAtomic(target, []byte(norm)); err != nil {
			return err
		}
		if strings.HasPrefix(rel, "references/") {
			expectedRefs[filepath.Base(target)] = true
		}
	}
	refsDir := filepath.Join(skillDir, "references")
	if refsInfo, err := os.Lstat(refsDir); err == nil && refsInfo.Mode()&os.ModeSymlink == 0 && refsInfo.IsDir() {
		entries, err := os.ReadDir(refsDir)
		if err == nil {
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") && !expectedRefs[entry.Name()] {
					_ = os.Remove(filepath.Join(refsDir, entry.Name()))
				}
			}
		}
	}
	return nil
}

// WriteLocalSkillFile validates and atomically writes dataDir/<id>/SKILL.md.
func WriteLocalSkillFile(dataDir, id, content string) error {
	if dataDir == "" {
		return errors.New("skills data directory is required")
	}
	if !validID(id) {
		return fmt.Errorf("invalid skill ID %q", id)
	}
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	if err := ValidateSkillBody(id, norm, false); err != nil {
		return err
	}
	if err := ensureRealDir(dataDir); err != nil {
		return err
	}
	skillDir := filepath.Join(dataDir, id)
	if err := ensureRealDir(skillDir); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(skillDir, "SKILL.md"), []byte(norm))
}

// DeleteCustomSkillDir removes a non-symlink custom skill directory from dataDir.
func DeleteCustomSkillDir(dataDir, id string) error {
	if dataDir == "" {
		return errors.New("skills data directory is required")
	}
	if !validID(id) {
		return fmt.Errorf("invalid skill ID %q", id)
	}
	skillDir := filepath.Join(dataDir, id)
	info, err := os.Lstat(skillDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("skill path must be a regular directory")
	}
	return os.RemoveAll(skillDir)
}
