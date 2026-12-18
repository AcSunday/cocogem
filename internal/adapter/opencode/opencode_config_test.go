package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

func TestOpenCodeConnectionConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", dir)
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"providers":{"fixture":{"settings":{"timeout":60000}}}}`)
	t.Setenv("COCOGEM_SYNTHETIC_KEY", "synthetic-only")
	if err := os.WriteFile(filepath.Join(dir, "key.txt"), []byte("synthetic-file-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := `{
 // retain endpoint strings including slashes and commas
 "model":"fixture/model#high",
 "providers":{"fixture":{"settings":{"baseURL":"https://example.invalid/v1", "apiKey":"{env:COCOGEM_SYNTHETIC_KEY}", "fileKey":"{file:key.txt}",},}},
 "plugins":["unsafe-plugin"],"instructions":["private.md"],"mcp":{"servers":{"unrelated":{}}},
 "agents":{"user":{"system":"unrelated"}},"permissions":[{"action":"*","resource":"*","effect":"allow"}],
}`
	if err := os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := openCodeConnectionConfig()
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(config)
	for _, unexpected := range []string{"unsafe-plugin", "private.md", "unrelated", "permissions", "instructions"} {
		if strings.Contains(string(encoded), unexpected) {
			t.Fatalf("forwarded %s", unexpected)
		}
	}
	settings := config["providers"].(map[string]any)["fixture"].(map[string]any)["settings"].(map[string]any)
	if config["model"] != "fixture/model#high" || settings["apiKey"] != "synthetic-only" || settings["fileKey"] != "synthetic-file-key" || settings["timeout"] != float64(60000) {
		t.Fatalf("connection forwarding failed: %v", config)
	}
}

func TestOpenCodeConfigRejectsInvalidInput(t *testing.T) {
	for _, test := range []struct{ name, raw string }{
		{"unterminated comment", `{"model":"fixture/model" /*`},
		{"malformed", `{"model":`},
		{"oversized", strings.Repeat(" ", 1024*1024+1)},
		{"missing file", `{"providers":{"fixture":{"settings":{"apiKey":"{file:missing}"}}}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := mergeOpenCodeConfig(map[string]any{}, []byte(test.raw), t.TempDir()); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestOpenCodeCredentialSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.db")
	t.Setenv("OPENCODE_DB", path)
	db, err := openOpenCodeFixtureDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, active := range []int{0, 1} {
		_, err = db.Exec(`INSERT INTO credential (id,integration_id,label,value,active,time_created,time_updated) VALUES (?, 'fixture', 'public fixture', '{"type":"key","key":"synthetic-only"}', ?, 1, 1)`, string(rune('a'+active)), active)
		if err != nil {
			t.Fatal(err)
		}
	}
	credentials, err := openCodeCredentials(context.Background())
	if err != nil || len(credentials) != 1 || credentials[0].ID != "b" {
		t.Fatalf("credentials=%d err=%v", len(credentials), err)
	}
}

func openOpenCodeFixtureDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE credential (id TEXT PRIMARY KEY, integration_id TEXT, label TEXT NOT NULL, value TEXT NOT NULL, connector_id TEXT, method_id TEXT, active INTEGER, time_created INTEGER NOT NULL, time_updated INTEGER NOT NULL)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func TestOpenCodeCredentialSnapshotNullableIntegration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.db")
	t.Setenv("OPENCODE_DB", path)
	db, err := openOpenCodeFixtureDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO credential (id,integration_id,label,value,active,time_created,time_updated) VALUES ('cred_null', NULL, 'nullable integration', '{"type":"key","key":"synthetic-only"}', 1, 1, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	credentials, err := openCodeCredentials(context.Background())
	if err != nil || len(credentials) != 1 || credentials[0].ID != "cred_null" {
		t.Fatalf("nullable integration_id failed: credentials=%+v err=%v", credentials, err)
	}
}

func TestOpenCodePreparePreservesPoliciesAndDisablesAutomations(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     string
		trusted  bool
		approver bool
	}{
		{"workspace_autonomous", "workspace_autonomous", false, false},
		{"workspace_autonomous_with_approver", "workspace_autonomous", false, true},
		{"trusted_native", "full_access", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate, err := bridge.New(t.Context(), testRequest().Tools, nil, discardObserve)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			gate.SetTrustedNative(tc.trusted)
			req := testRequest()
			req.ExecutionMode = tc.mode
			if tc.approver {
				live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "")
				gate.SetApprover(bridge.NewNativeApprover(gate, live, req, "opencode", nil))
			}
			dir := t.TempDir()
			plan := Plan{
				Config: openCodeProbeConfig("https://example.invalid"),
				Model:  "cocogem-probe/cocogem-probe",
			}
			if _, _, err := (Driver{}).prepareOpenCode(t.Context(), req, dir, gate, "", &plan, ""); err != nil {
				t.Fatalf("prepareOpenCode failed: %v", err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "opencode.json"))
			if err != nil {
				t.Fatal(err)
			}
			var written map[string]any
			if err := json.Unmarshal(raw, &written); err != nil {
				t.Fatal(err)
			}
			if automations, ok := written["automations"].(bool); !ok || automations {
				t.Errorf("automations=%v (present=%v), want false", written["automations"], ok)
			}
			policies, _ := written["policies"].([]any)
			var sawSkillDeny, sawPluginDeny, sawToolAllow, sawPrivatePluginAllow bool
			expectedPluginDir := filepath.Join(filepath.Dir(dir), "cocogem-plugin")
			if eval, err := filepath.EvalSymlinks(expectedPluginDir); err == nil {
				expectedPluginDir = eval
			}
			for _, entry := range policies {
				p, _ := entry.(map[string]any)
				if p["action"] == "skill.use" && p["resource"] == "*" && p["effect"] == "deny" {
					sawSkillDeny = true
				}
				if p["action"] == "plugin.use" && p["resource"] == "*" && p["effect"] == "deny" {
					sawPluginDeny = true
				}
				if p["action"] == "tool.use" && p["resource"] == "*" && p["effect"] == "allow" {
					sawToolAllow = true
				}
				if p["action"] == "plugin.use" && p["resource"] == expectedPluginDir && p["effect"] == "allow" {
					sawPrivatePluginAllow = true
				}
			}
			if !sawSkillDeny || !sawPluginDeny || !sawToolAllow || sawPrivatePluginAllow != tc.approver {
				t.Fatalf("policies unexpected: skillDeny=%v pluginDeny=%v toolAllow=%v privatePluginAllow=%v (want %v) policies=%+v",
					sawSkillDeny, sawPluginDeny, sawToolAllow, sawPrivatePluginAllow, tc.approver, policies)
			}
		})
	}
}

func TestOpenCodePlanWaitsPastFirstModelUpdatedForConfiguredModel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		selected string
		cfgModel string
	}{
		{"default configured model settles on second model.updated", "default", "custom/target"},
		{"explicit selected model settles on second model.updated", "custom/target", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var settled atomic.Bool
			triggered := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/event":
					w.Header().Set("Content-Type", "text/event-stream")
					flusher, _ := w.(http.Flusher)
					fmt.Fprint(w, "data: {\"type\":\"server.connected\"}\n\n")
					if flusher != nil {
						flusher.Flush()
					}
					select {
					case <-triggered:
					case <-r.Context().Done():
						return
					}
					fmt.Fprint(w, "data: {\"type\":\"model.updated\"}\n\n")
					if flusher != nil {
						flusher.Flush()
					}
					time.Sleep(80 * time.Millisecond)
					settled.Store(true)
					fmt.Fprint(w, "data: {\"type\":\"model.updated\"}\n\n")
					if flusher != nil {
						flusher.Flush()
					}
					<-r.Context().Done()
				case "/api/model/default":
					select {
					case triggered <- struct{}{}:
					default:
					}
					if !settled.Load() {
						fmt.Fprint(w, `{"data":{"providerID":"opencode","id":"big-pickle"}}`)
						return
					}
					fmt.Fprint(w, `{"data":{"providerID":"custom","id":"target","settings":{"baseURL":"https://upstream.invalid/v1"}}}`)
				case "/api/model":
					if !settled.Load() {
						fmt.Fprint(w, `{"data":[{"providerID":"opencode","id":"big-pickle"}]}`)
						return
					}
					fmt.Fprint(w, `{"data":[{"providerID":"opencode","id":"big-pickle"},{"providerID":"custom","id":"target","settings":{"baseURL":"https://upstream.invalid/v1"}}]}`)
				case "/api/provider/custom":
					fmt.Fprint(w, `{"data":{"id":"custom","settings":{"baseURL":"https://provider.invalid/v1"}}}`)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()

			cfgDir := t.TempDir()
			t.Setenv("OPENCODE_CONFIG_DIR", cfgDir)
			t.Setenv("OPENCODE_CONFIG", "")
			t.Setenv("OPENCODE_CONFIG_CONTENT", "")
			t.Setenv("OPENCODE_DB", filepath.Join(cfgDir, "missing.db"))
			cfg := map[string]any{}
			if tc.cfgModel != "" {
				cfg["model"] = tc.cfgModel
			}
			rawCfg, _ := json.Marshal(cfg)
			if err := os.WriteFile(filepath.Join(cfgDir, "opencode.json"), rawCfg, 0600); err != nil {
				t.Fatal(err)
			}

			d := Driver{
				Command: func(_ string, _ ...string) *exec.Cmd {
					return exec.Command("sh", "-c", fmt.Sprintf(`printf '{"url":"%s"}\n'; exec cat >/dev/null`, server.URL))
				},
			}
			plan, err := d.openCodePlan(t.Context(), tc.selected)
			if err != nil {
				t.Fatalf("openCodePlan failed: %v", err)
			}
			if plan.Model != "custom/target" {
				t.Fatalf("plan.Model=%q want %q", plan.Model, "custom/target")
			}
		})
	}
}

func TestOpenCodeBuiltInProviderGatewayFromCatalogAndProviderAPI(t *testing.T) {
	for _, tc := range []struct {
		name               string
		modelHasBaseURL    bool
		existingConfigJSON string
	}{
		{"model catalog settings.baseURL", true, `{}`},
		{"provider API fallback preserves existing provider settings", false, `{"providers":{"builtin":{"settings":{"timeout":60000}}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "builtin "+r.URL.Path)
			}))
			defer upstream.Close()

			triggered := make(chan struct{}, 1)
			catalogServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/event":
					w.Header().Set("Content-Type", "text/event-stream")
					flusher, _ := w.(http.Flusher)
					fmt.Fprint(w, "data: {\"type\":\"server.connected\"}\n\n")
					if flusher != nil {
						flusher.Flush()
					}
					select {
					case <-triggered:
					case <-r.Context().Done():
						return
					}
					fmt.Fprint(w, "data: {\"type\":\"model.updated\"}\n\n")
					if flusher != nil {
						flusher.Flush()
					}
					<-r.Context().Done()
				case "/api/model/default":
					select {
					case triggered <- struct{}{}:
					default:
					}
					fmt.Fprint(w, `{"data":null}`)
				case "/api/model":
					item := map[string]any{"providerID": "builtin", "id": "fast"}
					if tc.modelHasBaseURL {
						item["settings"] = map[string]any{"baseURL": upstream.URL + "/v1"}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{item}})
				case "/api/provider/builtin":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"data": map[string]any{
							"id":       "builtin",
							"settings": map[string]any{"baseURL": upstream.URL + "/v1"},
						},
					})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer catalogServer.Close()

			cfgDir := t.TempDir()
			t.Setenv("OPENCODE_CONFIG_DIR", cfgDir)
			t.Setenv("OPENCODE_CONFIG", "")
			t.Setenv("OPENCODE_CONFIG_CONTENT", "")
			t.Setenv("OPENCODE_DB", filepath.Join(cfgDir, "missing.db"))
			if err := os.WriteFile(filepath.Join(cfgDir, "opencode.json"), []byte(tc.existingConfigJSON), 0600); err != nil {
				t.Fatal(err)
			}

			d := Driver{
				Command: func(_ string, _ ...string) *exec.Cmd {
					return exec.Command("sh", "-c", fmt.Sprintf(`printf '{"url":"%s"}\n'; exec cat >/dev/null`, catalogServer.URL))
				},
			}
			plan, err := d.ResolvePlan(t.Context(), "builtin/fast")
			if err != nil {
				t.Fatalf("ResolvePlan failed: %v", err)
			}
			gate := bridge.NewFake("127.0.0.1:1", "synthetic", &sandbox.Native{})
			t.Cleanup(func() {
				if gate.ModelGateway() != nil {
					gate.ModelGateway().Close()
				}
			})
			outDir := t.TempDir()
			if _, _, err := d.Prepare(t.Context(), contract.Request{ExecutionMode: "workspace_autonomous"}, outDir, gate, "", &plan); err != nil {
				t.Fatalf("Prepare failed for built-in provider: %v", err)
			}
			if gate.ModelGateway() == nil {
				t.Fatal("ModelGateway was not created")
			}
			raw, err := os.ReadFile(filepath.Join(outDir, "opencode.json"))
			if err != nil {
				t.Fatal(err)
			}
			var written map[string]any
			if err := json.Unmarshal(raw, &written); err != nil {
				t.Fatal(err)
			}
			providers, _ := written["providers"].(map[string]any)
			prov, _ := providers["builtin"].(map[string]any)
			settings, _ := prov["settings"].(map[string]any)
			if settings["baseURL"] != gate.ModelGateway().URL() {
				t.Fatalf("injected baseURL=%v want %q", settings["baseURL"], gate.ModelGateway().URL())
			}
			if !tc.modelHasBaseURL && settings["timeout"] != float64(60000) {
				t.Fatalf("existing provider settings lost: %+v", settings)
			}
			resp, err := http.Get(gate.ModelGateway().URL() + "/chat/completions")
			if err != nil {
				t.Fatalf("gateway request failed: %v", err)
			}
			defer resp.Body.Close()
			var body strings.Builder
			buf := make([]byte, 256)
			n, _ := resp.Body.Read(buf)
			body.Write(buf[:n])
			if resp.StatusCode != http.StatusOK || body.String() != "builtin /v1/chat/completions" {
				t.Fatalf("gateway status=%d body=%q", resp.StatusCode, body.String())
			}
		})
	}
}
