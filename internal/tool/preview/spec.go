package preview

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

// Register registers the self-contained preview_page ToolSpec on reg.
func Register(reg *registry.Registry) {
	reg.Register(registry.ToolSpec{
		Name:         "preview_page",
		Description:  "Render one page from the bound project in a private headless browser. It accepts no URL and no port: mode=static serves the project-relative entry read-only on a host-chosen loopback origin, and mode=command runs the exact preview argv on a host-assigned random port in its own process group. A CDP interceptor aborts every request outside that single origin (other local ports and the public internet included), so an SSRF attempt cannot reach the network. Returns a screenshot as an image source, console errors and an AX-tree summary. No file is written into the project or candidate worktree; if no browser engine exists this reports browser_engine_unavailable instead of claiming a rendered page.",
		Schema:       registry.ObjectSchema(map[string]any{"mode": map[string]any{"type": "string", "enum": []string{"static", "command"}}, "entry": registry.TextSchema("Project-relative HTML entry for mode=static; defaults to index.html"), "argv": map[string]any{"type": "array", "maxItems": 16, "items": registry.TextSchema("Exact preview command argument")}, "width": map[string]any{"type": "integer", "minimum": 200, "maximum": 2560}, "height": map[string]any{"type": "integer", "minimum": 200, "maximum": 2560}, "timeout_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 120}}, "mode"),
		Action:       "read",
		ReadOnlySafe: true,
		SelfBounded:  true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in PreviewInput
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			if scope.ReadOnly && strings.EqualFold(strings.TrimSpace(in.Mode), "command") {
				return "", errors.New("read_only_step: a command-mode preview starts project code; use mode=static in a read-only turn")
			}
			in.TrustedCommand = scope.ExecutionMode == domperm.ExecutionFullAccess
			in.privateTemp = scope.PrivateTemp
			preview, err := RunPreview(ctx, scope.Root, in)
			if err != nil {
				return "", err
			}
			if preview.EngineUnavailable != "" {
				encoded, encodeErr := json.Marshal(map[string]any{"rendered": false, "reason": preview.EngineUnavailable, "origin": preview.Origin})
				if encodeErr != nil {
					return "", encodeErr
				}
				return string(encoded), nil
			}
			if len(preview.ScreenshotPNG) == 0 {
				return registry.MarshalObservation(map[string]any{
					"rendered": false, "origin": preview.Origin, "title": preview.Title,
					"console_errors": preview.ConsoleErrors, "page_errors": preview.PageErrors,
					"ax_tree_summary": preview.AXTree, "duration_ms": preview.DurationMS,
					"worktree_changed": false,
				})
			}
			var sourceID string
			if scope.Capture != nil {
				image, captureErr := scope.Capture(domconv.Source{
					Kind: "image", Title: "页面预览 " + preview.Title, URL: preview.Origin,
					Content:         base64.StdEncoding.EncodeToString(preview.ScreenshotPNG),
					OriginalContent: base64.StdEncoding.EncodeToString(preview.ScreenshotPNG),
					MediaType:       "image/png", FileSize: len(preview.ScreenshotPNG),
					SHA256: domid.ContentDigest(preview.ScreenshotPNG), CapturedAt: domid.Now(),
					ParseStatus: "parsed", ParseQuality: "browser_render",
				})
				if captureErr != nil {
					return "", captureErr
				}
				sourceID = image.ID
			}
			return registry.MarshalObservation(map[string]any{
				"rendered": true, "origin": preview.Origin, "title": preview.Title,
				"console_errors": preview.ConsoleErrors, "page_errors": preview.PageErrors,
				"ax_tree_summary": preview.AXTree, "duration_ms": preview.DurationMS,
				"source_id": sourceID, "worktree_changed": false,
			})
		},
	})
}
