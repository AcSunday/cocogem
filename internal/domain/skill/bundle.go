// Package skill defines immutable skill blobs, versions, bundles, and run-chain bindings.
package skill

// Blob is one deduplicated UTF-8 skill resource addressed by its SHA-256 hex digest.
type Blob struct {
	Digest    string `json:"digest"`
	Content   string `json:"content"`
	Bytes     int    `json:"bytes"`
	CreatedAt string `json:"created_at,omitempty"`
}

// SkillVersion records one immutable version of a built-in, user, or project skill.
type SkillVersion struct {
	SkillID        string            `json:"skill_id"`
	Version        string            `json:"version"`
	Source         string            `json:"source"` // "builtin", "user", or "project"
	Name           string            `json:"name"`
	Description    string            `json:"description"`
	Category       string            `json:"category,omitempty"`
	OfficialDigest string            `json:"official_digest,omitempty"`
	Resources      map[string]string `json:"resources"` // resource path -> blob digest
	CreatedAt      string            `json:"created_at,omitempty"`
}

// BundleSkill is one skill entry pinned inside an immutable Bundle.
type BundleSkill struct {
	SkillID        string `json:"skill_id"`
	Version        string `json:"version"`
	Source         string `json:"source"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Category       string `json:"category,omitempty"`
	OfficialDigest string `json:"official_digest,omitempty"`
}

// Bundle is the canonical content-addressed snapshot of all skills admitted for a Run chain.
type Bundle struct {
	BundleDigest    string            `json:"bundle_digest"`
	SnapshotHash    string            `json:"snapshot_hash"`
	BootstrapDigest string            `json:"bootstrap_digest,omitempty"`
	SharedDigest    string            `json:"shared_digest,omitempty"`
	SharedRefs      map[string]string `json:"shared_refs,omitempty"` // resource path -> blob digest
	Skills          []BundleSkill     `json:"skills"`
	CreatedAt       string            `json:"created_at,omitempty"`
}

// RunBinding pins a single Run to its immutable Bundle and root run chain.
type RunBinding struct {
	RunID          string `json:"run_id"`
	ChainRootRunID string `json:"chain_root_run_id"`
	ParentRunID    string `json:"parent_run_id,omitempty"`
	BundleDigest   string `json:"bundle_digest"`
	CreatedAt      string `json:"created_at,omitempty"`
}

// ResolvedBundle contains a Bundle plus all SkillVersions and Blobs needed to
// verify and serve skill bytes without touching disk or a live Registry.
type ResolvedBundle struct {
	Bundle   Bundle                    `json:"bundle"`
	Versions map[string]SkillVersion   `json:"versions"` // skill_id -> version record
	Blobs    map[string]string         `json:"blobs"`    // blob digest -> UTF-8 content
}
