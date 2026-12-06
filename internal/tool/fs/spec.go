package fs

import (
	"context"
	"encoding/json"
	"errors"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

// Register registers all self-contained filesystem ToolSpecs on reg.
func Register(reg *registry.Registry) {
	reg.Register(registry.ToolSpec{
		Name:         "list_files",
		Description:  "List files in the bound source directory; symbolic links and secrets are excluded.",
		Schema:       registry.ObjectSchema(map[string]any{"path": registry.TextSchema("Relative directory; defaults to .")}),
		Action:       "read",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in struct {
				Path string `json:"path"`
			}
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			var entries []map[string]string
			var truncated bool
			var err error
			if scope.AllowSensitive {
				entries, truncated, err = ListFilesApproved(ctx, scope.Root, in.Path)
			} else {
				entries, truncated, err = ListFiles(ctx, scope.Root, in.Path)
			}
			if err != nil {
				return "", err
			}
			b, err := json.Marshal(map[string]any{"entries": entries, "truncated": truncated})
			return string(b), err
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "read_file",
		Description:  "Read a bounded, line-numbered text excerpt and obtain a captured source ID. Text files, CSV/TSV, HTML, text PDF, and DOCX/XLSX/PPTX are extracted on the host; legacy .doc, RTF and ODT use an installed host converter. Images, OCR, encrypted files and unsupported formats return a specific error. The returned sha256 is the SHA-256 of the complete file, not just the excerpt, so it can be passed as expected_sha256 to patch_file or write_file.",
		Schema:       registry.ObjectSchema(map[string]any{"path": registry.TextSchema("Relative file path"), "start_line": map[string]any{"type": "integer", "minimum": 1}, "end_line": map[string]any{"type": "integer", "minimum": 1}}, "path"),
		Action:       "read",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in struct {
				Path  string `json:"path"`
				Start int    `json:"start_line"`
				End   int    `json:"end_line"`
			}
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			if in.Path == "" {
				return "", errors.New("path is required")
			}
			var source domconv.Source
			var err error
			if scope.AllowSensitive {
				source, err = ReadFileApproved(ctx, scope.Root, in.Path, in.Start, in.End)
			} else {
				source, err = ReadFile(ctx, scope.Root, in.Path, in.Start, in.End)
			}
			if err != nil {
				return "", err
			}
			source, err = scope.Capture(source)
			if err != nil {
				return "", err
			}
			b, err := json.Marshal(registry.PreviewSource(source, domid.MaxTextPageBytes))
			return string(b), err
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "search_content",
		Description:  "Search literal text in allowed source files; results are navigation hints, not read-file evidence.",
		Schema:       registry.ObjectSchema(map[string]any{"path": registry.TextSchema("Relative directory"), "query": registry.TextSchema("Literal search text")}, "query"),
		Action:       "read",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in struct {
				Path  string `json:"path"`
				Query string `json:"query"`
			}
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			var hits []map[string]any
			var truncated bool
			var err error
			if scope.AllowSensitive {
				hits, truncated, err = SearchContentApproved(ctx, scope.Root, in.Path, in.Query)
			} else {
				hits, truncated, err = SearchContent(ctx, scope.Root, in.Path, in.Query)
			}
			if err != nil {
				return "", err
			}
			b, err := json.Marshal(map[string]any{"hits": hits, "truncated": truncated})
			return string(b), err
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "view_image",
		Description:  "Return actual image pixels to the model, with a captured source ID. Supply either a path in the bound project/task directory or an authorized image source_id. Do not infer image contents from filenames. PNG, JPEG and GIF are decoded; use available conversion tools for other image formats.",
		Schema:       registry.ObjectSchema(map[string]any{"path": registry.TextSchema("Relative image path, or an absolute path inside this task/project"), "source_id": registry.TextSchema("Authorized image source ID")}),
		Action:       "read",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in struct {
				Path     string `json:"path"`
				SourceID string `json:"source_id"`
			}
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			return ViewImage(ctx, scope, in.Path, in.SourceID)
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "write_file",
		Description:  "Create or replace one UTF-8 text file inside the bound project (at most 32 KiB). Replacing an existing file requires its current expected_sha256; creating a new path requires that path to be absent. Symlinks, hard links, sensitive paths, non-regular files, oversized content and stale hashes are rejected. Returns the new SHA-256 and a captured diff source ID. Retrying the exact same content is idempotent. Use patch_file, when granted, for a targeted edit of a larger existing file. This tool is only available to the developer role in an authorized develop action.",
		Schema:       registry.ObjectSchema(map[string]any{"path": registry.TextSchema("Relative file path inside the bound project"), "content": registry.TextSchema("Complete UTF-8 file content"), "expected_sha256": registry.TextSchema("Current complete-file SHA-256 from read_file; required when the file already exists, empty for a new path")}, "path", "content"),
		Action:       "write",
		ReadOnlySafe: false,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in WriteFileInput
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			write, err := WriteFile(ctx, scope.Root, in)
			if err != nil {
				return "", err
			}
			return observeWrite(scope, write)
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "patch_file",
		Description:  "Replace one exact occurrence of old_text with new_text in an existing UTF-8 file. old_text must occur exactly once and the file must match expected_sha256, the complete-file SHA-256 from read_file. Full files may be up to 1 MiB; old_text and new_text together may be at most 32 KiB. Symlinks, hard links, sensitive paths, non-regular files, ambiguous or missing matches and stale hashes are rejected. Returns the new SHA-256 and a captured diff source ID. An identical retry that provably was already applied returns changed=false and is not applied again. This tool is only available to the developer role in an authorized develop action.",
		Schema:       registry.ObjectSchema(map[string]any{"path": registry.TextSchema("Relative file path inside the bound project"), "expected_sha256": registry.TextSchema("Current complete-file SHA-256 from read_file"), "old_text": registry.TextSchema("Exact fragment to replace; must occur exactly once"), "new_text": registry.TextSchema("Replacement fragment")}, "path", "expected_sha256", "old_text", "new_text"),
		Action:       "write",
		ReadOnlySafe: false,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in PatchFileInput
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			write, err := PatchFile(ctx, scope.Root, in)
			if err != nil {
				return "", err
			}
			return observeWrite(scope, write)
		},
	})
}

func observeWrite(scope registry.Scope, write WriteResult) (string, error) {
	observation := map[string]any{"path": write.Path, "changed": write.Changed, "sha256": write.SHA256, "previous_sha256": write.PreviousSHA256, "bytes": write.Bytes, "source_id": "", "diff_truncated": write.DiffTruncated}
	if !write.Changed {
		reason := write.Reason
		if reason == "" {
			reason = "content already matches; nothing was overwritten"
		}
		observation["reason"] = reason
		return registry.MarshalObservation(observation)
	}
	source, err := scope.Capture(domconv.Source{Kind: "diff", Title: write.Path, Path: write.Path, SHA256: write.SHA256, Content: write.Diff, CapturedAt: domid.Now(), Truncated: write.DiffTruncated})
	if err != nil {
		return "", err
	}
	observation["source_id"] = source.ID
	observation["diff_preview"] = registry.UTF8Prefix(write.Diff, 4096)
	if hints := AnalyzeDiffHygiene(write.Diff); len(hints) > 0 {
		observation["hygiene_hint"] = DiffHygieneSummary(hints)
	}
	return registry.MarshalObservation(observation)
}
