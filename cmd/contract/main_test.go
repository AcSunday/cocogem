package main

import (
	"encoding/json"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/httpapi"

	"os"
	"reflect"
	"testing"
)

func TestWireSchemaMatchesRunFields(t *testing.T) {
	s := schema(reflect.TypeFor[domexec.Run]())
	props := s["properties"].(map[string]any)
	for _, name := range []string{"id", "workspace_id", "thread_id", "input", "status"} {
		if _, ok := props[name]; !ok {
			t.Fatal("missing field", name)
		}
	}
	b, err := json.Marshal(s)
	if err != nil || !json.Valid(b) {
		t.Fatal("invalid schema", err)
	}
	if s["additionalProperties"] != false {
		t.Fatal("wire schema permits unknown fields")
	}
}

func TestSchemasExcludeRemovedMode(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[domexec.Run](), reflect.TypeFor[domconv.Artifact](), reflect.TypeFor[httpapi.SystemInfo]()} {
		if _, exists := schema(typ)["properties"].(map[string]any)["demo"]; exists {
			t.Fatalf("%s still exposes the removed mode", typ.Name())
		}
	}
}

func TestWorkspaceContractExcludesConfirmation(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[domws.Workspace](), reflect.TypeFor[httpapi.WorkspaceInput]()} {
		if _, exists := schema(typ)["properties"].(map[string]any)["consent_version"]; exists {
			t.Fatalf("%s still requires retired confirmation", typ.Name())
		}
	}
}

func readContract(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestMemoryDecisionContract(t *testing.T) {
	doc := readContract(t)
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	decision := schemas["MemoryDecision"].(map[string]any)
	fields := decision["properties"].(map[string]any)
	actions := fields["action"].(map[string]any)["enum"]
	if !reflect.DeepEqual(actions, []any{"approve", "defer", "reject", "revoke", "suspend", "resume", "correct", "forget"}) {
		t.Fatalf("decision actions = %v", actions)
	}
	if fields["confirm_forget"] == nil || fields["correction"] == nil || schemas["MemoryLearningSettings"] == nil {
		t.Fatal("missing memory governance or learning settings schema")
	}
	if schemas["MemoryProtection"] != nil {
		t.Fatal("removed MemoryProtection schema should not exist")
	}
	paths := doc["paths"].(map[string]any)
	if paths["/api/v1/memories/protection"] != nil {
		t.Fatal("removed /api/v1/memories/protection route should not exist")
	}
	settingsPath, ok := paths["/api/v1/workspaces/{id}/learning-settings"].(map[string]any)
	if !ok || settingsPath["get"] == nil || settingsPath["patch"] == nil {
		t.Fatalf("missing GET/PATCH /api/v1/workspaces/{id}/learning-settings: %v", settingsPath)
	}
	post := paths["/api/v1/memories/{id}/decisions"].(map[string]any)["post"].(map[string]any)
	headers := map[string]bool{}
	for _, raw := range post["parameters"].([]any) {
		param := raw.(map[string]any)
		if param["in"] == "header" && param["required"] == true {
			headers[param["name"].(string)] = true
		}
	}
	if !headers["If-Match"] || !headers["X-CSRF-Token"] {
		t.Fatalf("missing required memory decision header: %v", headers)
	}
}

func TestOpenAPIDeclaresBoundedHistoryReads(t *testing.T) {
	doc := readContract(t)
	paths := doc["paths"].(map[string]any)
	operation := func(path string) map[string]any {
		t.Helper()
		item, ok := paths[path].(map[string]any)
		if !ok {
			t.Fatalf("missing path %s", path)
		}
		get, ok := item["get"].(map[string]any)
		if !ok {
			t.Fatalf("missing GET %s", path)
		}
		return get
	}
	queries := func(get map[string]any) map[string]map[string]any {
		t.Helper()
		out := map[string]map[string]any{}
		params, _ := get["parameters"].([]any)
		for _, raw := range params {
			param := raw.(map[string]any)
			if param["in"] == "query" {
				out[param["name"].(string)] = param["schema"].(map[string]any)
			}
		}
		return out
	}
	for _, path := range []string{"/api/v1/workspaces/{id}/memories", "/api/v1/me/memories"} {
		q := queries(operation(path))
		for _, key := range []string{"q", "kind", "status", "member_id", "source_message_id", "cursor"} {
			if q[key]["type"] != "string" {
				t.Fatalf("%s has no %s query", path, key)
			}
		}
		if q["limit"]["maximum"] != float64(100) || q["limit"]["default"] != float64(30) {
			t.Fatalf("memory query bounds = %+v", q)
		}
	}
	content := operation("/api/v1/runs/{id}/messages/{messageID}/content")
	contentQuery := queries(content)
	if contentQuery["cursor"] == nil || contentQuery["limit"]["maximum"] != float64(32) || contentQuery["limit"]["default"] != float64(8) {
		t.Fatalf("content query bounds = %+v", contentQuery)
	}
	history := operation("/api/v1/runs/{id}/event-history")
	historyQuery := queries(history)
	if historyQuery["after"]["minimum"] != float64(0) || historyQuery["limit"]["maximum"] != float64(500) || historyQuery["limit"]["default"] != float64(100) {
		t.Fatalf("event history query bounds = %+v", historyQuery)
	}
	for name, get := range map[string]map[string]any{"content": content, "history": history} {
		responses := get["responses"].(map[string]any)
		if responses["default"].(map[string]any)["content"].(map[string]any)["application/json"] == nil {
			t.Fatalf("%s errors are not JSON", name)
		}
	}
	run := schema(reflect.TypeFor[domexec.Run]())["properties"].(map[string]any)
	for _, name := range []string{"execution_policy", "started_at", "deadline_at", "policy_adopted_at"} {
		if _, ok := run[name]; !ok {
			t.Fatalf("Run schema is missing %s", name)
		}
	}
	attempt := schema(reflect.TypeFor[domexec.Attempt]())["properties"].(map[string]any)
	for _, name := range []string{"failure_kind", "usage_known", "input_tokens", "output_tokens"} {
		if _, ok := attempt[name]; !ok {
			t.Fatalf("Attempt schema is missing %s", name)
		}
	}
	message := schema(reflect.TypeFor[domconv.Message]())["properties"].(map[string]any)
	for _, name := range []string{"content_format", "content_bytes", "content_truncated"} {
		if _, ok := message[name]; !ok {
			t.Fatalf("Message schema is missing %s", name)
		}
	}
}

func TestPersonalizedLearningContract(t *testing.T) {
	doc := readContract(t)
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, name := range []string{
		"LearningEntry",
		"LearningFileDiagnostic",
		"LearningOverview",
		"LearningSettings",
		"ThreadLearningView",
		"GlobalSkillsOverview",
	} {
		if schemas[name] == nil {
			t.Fatalf("missing schema %s", name)
		}
	}
	for _, leaked := range []string{"Entry", "FileDiagnostic"} {
		if schemas[leaked] != nil {
			t.Fatalf("unexpected leaked alias schema %s", leaked)
		}
	}
	paths := doc["paths"].(map[string]any)
	for _, route := range []struct {
		path   string
		method string
		csrf   bool
	}{
		{"/api/v1/learning/overview", "get", false},
		{"/api/v1/learning/settings", "get", false},
		{"/api/v1/learning/settings", "patch", true},
		{"/api/v1/learning/entries/{id}", "patch", true},
		{"/api/v1/threads/{id}/learning", "get", false},
		{"/api/v1/skills/global", "get", false},
	} {
		item, ok := paths[route.path].(map[string]any)
		if !ok || item[route.method] == nil {
			t.Fatalf("missing route %s %s", route.method, route.path)
		}
		op := item[route.method].(map[string]any)
		headers := map[string]bool{}
		if rawParams, ok := op["parameters"].([]any); ok {
			for _, raw := range rawParams {
				param := raw.(map[string]any)
				if param["in"] == "header" && param["required"] == true {
					headers[param["name"].(string)] = true
				}
			}
		}
		if route.csrf && !headers["X-CSRF-Token"] {
			t.Fatalf("%s %s missing required X-CSRF-Token header", route.method, route.path)
		}
		if headers["If-Match"] {
			t.Fatalf("%s %s should not require If-Match", route.method, route.path)
		}
	}
}
