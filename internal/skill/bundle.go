package skill

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
)

// ErrBundleCorrupted indicates a bound skill bundle or one of its blobs failed
// canonical digest verification.
var ErrBundleCorrupted = errors.New("skill bundle integrity check failed")

// ValidateSkillBody checks a candidate skill Markdown document against the
// active registry frontmatter and 64 KiB body safety limits.
func ValidateSkillBody(id, content string, requireMarkers bool) error {
	if !validID(id) {
		return fmt.Errorf("invalid skill ID %q", id)
	}
	_, err := parseInfoWithMarkers(id, content, requireMarkers)
	return err
}

// OfficialDigest returns the canonical SHA-256 hex digest covering BOOTSTRAP.md,
// sorted _shared references, and all sorted resources of built-in skill id.
// Returns "" for unknown/non-built-in IDs.
func (r *Registry) OfficialDigest(id string) string {
	resources, ok := r.resources[id]
	if !ok {
		return ""
	}
	return computeOfficialDigest(r.bootstrap, r.sharedResources, resources)
}

func computeOfficialDigest(bootstrap string, shared, resources map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "bootstrap\x00%s\x00", bootstrap)
	sharedKeys := sortedKeys(shared)
	for _, k := range sharedKeys {
		fmt.Fprintf(h, "shared\x00%s\x00%s\x00", k, shared[k])
	}
	resKeys := sortedKeys(resources)
	for _, k := range resKeys {
		fmt.Fprintf(h, "res\x00%s\x00%s\x00", k, resources[k])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func computeSharedDigest(shared map[string]string) string {
	if len(shared) == 0 {
		return ""
	}
	h := sha256.New()
	for _, k := range sortedKeys(shared) {
		fmt.Fprintf(h, "%s\x00%s\x00", k, shared[k])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// ComputeBundleDigest computes the canonical SHA-256 hex digest identifying a
// Bundle's bootstrap, shared references, and pinned skill versions.
func ComputeBundleDigest(b domskill.Bundle) string {
	type canonical struct {
		BootstrapDigest string                 `json:"bootstrap_digest,omitempty"`
		SharedDigest    string                 `json:"shared_digest,omitempty"`
		SharedRefs      []string               `json:"shared_refs,omitempty"`
		Skills          []domskill.BundleSkill `json:"skills"`
	}
	skills := slices.Clone(b.Skills)
	slices.SortFunc(skills, func(a, c domskill.BundleSkill) int {
		return strings.Compare(a.SkillID, c.SkillID)
	})
	var refs []string
	if len(b.SharedRefs) > 0 {
		refs = make([]string, 0, len(b.SharedRefs))
		for _, k := range sortedKeys(b.SharedRefs) {
			refs = append(refs, k+"="+b.SharedRefs[k])
		}
	}
	raw, _ := json.Marshal(canonical{
		BootstrapDigest: b.BootstrapDigest,
		SharedDigest:    b.SharedDigest,
		SharedRefs:      refs,
		Skills:          skills,
	})
	return domid.ContentDigest(raw)
}

// BuildBundle constructs an immutable, content-addressed ResolvedBundle from
// this frozen Snapshot for the given built-in selection.
func (s *Snapshot) BuildBundle(selection []string) (domskill.ResolvedBundle, error) {
	builtin, extra := s.partition(selection)
	out := domskill.ResolvedBundle{
		Bundle: domskill.Bundle{
			SnapshotHash: s.reg.snapshotHashInfos(builtin, extra, true),
			Skills:       make([]domskill.BundleSkill, 0, len(builtin)+len(extra)),
		},
		Versions: make(map[string]domskill.SkillVersion, len(builtin)+len(extra)),
		Blobs:    map[string]string{},
	}
	addBlob := func(content string) string {
		d := domid.ContentDigestString(content)
		out.Blobs[d] = content
		return d
	}

	if len(builtin) > 0 || len(extra) > 0 {
		out.Bundle.BootstrapDigest = addBlob(s.reg.bootstrap)
		if len(s.reg.sharedResources) > 0 {
			out.Bundle.SharedDigest = s.reg.sharedDigest
			out.Bundle.SharedRefs = make(map[string]string, len(s.reg.sharedResources))
			for _, k := range sortedKeys(s.reg.sharedResources) {
				out.Bundle.SharedRefs[k] = addBlob(s.reg.sharedResources[k])
			}
		}
	}

	for _, info := range builtin {
		resMap := s.reg.resources[info.ID]
		resDigests := make(map[string]string, len(resMap))
		for _, k := range sortedKeys(resMap) {
			resDigests[k] = addBlob(resMap[k])
		}
		official := computeOfficialDigest(s.reg.bootstrap, s.reg.sharedResources, resMap)
		out.Versions[info.ID] = domskill.SkillVersion{
			SkillID:        info.ID,
			Version:        info.Version,
			Source:         "builtin",
			Name:           info.Name,
			Description:    info.Description,
			Category:       info.Category,
			OfficialDigest: official,
			Resources:      resDigests,
		}
		out.Bundle.Skills = append(out.Bundle.Skills, domskill.BundleSkill{
			SkillID:        info.ID,
			Version:        info.Version,
			Source:         "builtin",
			Name:           info.Name,
			Description:    info.Description,
			Category:       info.Category,
			OfficialDigest: official,
		})
	}

	for _, info := range extra {
		body := s.extraBody[info.ID]
		origin := s.extraOrigin[info.ID]
		if origin == "" {
			origin = "project"
		}
		resDigests := map[string]string{"SKILL.md": addBlob(body)}
		out.Versions[info.ID] = domskill.SkillVersion{
			SkillID:     info.ID,
			Version:     info.Version,
			Source:      origin,
			Name:        info.Name,
			Description: info.Description,
			Category:    info.Category,
			Resources:   resDigests,
		}
		out.Bundle.Skills = append(out.Bundle.Skills, domskill.BundleSkill{
			SkillID:     info.ID,
			Version:     info.Version,
			Source:      origin,
			Name:        info.Name,
			Description: info.Description,
			Category:    info.Category,
		})
	}

	slices.SortFunc(out.Bundle.Skills, func(a, c domskill.BundleSkill) int {
		return strings.Compare(a.SkillID, c.SkillID)
	})
	out.Bundle.BundleDigest = ComputeBundleDigest(out.Bundle)
	return out, nil
}

// BoundView serves verified skill metadata, catalogue prompt, and resources
// solely from an immutable ResolvedBundle with zero disk or live-registry reads.
type BoundView struct {
	bundle    domskill.Bundle
	bootstrap string
	shared    map[string]string
	skills    []Info
	versions  map[string]string
	resources map[string]map[string]string
}

// NewBoundView verifies every bundle digest, version binding, and blob content
// hash fail-closed and constructs a read-only BoundView.
func NewBoundView(resolved domskill.ResolvedBundle) (*BoundView, error) {
	b := resolved.Bundle
	if b.BundleDigest == "" {
		return nil, fmt.Errorf("%w: empty bundle digest", ErrBundleCorrupted)
	}
	if ComputeBundleDigest(b) != b.BundleDigest {
		return nil, fmt.Errorf("%w: bundle digest mismatch", ErrBundleCorrupted)
	}
	fetchBlob := func(digest string) (string, error) {
		content, ok := resolved.Blobs[digest]
		if !ok {
			return "", fmt.Errorf("%w: missing blob %s", ErrBundleCorrupted, digest)
		}
		if domid.ContentDigestString(content) != digest {
			return "", fmt.Errorf("%w: corrupted blob %s", ErrBundleCorrupted, digest)
		}
		return content, nil
	}

	view := &BoundView{
		bundle:    b,
		shared:    map[string]string{},
		skills:    make([]Info, 0, len(b.Skills)),
		versions:  make(map[string]string, len(b.Skills)),
		resources: make(map[string]map[string]string, len(b.Skills)),
	}
	if b.BootstrapDigest != "" {
		boot, err := fetchBlob(b.BootstrapDigest)
		if err != nil {
			return nil, err
		}
		view.bootstrap = boot
	}
	if len(b.SharedRefs) > 0 {
		if b.SharedDigest == "" {
			return nil, fmt.Errorf("%w: shared references missing shared_digest", ErrBundleCorrupted)
		}
		for _, k := range sortedKeys(b.SharedRefs) {
			content, err := fetchBlob(b.SharedRefs[k])
			if err != nil {
				return nil, err
			}
			view.shared[k] = content
		}
		if got := computeSharedDigest(view.shared); got != b.SharedDigest {
			return nil, fmt.Errorf("%w: shared reference digest mismatch", ErrBundleCorrupted)
		}
	} else if b.SharedDigest != "" {
		return nil, fmt.Errorf("%w: shared digest set with no references", ErrBundleCorrupted)
	}

	seen := make(map[string]bool, len(b.Skills))
	var builtinInfos, extraInfos []Info
	for _, s := range b.Skills {
		if seen[s.SkillID] {
			return nil, fmt.Errorf("%w: duplicate skill %q", ErrBundleCorrupted, s.SkillID)
		}
		seen[s.SkillID] = true
		ver, ok := resolved.Versions[s.SkillID]
		if !ok || ver.SkillID != s.SkillID || ver.Version != s.Version || ver.Source != s.Source ||
			ver.Name != s.Name || ver.Description != s.Description || ver.Category != s.Category ||
			ver.OfficialDigest != s.OfficialDigest {
			return nil, fmt.Errorf("%w: missing or mismatched version for %q", ErrBundleCorrupted, s.SkillID)
		}
		if s.Source != "builtin" {
			if len(ver.Resources) != 1 || ver.Resources["SKILL.md"] != s.Version {
				return nil, fmt.Errorf("%w: unexpected resource binding for %q", ErrBundleCorrupted, s.SkillID)
			}
		} else if s.OfficialDigest == "" {
			return nil, fmt.Errorf("%w: builtin skill %q missing official_digest", ErrBundleCorrupted, s.SkillID)
		}
		resMap := make(map[string]string, len(ver.Resources))
		for _, k := range sortedKeys(ver.Resources) {
			content, err := fetchBlob(ver.Resources[k])
			if err != nil {
				return nil, err
			}
			resMap[k] = content
		}
		if s.Source == "builtin" {
			if got := computeOfficialDigest(view.bootstrap, view.shared, resMap); got != s.OfficialDigest {
				return nil, fmt.Errorf("%w: official digest mismatch for %q", ErrBundleCorrupted, s.SkillID)
			}
		}
		info := Info{
			ID:          s.SkillID,
			Name:        s.Name,
			Description: s.Description,
			Category:    s.Category,
			Version:     s.Version,
			Project:     s.Source != "builtin",
		}
		if info.Project {
			extraInfos = append(extraInfos, info)
		} else {
			builtinInfos = append(builtinInfos, info)
		}
		view.versions[s.SkillID] = s.Version
		view.resources[s.SkillID] = resMap
	}
	view.skills = append(builtinInfos, extraInfos...)
	return view, nil
}

// BundleDigest returns the verified immutable bundle digest.
func (v *BoundView) BundleDigest() string {
	if v == nil {
		return ""
	}
	return v.bundle.BundleDigest
}

// EnabledInfos returns a copy of the verified skill infos pinned in this bundle.
func (v *BoundView) EnabledInfos() []Info {
	if v == nil {
		return nil
	}
	return slices.Clone(v.skills)
}

// EnabledIDs returns the verified skill IDs pinned in this bundle.
func (v *BoundView) EnabledIDs() []string {
	if v == nil {
		return nil
	}
	ids := make([]string, 0, len(v.skills))
	for _, info := range v.skills {
		ids = append(ids, info.ID)
	}
	return ids
}

// CataloguePrompt renders the bootstrap and pinned skill catalogue strictly from
// the verified bundle contents.
func (v *BoundView) CataloguePrompt() string {
	if v == nil || len(v.skills) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(v.bootstrap)
	out.WriteString("\n## 本轮启用的技能\n\n")
	for _, info := range v.skills {
		if info.Project {
			fmt.Fprintf(&out, "- `%s` — %s（项目技能，版本 `%s`）\n", info.ID, info.Description, info.Version)
		} else {
			fmt.Fprintf(&out, "- `%s` — %s（版本 `%s`）\n", info.ID, info.Description, info.Version)
		}
	}
	if len(v.shared) > 0 {
		out.WriteString("\n## 共享参考\n\n")
		out.WriteString("跨技能方法通过 `read_skill` 读取 `skill_id=\"" + SharedSkillID + "\"`，例如 `references/claim-grounding.md`。\n")
	}
	return out.String() + "\n"
}

// Read returns the exact frozen Markdown bytes, version, and SHA-256 content
// digest for skillID/resource without touching disk or a live Registry.
func (v *BoundView) Read(skillID, resource string) (content, version, contentDigest string, err error) {
	if v == nil {
		return "", "", "", ErrNotFound
	}
	if resource == "" {
		resource = "SKILL.md"
	}
	if !fs.ValidPath(resource) || strings.Contains(resource, "\\") {
		return "", "", "", ErrNotFound
	}
	if skillID == SharedSkillID {
		if len(v.skills) == 0 {
			return "", "", "", ErrNotFound
		}
		body, ok := v.shared[resource]
		if !ok {
			return "", "", "", ErrNotFound
		}
		return body, v.bundle.SharedDigest, domid.ContentDigestString(body), nil
	}
	resMap, ok := v.resources[skillID]
	if !ok {
		return "", "", "", ErrNotFound
	}
	body, ok := resMap[resource]
	if !ok {
		return "", "", "", ErrNotFound
	}
	return body, v.versions[skillID], domid.ContentDigestString(body), nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
