// Package skill manages the read-only collaboration skill registry, combining
// injected built-in skills, optional user skills, and bounded project skills
// with per-run snapshot caching.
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

// SharedSkillID is the read-only pseudoskill exposing the cross-skill reference
// layer. It is never an enableable skill.
const SharedSkillID = "_shared"

// ErrNotFound indicates an unknown skill or a resource outside its allowlist.
var ErrNotFound = errors.New("skill or resource not found")

const (
	maxDescription   = 240
	maxBodyBytes     = 64 << 10
	maxProjectSkills = 32
	maxUserSkills    = 32
)

var requiredDescriptionMarkers = []string{"Use when", "Not for", "Output"}

// Info is the discovery metadata for one skill. Version hashes the entrypoint,
// its references, and (for built-ins) the shared reference layer.
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category,omitempty"`
	Version     string `json:"version"`
	// Project marks a skill discovered read-only from the bound project's
	// .agents/skills directory (or user skill layer) instead of the built-in library.
	Project bool `json:"project,omitempty"`
}

// Option configures a Registry constructed with New.
type Option func(*Registry)

// WithUserDir configures an optional read-only user skill directory merged
// between built-in skills and project skills (Built-in < User < Project, where
// built-in skills are never shadowed and project skills override user skills).
func WithUserDir(dir string) Option {
	return func(r *Registry) {
		r.userDir = strings.TrimSpace(dir)
	}
}

// WithDataDir configures the runtime data directory (<COCOGEM_DATA_DIR>/skills)
// where official built-in skills are unpacked and custom global skills live.
// When set, Snapshot reads built-in and custom global skills live from disk
// while keeping BOOTSTRAP.md and _shared from the running binary.
func WithDataDir(dir string) Option {
	return func(r *Registry) {
		r.dataDir = strings.TrimSpace(dir)
	}
}

// Registry owns the immutable built-in skill bundle and discovers bounded
// data-dir/user/project skills on demand.
type Registry struct {
	bootstrap       string
	infos           []Info
	resources       map[string]map[string]string
	sharedResources map[string]string
	sharedDigest    string
	userDir         string
	dataDir         string
}

// Snapshot is a frozen point-in-time view of Built-in (official or data-dir)
// + Global Custom + User + Project skills for one project root, intended to be
// created once per Run admission or Step execution.
type Snapshot struct {
	reg          *Registry
	builtinInfos []Info
	builtinRes   map[string]map[string]string
	extra        []Info
	extraBody    map[string]string
	extraOrigin  map[string]string
}

// New validates and loads a built-in skill library from builtinFS. Unlike the
// legacy singleton loader, it does not panic on error and does not enforce a
// hardcoded built-in skill count.
func New(builtinFS fs.FS, opts ...Option) (*Registry, error) {
	if builtinFS == nil {
		return nil, errors.New("builtin skill filesystem is required")
	}
	bootstrap, err := fs.ReadFile(builtinFS, "BOOTSTRAP.md")
	if err != nil {
		return nil, fmt.Errorf("read bootstrap: %w", err)
	}
	reg := &Registry{
		bootstrap:       string(bootstrap),
		infos:           []Info{},
		resources:       map[string]map[string]string{},
		sharedResources: map[string]string{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(reg)
		}
	}

	sharedHash := sha256.New()
	if err := fs.WalkDir(builtinFS, SharedSkillID, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		resource := strings.TrimPrefix(name, SharedSkillID+"/")
		if !strings.HasPrefix(resource, "references/") || !strings.HasSuffix(resource, ".md") {
			return fmt.Errorf("unsupported shared resource %q", resource)
		}
		content, readErr := fs.ReadFile(builtinFS, name)
		if readErr != nil {
			return readErr
		}
		reg.sharedResources[resource] = string(content)
		fmt.Fprintf(sharedHash, "%s\x00%s\x00", resource, content)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("read shared references: %w", err)
	}
	sharedDigest := fmt.Sprintf("%x", sharedHash.Sum(nil))
	if len(reg.sharedResources) > 0 {
		reg.sharedDigest = sharedDigest
	}

	entries, err := fs.ReadDir(builtinFS, ".")
	if err != nil {
		return nil, fmt.Errorf("read skill library: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == SharedSkillID {
			continue
		}
		id := entry.Name()
		if !validID(id) {
			return nil, fmt.Errorf("invalid skill ID %q", id)
		}
		resources := map[string]string{}
		hash := sha256.New()
		fmt.Fprintf(hash, "%s\x00", sharedDigest)
		err := fs.WalkDir(builtinFS, id, func(name string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			resource := strings.TrimPrefix(name, id+"/")
			if resource != "SKILL.md" && !(strings.HasPrefix(resource, "references/") && strings.HasSuffix(resource, ".md")) {
				return fmt.Errorf("unsupported skill resource %q", resource)
			}
			content, readErr := fs.ReadFile(builtinFS, name)
			if readErr != nil {
				return readErr
			}
			resources[resource] = string(content)
			fmt.Fprintf(hash, "%s\x00%s\x00", resource, content)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("read skill %q: %w", id, err)
		}
		info, err := parseInfo(id, resources["SKILL.md"])
		if err != nil {
			return nil, err
		}
		info.Version = fmt.Sprintf("%x", hash.Sum(nil))
		reg.infos = append(reg.infos, info)
		reg.resources[id] = resources
	}
	if len(reg.infos) == 0 {
		return nil, errors.New("built-in skill library must contain at least one skill")
	}
	return reg, nil
}

// officialInfos returns the immutable built-in index compiled into the binary.
func (r *Registry) officialInfos() []Info {
	return slices.Clone(r.infos)
}

// List returns a copy of the built-in skill index. When WithDataDir is set,
// valid local built-in metadata and versions override official index entries
// while keeping missing/broken built-in IDs visible so Settings can restore them.
func (r *Registry) List() []Info {
	if r.dataDir == "" {
		return slices.Clone(r.infos)
	}
	out := make([]Info, 0, len(r.infos))
	for _, official := range r.infos {
		st := InspectLocalSkill(r.dataDir, official.ID)
		if st.Exists && st.Valid {
			info := st.Info
			info.Version = computeVersionWithShared(r.sharedDigest, st.Resources)
			out = append(out, info)
			continue
		}
		out = append(out, official)
	}
	return out
}

// SharedReferences returns the sorted cross-skill reference resource paths.
func (r *Registry) SharedReferences() []string {
	out := make([]string, 0, len(r.sharedResources))
	for name := range r.sharedResources {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// Read returns one built-in Markdown resource (or a "_shared" reference). Empty
// resource selects SKILL.md.
func (r *Registry) Read(id, resource string) (string, error) {
	if resource == "" {
		resource = "SKILL.md"
	}
	if !fs.ValidPath(resource) || strings.Contains(resource, "\\") {
		return "", ErrNotFound
	}
	if id == SharedSkillID {
		content, ok := r.sharedResources[resource]
		if !ok {
			return "", ErrNotFound
		}
		return content, nil
	}
	if !validID(id) {
		return "", ErrNotFound
	}
	content, ok := r.resources[id][resource]
	if !ok {
		return "", ErrNotFound
	}
	return content, nil
}

// Resolve canonicalizes a global shared-skill selection against the built-in
// library for write paths. nil means "every built-in" and returns all built-in
// IDs in catalogue order. Unknown IDs, project/user IDs, and the "_shared"
// pseudoskill are rejected.
func (r *Registry) Resolve(selection []string) ([]string, error) {
	if selection == nil {
		out := make([]string, 0, len(r.infos))
		for _, info := range r.infos {
			out = append(out, info.ID)
		}
		return out, nil
	}
	for _, id := range selection {
		if _, ok := r.resources[id]; !ok {
			return nil, fmt.Errorf("unknown skill %q", id)
		}
	}
	out := []string{}
	for _, info := range r.infos {
		if slices.Contains(selection, info.ID) {
			out = append(out, info.ID)
		}
	}
	return out, nil
}

// ResolveTolerant canonicalizes a persisted built-in skill selection for read
// paths (such as Run admission). Unknown or removed IDs and "_shared" are
// ignored so a library change never blocks new or in-flight Runs. The returned
// slice is always non-nil in catalogue order.
func (r *Registry) ResolveTolerant(selection []string) []string {
	infos := r.selectInfos(selection)
	out := make([]string, 0, len(infos))
	for _, info := range infos {
		out = append(out, info.ID)
	}
	return out
}

// Catalogue returns the bootstrap and enabled built-in metadata without bodies.
func (r *Registry) Catalogue(enabledIDs []string) (string, error) {
	return r.catalogueInfos(r.selectInfos(enabledIDs), nil), nil
}

// SnapshotHash identifies the bootstrap and exact enabled built-in skill versions.
func (r *Registry) SnapshotHash(enabledIDs []string) (string, error) {
	return r.snapshotHashInfos(r.selectInfos(enabledIDs), nil, true), nil
}

// Bootstrap returns the raw BOOTSTRAP.md markdown content loaded into this Registry.
func (r *Registry) Bootstrap() string {
	return r.bootstrap
}

// Snapshot discovers and freezes the merged Built-in (official or data-dir)
// < DataDir Custom / User < Project skills for root once so a run admission or
// step can reuse the result without repeated disk scans.
func (r *Registry) Snapshot(root string) *Snapshot {
	builtinInfos := r.infos
	builtinRes := r.resources
	if r.dataDir != "" {
		builtinInfos = make([]Info, 0, len(r.infos))
		builtinRes = make(map[string]map[string]string, len(r.infos))
		for _, official := range r.infos {
			st := InspectLocalSkill(r.dataDir, official.ID)
			if !st.Exists || !st.Valid {
				continue
			}
			info := st.Info
			info.Version = computeVersionWithShared(r.sharedDigest, st.Resources)
			builtinInfos = append(builtinInfos, info)
			builtinRes[official.ID] = st.Resources
		}
	}
	extra, bodies, origins := r.discoverMergedWithOrigin(root)
	return &Snapshot{
		reg:          r,
		builtinInfos: builtinInfos,
		builtinRes:   builtinRes,
		extra:        extra,
		extraBody:    bodies,
		extraOrigin:  origins,
	}
}

// ListFor returns the built-in index plus any merged user and project skills.
func (r *Registry) ListFor(root string) []Info {
	return r.Snapshot(root).List()
}

// ReadFor reads one skill or resource visible to root.
func (r *Registry) ReadFor(root, id, resource string) (string, error) {
	if id == SharedSkillID {
		return r.Read(id, resource)
	}
	if _, builtin := r.resources[id]; builtin {
		return r.Read(id, resource)
	}
	return r.Snapshot(root).Read(id, resource)
}

// CatalogueFor returns the bootstrap and metadata visible to root.
func (r *Registry) CatalogueFor(root string, enabledIDs []string) (string, error) {
	return r.Snapshot(root).Catalogue(enabledIDs)
}

// SnapshotHashFor folds merged user and project skills into the run snapshot.
func (r *Registry) SnapshotHashFor(root string, enabledIDs []string) (string, error) {
	return r.Snapshot(root).SnapshotHash(enabledIDs)
}

// LegacySnapshotHashFor computes the pre-global-settings allowlist hash for a
// historical Run (Run.SkillIDs == nil) where non-nil selection filtered both
// built-in and user/project skills.
func (r *Registry) LegacySnapshotHashFor(root string, selection []string) string {
	return r.Snapshot(root).LegacySnapshotHash(selection)
}

// List returns the frozen skill index (built-in plus discovered user/project).
func (s *Snapshot) List() []Info {
	combined := slices.Clone(s.builtinInfos)
	return append(combined, s.extra...)
}

// Read returns one Markdown resource from this frozen snapshot.
func (s *Snapshot) Read(id, resource string) (string, error) {
	if id == SharedSkillID {
		return s.reg.Read(id, resource)
	}
	if resMap, builtin := s.builtinRes[id]; builtin {
		if resource == "" {
			resource = "SKILL.md"
		}
		if !fs.ValidPath(resource) || strings.Contains(resource, "\\") {
			return "", ErrNotFound
		}
		content, ok := resMap[resource]
		if !ok {
			return "", ErrNotFound
		}
		return content, nil
	}
	content, ok := s.extraBody[id]
	if !ok || (resource != "" && resource != "SKILL.md") {
		return "", ErrNotFound
	}
	return content, nil
}

// Enabled returns the exact skills a Run sees: built-in skills admitted by
// selection plus every discovered user/project skill. selection==nil means
// every built-in. Unknown IDs in selection are ignored on read paths.
func (s *Snapshot) Enabled(selection []string) ([]Info, error) {
	builtin, extra := s.partition(selection)
	return append(builtin, extra...), nil
}

// Catalogue renders the frozen skill index for selection.
func (s *Snapshot) Catalogue(selection []string) (string, error) {
	builtin, extra := s.partition(selection)
	return s.reg.catalogueInfos(builtin, extra), nil
}

// CatalogueInfos renders the bootstrap and metadata for an exact pre-verified
// list of skill Infos (split by info.Project into built-in vs extra skills).
// Runtime prompt generation uses this so the prompt catalogue never diverges
// from the Run's frozen version-verified enabled set.
func (s *Snapshot) CatalogueInfos(infos []Info) string {
	var builtin, extra []Info
	for _, info := range infos {
		if info.Project {
			extra = append(extra, info)
		} else {
			builtin = append(builtin, info)
		}
	}
	return s.reg.catalogueInfos(builtin, extra)
}

// SnapshotHash computes the content hash for selection in this frozen snapshot.
func (s *Snapshot) SnapshotHash(selection []string) (string, error) {
	builtin, extra := s.partition(selection)
	return s.reg.snapshotHashInfos(builtin, extra, true), nil
}

// LegacyEnabled returns the skills admitted under pre-global-settings legacy
// allowlist semantics (for historical Runs with Run.SkillIDs == nil): nil
// enables every built-in and extra skill; a non-nil list enables only
// explicitly listed built-in and extra IDs (unknown IDs are ignored on read).
func (s *Snapshot) LegacyEnabled(selection []string) []Info {
	builtin, extra := s.partitionLegacy(selection)
	return append(builtin, extra...)
}

// LegacySnapshotHash computes the content hash using pre-global-settings legacy
// allowlist semantics for historical Runs (Run.SkillIDs == nil).
func (s *Snapshot) LegacySnapshotHash(selection []string) string {
	builtin, extra := s.partitionLegacy(selection)
	return s.reg.snapshotHashInfos(builtin, extra, false)
}

// partition filters only the built-in library according to selection; discovered
// user and project skills (s.extra) are always available and never shadow
// built-ins. Enabled, Catalogue, and SnapshotHash all share this single source.
func (s *Snapshot) partition(selection []string) ([]Info, []Info) {
	return selectInfosFrom(s.builtinInfos, selection), slices.Clone(s.extra)
}

func (s *Snapshot) partitionLegacy(selection []string) ([]Info, []Info) {
	if selection == nil {
		return slices.Clone(s.builtinInfos), slices.Clone(s.extra)
	}
	builtin := selectInfosFrom(s.builtinInfos, selection)
	extra := []Info{}
	for _, info := range s.extra {
		if slices.Contains(selection, info.ID) {
			extra = append(extra, info)
		}
	}
	return builtin, extra
}

func (r *Registry) selectInfos(selection []string) []Info {
	return selectInfosFrom(r.infos, selection)
}

func selectInfosFrom(all []Info, selection []string) []Info {
	if selection == nil {
		return slices.Clone(all)
	}
	selected := []Info{}
	for _, info := range all {
		if slices.Contains(selection, info.ID) {
			selected = append(selected, info)
		}
	}
	return selected
}

func (r *Registry) catalogueInfos(infos, extra []Info) string {
	if len(infos) == 0 && len(extra) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(r.bootstrap)
	out.WriteString("\n## 本轮启用的技能\n\n")
	for _, info := range infos {
		fmt.Fprintf(&out, "- `%s` — %s（版本 `%s`）\n", info.ID, info.Description, info.Version)
	}
	for _, info := range extra {
		fmt.Fprintf(&out, "- `%s` — %s（项目技能，版本 `%s`）\n", info.ID, info.Description, info.Version)
	}
	if len(r.sharedResources) > 0 {
		out.WriteString("\n## 共享参考\n\n")
		out.WriteString("跨技能方法通过 `read_skill` 读取 `skill_id=\"" + SharedSkillID + "\"`，例如 `references/claim-grounding.md`。\n")
	}
	return out.String()
}

func (r *Registry) snapshotHashInfos(infos, extra []Info, includeSharedWhenExtraOnly bool) string {
	hash := sha256.New()
	if len(infos) > 0 || len(extra) > 0 {
		fmt.Fprintf(hash, "%s\x00", r.bootstrap)
	}
	for _, info := range infos {
		fmt.Fprintf(hash, "%s\x00%s\x00", info.ID, info.Version)
	}
	for _, info := range extra {
		fmt.Fprintf(hash, "project:%s\x00%s\x00", info.ID, info.Version)
	}
	// Built-in skill versions already fold r.sharedDigest; when all built-ins
	// are disabled but extra (project/user) skills remain enabled, "_shared" is
	// still readable so modern snapshots include its digest explicitly.
	if includeSharedWhenExtraOnly && len(infos) == 0 && len(extra) > 0 && r.sharedDigest != "" {
		fmt.Fprintf(hash, "%s\x00%s\x00", SharedSkillID, r.sharedDigest)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func (r *Registry) discoverMerged(root string) ([]Info, map[string]string) {
	infos, bodies, _ := r.discoverMergedWithOrigin(root)
	return infos, bodies
}

func (r *Registry) discoverMergedWithOrigin(root string) ([]Info, map[string]string, map[string]string) {
	merged := map[string]Info{}
	bodies := map[string]string{}
	origins := map[string]string{}
	if r.dataDir != "" {
		if dataInfos, dataBodies, err := r.discoverDir(r.dataDir, r.dataDir, maxUserSkills); err == nil {
			for _, info := range dataInfos {
				merged[info.ID] = info
				bodies[info.ID] = dataBodies[info.ID]
				origins[info.ID] = "user"
			}
		}
	}
	if r.userDir != "" {
		if userInfos, userBodies, err := r.discoverDir(r.userDir, r.userDir, maxUserSkills); err == nil {
			for _, info := range userInfos {
				merged[info.ID] = info
				bodies[info.ID] = userBodies[info.ID]
				origins[info.ID] = "user"
			}
		}
	}
	if projInfos, projBodies, err := r.projectSkills(root); err == nil {
		for _, info := range projInfos {
			merged[info.ID] = info
			bodies[info.ID] = projBodies[info.ID]
			origins[info.ID] = "project"
		}
	}
	ids := make([]string, 0, len(merged))
	for id := range merged {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]Info, 0, len(ids))
	for _, id := range ids {
		out = append(out, merged[id])
	}
	return out, bodies, origins
}

// projectSkills discovers read-only project skills from
// <root>/.agents/skills/<id>/SKILL.md. Rejects symlinked .agents or skills
// directories, never follows symlinks, never reads sensitive paths, and never
// shadows a built-in skill.
func (r *Registry) projectSkills(root string) ([]Info, map[string]string, error) {
	if root == "" {
		return nil, map[string]string{}, nil
	}
	agentsDir := filepath.Join(root, ".agents")
	agentsInfo, err := os.Lstat(agentsDir)
	if err != nil {
		return nil, map[string]string{}, nil
	}
	if agentsInfo.Mode()&os.ModeSymlink != 0 || !agentsInfo.IsDir() {
		return nil, map[string]string{}, fmt.Errorf("project .agents path is not a real directory")
	}
	dir := filepath.Join(agentsDir, "skills")
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, map[string]string{}, nil
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, map[string]string{}, fmt.Errorf("project skills path is not a real directory")
	}
	return r.discoverDir(root, dir, maxProjectSkills)
}

func (r *Registry) discoverDir(relBase, dir string, limit int) ([]Info, map[string]string, error) {
	infos := []Info{}
	resources := map[string]string{}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return infos, resources, nil
	}
	if dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.IsDir() {
		return infos, resources, fmt.Errorf("skills path is not a real directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return infos, resources, nil
	}
	ids := []string{}
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		if _, builtin := r.resources[entry.Name()]; builtin {
			continue
		}
		ids = append(ids, entry.Name())
	}
	slices.Sort(ids)
	for _, id := range ids {
		if len(infos) >= limit {
			break
		}
		skillDir := filepath.Join(dir, id)
		if entryInfo, err := os.Lstat(skillDir); err != nil || entryInfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(skillDir, "SKILL.md")
		fileInfo, err := os.Lstat(path)
		if err != nil || fileInfo.Mode()&os.ModeSymlink != 0 || !fileInfo.Mode().IsRegular() {
			continue
		}
		if fileInfo.Size() > 128<<10 {
			continue
		}
		relative, err := filepath.Rel(relBase, path)
		if err != nil || pathscope.SensitivePath(relative) {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		parsed, err := parseProjectInfo(id, string(content))
		if err != nil {
			continue
		}
		parsed.Version = contentDigest(string(content))
		parsed.Project = true
		infos = append(infos, parsed)
		resources[id] = string(content)
	}
	return infos, resources, nil
}

func parseInfo(id, content string) (Info, error) {
	return parseInfoWithMarkers(id, content, true)
}

func parseProjectInfo(id, content string) (Info, error) {
	return parseInfoWithMarkers(id, content, false)
}

func parseInfoWithMarkers(id, content string, requireMarkers bool) (Info, error) {
	info := Info{ID: id}
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, "---\n") {
		return info, fmt.Errorf("skill %q requires frontmatter", id)
	}
	frontmatter, body, ok := strings.Cut(content[4:], "\n---\n")
	if !ok || strings.TrimSpace(body) == "" {
		return info, fmt.Errorf("skill %q requires instructions", id)
	}
	if len(body) > maxBodyBytes {
		return info, fmt.Errorf("skill %q body is %d bytes, over the %d-byte safety limit", id, len(body), maxBodyBytes)
	}
	fields := map[string]string{}
	lines := strings.Split(frontmatter, "\n")
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		if strings.TrimSpace(line) == "" {
			continue
		}
		key, value, found := strings.Cut(line, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !found || key == "" {
			return info, fmt.Errorf("skill %q has invalid frontmatter", id)
		}
		if key != "name" && key != "description" && key != "category" {
			return info, fmt.Errorf("skill %q has an unknown frontmatter field %q", id, key)
		}
		if _, exists := fields[key]; exists {
			return info, fmt.Errorf("skill %q repeats the frontmatter field %q", id, key)
		}
		switch value {
		case ">", "|", ">-", "|-":
			block := []string{}
			for index+1 < len(lines) {
				next := lines[index+1]
				if strings.HasPrefix(next, " ") || strings.HasPrefix(next, "\t") {
					index++
					block = append(block, strings.TrimSpace(next))
					continue
				}
				if strings.TrimSpace(next) == "" && index+2 < len(lines) && (strings.HasPrefix(lines[index+2], " ") || strings.HasPrefix(lines[index+2], "\t")) {
					index++
					block = append(block, "")
					continue
				}
				break
			}
			separator := " "
			if strings.HasPrefix(value, "|") {
				separator = "\n"
			}
			value = strings.TrimSpace(strings.Join(block, separator))
		default:
			if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
				value = strings.TrimSpace(value[1 : len(value)-1])
			}
		}
		fields[key] = value
	}
	if fields["name"] != id {
		return info, fmt.Errorf("skill %q must declare name: %s", id, id)
	}
	description := strings.TrimSpace(fields["description"])
	if description == "" {
		return info, fmt.Errorf("skill %q requires a description", id)
	}
	if len([]rune(description)) > maxDescription {
		return info, fmt.Errorf("skill %q description is %d characters, over the %d-character budget", id, len([]rune(description)), maxDescription)
	}
	if requireMarkers {
		for _, marker := range requiredDescriptionMarkers {
			if !strings.Contains(description, marker) {
				return info, fmt.Errorf("skill %q description must contain %q", id, marker)
			}
		}
	}
	info.Name, info.Description, info.Category = fields["name"], description, fields["category"]
	return info, nil
}

func validID(id string) bool {
	if id == "" || len(id) > 64 || id[0] == '-' || id[len(id)-1] == '-' || strings.Contains(id, "--") {
		return false
	}
	for _, c := range id {
		if c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func contentDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return fmt.Sprintf("%x", sum[:])
}
