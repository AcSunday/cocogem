package tool

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/tool/registry"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestStrictToolInputAndRegistrySpecs(t *testing.T) {
	var input struct {
		Path string `json:"path"`
	}
	for _, tc := range []struct {
		name, raw string
		bad       bool
	}{
		{"valid", `{"path":"a"}`, false},
		{"unknown field", `{"path":"a","shell":"rm"}`, true},
		{"trailing", `{} {}`, true},
		{"null", `null`, true},
		{"wrong type", `{"path":42}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := registry.Decode(json.RawMessage(tc.raw), &input)
			if (err != nil) != tc.bad {
				t.Fatal(err)
			}
		})
	}
	defs := Default().Specs([]string{"read_file", "shell"})
	if len(defs) != 1 || defs[0].Name != "read_file" {
		t.Fatal("unregistered capability exposed", defs)
	}
	// Host-handled tools (read_source, publish_artifact, publish_file) live on
	// the host engine side rather than registering phantom handlerless schemas here.
	for _, hostOnly := range []string{"read_source", "publish_artifact", "publish_file"} {
		if _, ok := Default().Spec(hostOnly); ok {
			t.Fatalf("host-only tool %s should not be registered in tool registry", hostOnly)
		}
	}
}

func TestEveryRegisteredToolSpecHasValidJSONSchemaAndHandler(t *testing.T) {
	specs := Default().AllSpecs()
	if len(specs) == 0 {
		t.Fatal("default tool registry is empty")
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			if spec.Handler == nil {
				t.Fatalf("%s has nil Handler", spec.Name)
			}
			compiler := jsonschema.NewCompiler()
			resource := "https://cocogem.test/" + spec.Name + ".json"
			raw, _ := json.Marshal(spec.Schema)
			var value any
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatal(err)
			}
			if err := compiler.AddResource(resource, value); err != nil {
				t.Fatal(err)
			}
			if _, err := compiler.Compile(resource); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEngineeringToolsAreOptInOnly(t *testing.T) {
	for _, name := range registry.EngineeringNames {
		if slices.Contains(registry.Names, name) {
			t.Fatalf("%s became a default grant", name)
		}
	}
	for _, name := range registry.AllNames {
		if !slices.Contains(registry.Names, name) && !slices.Contains(registry.EngineeringNames, name) && name != "run_command" {
			t.Fatalf("%s is outside the complete vocabulary", name)
		}
	}
}

// TestToolBudgetLeavesSelfBoundedToolsAlone is the CI regression: preview_page
// declares and validates its own 1-120 second timeout, so a generic 20 second
// registry budget truncated a healthy browser probe with a CDP deadline error.
func TestToolBudgetLeavesSelfBoundedToolsAlone(t *testing.T) {
	for _, name := range []string{"run_test", "run_command", "preview_page"} {
		spec, ok := Default().Spec(name)
		if !ok {
			t.Fatalf("missing spec %s", name)
		}
		if budget := spec.EffectiveTimeout(); budget != 0 {
			t.Fatalf("%s received a generic %s budget", name, budget)
		}
	}
	for _, name := range []string{"read_file", "list_files", "search_content", "view_image"} {
		spec, ok := Default().Spec(name)
		if !ok {
			t.Fatalf("missing spec %s", name)
		}
		if budget := spec.EffectiveTimeout(); budget != 20*time.Second {
			t.Fatalf("%s generic budget = %s", name, budget)
		}
	}
}

// TestChromedpIsolatedToPreviewSubpackage enforces that headless-browser
// dependencies never leak outside internal/tool/preview.
func TestChromedpIsolatedToPreviewSubpackage(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		clean := filepath.ToSlash(path)
		if strings.HasPrefix(clean, "preview/") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if strings.Contains(imp.Path.Value, "chromedp") {
				t.Errorf("%s imports chromedp outside internal/tool/preview: %s", clean, imp.Path.Value)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
