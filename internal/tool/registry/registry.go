// Package registry defines self-contained ToolSpec entries and scoped execution
// dispatch for host tools. Every registered tool carries its own Schema,
// permission Action, ReadOnlySafe flag, Timeout and Handler so phantom schemas
// cannot drift from runtime execution.
package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
)

// DefaultTimeout is the generic read-tool execution budget when a ToolSpec
// specifies Timeout == 0 and SelfBounded == false.
const DefaultTimeout = 20 * time.Second

// Names is the default read-only vocabulary for members.
var Names = []string{"list_files", "read_file", "view_image", "search_content", "web_search", "fetch_url", "read_source", "publish_artifact", "publish_file"}

// EngineeringNames are writable/executable host tools.
var EngineeringNames = []string{"write_file", "patch_file", "run_test"}

// AllNames is the complete host tool grant vocabulary.
var AllNames = append(append(append([]string{}, Names...), EngineeringNames...), "run_command")

// WebClient supplies public web fetch and search to the host tool boundary.
type WebClient interface {
	SearchEnabled() bool
	Fetch(context.Context, string) (domconv.Source, error)
	Search(context.Context, string) ([]domconv.Source, error)
}

// Scope limits one tool call to its workspace, IO exchange area and capture callback.
type Scope struct {
	Root    string
	WorkDir string
	// ReadOnlySource is the original project directory when analysis commands
	// run in a separate, writable exchange directory.
	ReadOnlySource string
	PrivateTemp    bool // do not grant shared /tmp when it contains the original project
	ExecutionMode  string
	Web            WebClient
	Capture        func(domconv.Source) (domconv.Source, error)
	// TestBaseline supplies the host-checked base revision for a project
	// test plan. Empty or unavailable evidence cannot authorize delivery.
	TestBaseline    func(matches func(string) bool) string
	ApprovedRoots   []string
	ApprovedCommand bool
	IOInputs        string
	IOOutputs       string
	ReadOnly        bool
	AllowSensitive  bool
	// ResolveAuthorizedImage optionally resolves an image by authorized source_id
	// or inputs/ attachment path so view_image runs uniformly inside tool/fs.
	ResolveAuthorizedImage func(ctx context.Context, sourceID, inputPath string) (domconv.Source, bool, error)
}

// ToolSpec is one self-contained host tool definition and handler.
type ToolSpec struct {
	Name         string
	Description  string
	Schema       map[string]any
	Action       string
	ReadOnlySafe bool
	// SelfBounded marks tools (run_command, run_test, preview_page) that validate
	// and enforce their own bounded timeout instead of receiving DefaultTimeout.
	SelfBounded bool
	Timeout     time.Duration
	Handler     func(ctx context.Context, raw json.RawMessage, scope Scope) (string, error)
}

// EffectiveTimeout returns the registry-enforced timeout for this tool (0 for self-bounded tools).
func (s ToolSpec) EffectiveTimeout() time.Duration {
	if s.SelfBounded {
		return 0
	}
	if s.Timeout > 0 {
		return s.Timeout
	}
	return DefaultTimeout
}

// Registry holds self-contained ToolSpecs keyed by exact tool name.
type Registry struct {
	mu    sync.RWMutex
	specs map[string]ToolSpec
}

// New creates an empty tool registry.
func New() *Registry {
	return &Registry{specs: map[string]ToolSpec{}}
}

// Register adds or replaces one self-contained ToolSpec. Every spec must carry
// a non-empty Name, Schema and non-nil Handler.
func (r *Registry) Register(spec ToolSpec) {
	if spec.Name == "" || spec.Schema == nil || spec.Handler == nil {
		panic("tool registry: ToolSpec requires Name, Schema and Handler")
	}
	r.mu.Lock()
	r.specs[spec.Name] = spec
	r.mu.Unlock()
}

// Spec looks up a registered ToolSpec by name.
func (r *Registry) Spec(name string) (ToolSpec, bool) {
	r.mu.RLock()
	spec, ok := r.specs[name]
	r.mu.RUnlock()
	return spec, ok
}

// Specs returns registered ToolSpecs matching names in caller order.
func (r *Registry) Specs(names []string) []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSpec, 0, len(names))
	for _, name := range names {
		if spec, ok := r.specs[name]; ok {
			out = append(out, spec)
		}
	}
	return out
}

// AllSpecs returns every registered ToolSpec.
func (r *Registry) AllSpecs() []ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolSpec, 0, len(r.specs))
	for _, spec := range r.specs {
		out = append(out, spec)
	}
	return out
}

// Execute runs one registered tool under scope with approved-target rebinding
// and bounded timeout enforcement.
func (r *Registry) Execute(ctx context.Context, name string, raw json.RawMessage, scope Scope) (string, error) {
	spec, ok := r.Spec(name)
	if !ok {
		return "", errors.New("unknown or unsupported read-only tool")
	}
	if len(scope.ApprovedRoots) > 0 && rebindApprovedTarget(name, &raw, &scope) {
		// Scope now points at the exact approved target.
	} else if name == "read_file" || name == "list_files" || name == "search_content" {
		rebindReadableTarget(&raw, &scope)
	}
	if budget := spec.EffectiveTimeout(); budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	return spec.Handler(ctx, raw, scope)
}

// ObjectSchema builds a strict additionalProperties=false JSON Schema object.
func ObjectSchema(properties map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

// TextSchema builds a string JSON Schema property with description.
func TextSchema(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// Decode rejects unknown fields, trailing JSON and oversized tool input.
func Decode(raw json.RawMessage, out any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("tool input must be a JSON object")
	}
	if len(raw) > 65536 {
		return errors.New("tool input exceeds 64 KiB")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return errors.New("invalid tool arguments")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("tool input must contain exactly one JSON value")
	}
	return nil
}

// MarshalObservation encodes a bounded <= 64 KiB tool observation.
func MarshalObservation(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if len(encoded) > 65536 {
		return "", errors.New("tool observation exceeds 64 KiB")
	}
	return string(encoded), nil
}

// UTF8Prefix returns at most maxBytes of a valid UTF-8 prefix plus ellipsis if cut.
func UTF8Prefix(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + "…"
}

// PreviewSource builds a bounded JSON observation for one captured source.
func PreviewSource(source domconv.Source, maxBytes int) map[string]any {
	value := map[string]any{
		"id": source.ID, "workspace_id": source.WorkspaceID, "thread_id": source.ThreadID,
		"run_id": source.RunID, "kind": source.Kind, "title": source.Title,
		"url": source.URL, "path": source.Path, "start_line": source.StartLine, "end_line": source.EndLine,
		"sha256": source.SHA256, "captured_at": source.CapturedAt, "truncated": source.Truncated, "content": "",
		"source_id": source.ID, "source_truncated": source.Truncated,
	}
	page, err := domid.PageText(domid.TextRef{Kind: "source", ID: source.ID}, source.Content, "", maxBytes)
	if err != nil {
		preview := source.Content
		if len(preview) > maxBytes {
			end := maxBytes
			for end > 0 && !utf8.RuneStart(preview[end]) {
				end--
			}
			preview = preview[:end]
		}
		value["content"] = preview
		value["preview_truncated"] = len(preview) < len(source.Content)
		value["has_more"] = len(preview) < len(source.Content)
		return value
	}
	value["content"] = page.Content
	value["offset"] = page.Offset
	value["total_bytes"] = page.TotalBytes
	value["preview_truncated"] = page.HasMore
	value["has_more"] = page.HasMore
	if page.NextCursor != "" {
		value["next_cursor"] = page.NextCursor
	}
	return value
}

// SearchPreview keeps an aggregate search observation under the 60 KiB wire cap.
func SearchPreview(sources []domconv.Source) map[string]any {
	budget := domid.MaxTextPageBytes
	for {
		entries := make([]map[string]any, 0, len(sources))
		truncated := false
		for _, source := range sources {
			entry := PreviewSource(source, budget)
			if has, _ := entry["has_more"].(bool); has {
				truncated = true
			}
			entries = append(entries, entry)
		}
		result := map[string]any{"sources": entries, "truncated": truncated}
		encoded, err := json.Marshal(result)
		if err == nil && len(encoded) <= 60000 {
			return result
		}
		if budget > 1 {
			budget /= 2
			continue
		}
		for _, entry := range entries {
			entry["content"] = ""
			entry["has_more"] = true
			entry["preview_truncated"] = true
		}
		result["truncated"] = true
		result["content_omitted"] = true
		return result
	}
}

func rebindReadableTarget(raw *json.RawMessage, scope *Scope) {
	if scope.ExecutionMode == domperm.ExecutionFullAccess {
		scope.AllowSensitive = true
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(*raw, &args) != nil {
		return
	}
	var path string
	_ = json.Unmarshal(args["path"], &path)
	bound := false
	for _, root := range []string{scope.Root, scope.WorkDir} {
		if root == "" {
			continue
		}
		local := path
		if filepath.IsAbs(local) {
			local, _ = filepath.Rel(root, local)
		}
		if local == "" {
			local = "."
		}
		if !filepath.IsLocal(local) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, local)); err != nil {
			continue
		}
		scope.Root = root
		args["path"], _ = json.Marshal(local)
		*raw, _ = json.Marshal(args)
		bound = true
		break
	}
	if !bound && scope.ExecutionMode == domperm.ExecutionFullAccess && path != "" {
		candidate := path
		if !filepath.IsAbs(candidate) {
			base := scope.Root
			if base == "" {
				base = scope.WorkDir
			}
			if base != "" {
				candidate = filepath.Join(base, candidate)
			}
		}
		if resolved, err := pathscope.ResolvePhysicalStrict(candidate); err == nil {
			if info, statErr := os.Lstat(resolved); statErr == nil {
				if info.IsDir() {
					scope.Root = resolved
					args["path"], _ = json.Marshal(".")
				} else {
					scope.Root = filepath.Dir(resolved)
					args["path"], _ = json.Marshal(filepath.Base(resolved))
				}
				*raw, _ = json.Marshal(args)
			}
		}
	}
}

func rebindApprovedTarget(name string, raw *json.RawMessage, scope *Scope) bool {
	switch name {
	case "read_file", "list_files", "search_content", "write_file", "patch_file", "view_image":
	default:
		return false
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(*raw, &args) != nil {
		return false
	}
	var path string
	if err := json.Unmarshal(args["path"], &path); err != nil || path == "" {
		return false
	}
	if !filepath.IsAbs(path) {
		base := scope.Root
		if base == "" {
			base = scope.WorkDir
		}
		if base == "" {
			return false
		}
		path = filepath.Join(base, path)
	}
	resolved, err := pathscope.ResolvePhysicalStrict(path)
	if err != nil {
		return false
	}
	for _, approved := range scope.ApprovedRoots {
		root := approved
		local := ""
		exactApproved := false
		if resolved == root {
			if info, err := os.Lstat(resolved); err == nil && info.IsDir() {
				local = "."
			} else {
				root, local = filepath.Dir(resolved), filepath.Base(resolved)
				exactApproved = true
			}
		} else if rel, err := filepath.Rel(root, resolved); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			local = rel
		} else {
			continue
		}
		if pathscope.DeniedPath(local) {
			if !exactApproved {
				return false
			}
			scope.AllowSensitive = true
		}
		scope.Root, scope.WorkDir = root, ""
		args["path"], _ = json.Marshal(local)
		encoded, err := json.Marshal(args)
		if err != nil {
			return false
		}
		*raw = encoded
		return true
	}
	return false
}
