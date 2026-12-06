package web

import (
	"context"
	"encoding/json"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

// Register registers web_search and fetch_url ToolSpecs on reg.
func Register(reg *registry.Registry) {
	reg.Register(registry.ToolSpec{
		Name:         "web_search",
		Description:  "Search public web sources. Results are snippets; fetch original pages to verify claims.",
		Schema:       registry.ObjectSchema(map[string]any{"query": registry.TextSchema("Search query")}, "query"),
		Action:       "web",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in struct {
				Query string `json:"query"`
			}
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			sources, err := scope.Web.Search(ctx, in.Query)
			if err != nil {
				return "", err
			}
			for i, s := range sources {
				sources[i], err = scope.Capture(s)
				if err != nil {
					return "", err
				}
			}
			b, err := json.Marshal(registry.SearchPreview(sources))
			return string(b), err
		},
	})

	reg.Register(registry.ToolSpec{
		Name:         "fetch_url",
		Description:  "Read a public original text page and capture its exact source. Search-engine result pages are captured as leads, not originals.",
		Schema:       registry.ObjectSchema(map[string]any{"url": registry.TextSchema("Public HTTP(S) URL")}, "url"),
		Action:       "web",
		ReadOnlySafe: true,
		Handler: func(ctx context.Context, raw json.RawMessage, scope registry.Scope) (string, error) {
			var in struct {
				URL string `json:"url"`
			}
			if err := registry.Decode(raw, &in); err != nil {
				return "", err
			}
			source, err := scope.Web.Fetch(ctx, in.URL)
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
}
