package adapter

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/agy"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/codex"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/adapter/opencode"
	"github.com/AcSunday/cocogem/internal/adapter/pi"
	"github.com/AcSunday/cocogem/internal/adapter/probe"
)

func TestTier2BuildInputTextDedupesSystemAndPreservesDelimiter(t *testing.T) {
	req := contract.Request{
		System:      "STATIC SYSTEM PERSONA",
		StepTail:    "Step instruction: inspect delta.\nCurrent host UTC time: 2026-01-01T00:00:00Z",
		SessionMode: "fresh",
		SessionKey:  "sess-1",
	}
	promptJSON := []byte(`[{"role":"user","content":[{"type":"text","text":"hello"}]}]`)

	freshNative := bridge.BuildInputText(req, promptJSON, false, nil, true)
	if strings.Contains(freshNative, "STATIC SYSTEM PERSONA") {
		t.Fatalf("fresh native-channel input duplicated req.System: %s", freshNative)
	}
	if !strings.Contains(freshNative, "User messages and upstream evidence:\n"+string(promptJSON)) {
		t.Fatalf("fresh native-channel input broke delimiter contract: %s", freshNative)
	}

	req.SessionMode = "resume"
	resumeNative := bridge.BuildInputText(req, promptJSON, false, nil, true)
	if strings.Contains(resumeNative, "STATIC SYSTEM PERSONA") {
		t.Fatalf("resume native-channel input duplicated req.System: %s", resumeNative)
	}
	if !strings.Contains(resumeNative, "Step instruction: inspect delta.") {
		t.Fatalf("resume native-channel input omitted StepTail: %s", resumeNative)
	}
	_, payload, ok := strings.Cut(resumeNative, "User messages and upstream evidence:\n")
	if !ok || payload != string(promptJSON) {
		t.Fatalf("resume native-channel input did not end with exact promptJSON: %q", resumeNative)
	}

	resumeFallback := bridge.BuildInputText(req, promptJSON, false, nil, false)
	if !strings.Contains(resumeFallback, "STATIC SYSTEM PERSONA") {
		t.Fatalf("non-native fallback omitted req.System: %s", resumeFallback)
	}
}

func TestTier2NativeSystemChannelsAcrossAllFiveAdapters(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("COCOGEM_DATA_DIR", dataDir)
	t.Cleanup(func() {
		_ = filepath.WalkDir(dataDir, func(path string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(path, 0700)
			}
			return nil
		})
	})
	gate, err := bridge.New(t.Context(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()

	staticSystem := "Static persona: CatAlpha.\nCurrent role=responder."
	req := contract.Request{
		Model:  "fixture-model",
		System: staticSystem,
		Tools:  []contract.Tool{{Name: "list_history", Description: "List history", Schema: map[string]any{"type": "object"}}},
	}

	t.Run("pi", func(t *testing.T) {
		piReq := req
		piReq.Executor = "pi"
		piReq.ReadOnly = true
		args, _, err := pi.Prepare(piReq, t.TempDir(), gate, "http://127.0.0.1:9", nil)
		if err != nil {
			t.Fatal(err)
		}
		idx := slices.Index(args, "--append-system-prompt")
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != staticSystem {
			t.Fatalf("pi missing --append-system-prompt: %v", args)
		}
		// Ungated preparePi must keep --no-builtin-tools even when ReadOnly is true.
		if !slices.Contains(args, "--no-builtin-tools") {
			t.Fatalf("ungated pi read-only turn dropped --no-builtin-tools: %v", args)
		}
	})

	t.Run("opencode", func(t *testing.T) {
		ocReq := req
		ocReq.Executor = "opencode"
		dir := t.TempDir()
		driver := opencode.New(nil, "")
		if _, _, err := driver.Prepare(t.Context(), ocReq, dir, gate, "http://127.0.0.1:9", nil); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "opencode.json"))
		if err != nil {
			t.Fatal(err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		agents, _ := cfg["agents"].(map[string]any)
		cocogemAgent, _ := agents["cocogem"].(map[string]any)
		if cocogemAgent["system"] != staticSystem {
			t.Fatalf("opencode agents.cocogem.system = %q, want %q", cocogemAgent["system"], staticSystem)
		}
	})

	t.Run("codex", func(t *testing.T) {
		codexReq := req
		codexReq.Executor = "codex"
		workDir := t.TempDir()
		if _, _, err := codex.Prepare(codexReq, workDir, gate, true, nil); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(workDir, "models.json"))
		if err != nil {
			t.Fatal(err)
		}
		var catalog struct {
			Models []struct {
				ModelMessages struct {
					InstructionsTemplate string `json:"instructions_template"`
				} `json:"model_messages"`
			} `json:"models"`
		}
		if err := json.Unmarshal(raw, &catalog); err != nil || len(catalog.Models) != 1 {
			t.Fatalf("invalid codex models.json: %v", err)
		}
		if !strings.Contains(catalog.Models[0].ModelMessages.InstructionsTemplate, staticSystem) {
			t.Fatalf("codex instructions_template missing static system: %q", catalog.Models[0].ModelMessages.InstructionsTemplate)
		}
	})

	t.Run("agy", func(t *testing.T) {
		agyReq := req
		agyReq.Executor = "agy"
		configDir := t.TempDir()
		broker, err := bridge.NewGateBroker(nil, nil, t.TempDir(), configDir, "agy")
		if err != nil {
			t.Fatal(err)
		}
		defer broker.Close()
		args, err := agy.Prepare(agyReq, configDir, gate, broker, map[string]any{}, "http://127.0.0.1:9")
		if err != nil {
			t.Fatal(err)
		}
		var addDirs []string
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "--add-dir" {
				addDirs = append(addDirs, args[i+1])
			}
		}
		if len(addDirs) != 2 || !slices.Contains(addDirs, configDir) {
			t.Fatalf("agy expected 2 --add-dir entries (configDir + rulesDir), got %v", addDirs)
		}
		rulesDir := addDirs[0]
		if rulesDir == configDir {
			rulesDir = addDirs[1]
		}
		data, err := os.ReadFile(filepath.Join(rulesDir, "AGENTS.md"))
		if err != nil {
			t.Fatalf("read agy rulesDir AGENTS.md: %v", err)
		}
		if string(data) != staticSystem {
			t.Fatalf("agy AGENTS.md = %q, want %q", string(data), staticSystem)
		}
	})
}

func TestProbeDetectsOptionalClaudeCacheFlags(t *testing.T) {
	makeLauncher := func(helpText string) func(string, ...string) *exec.Cmd {
		return func(_ string, args ...string) *exec.Cmd {
			if len(args) > 0 && args[len(args)-1] == "--version" {
				return exec.Command("sh", "-c", "printf '2.1.337 (Claude Code)\\n'")
			}
			return exec.Command("sh", "-c", "printf '%s\\n' \"$1\"", "--", helpText)
		}
	}
	baseHelp := "--restricted --tools --strict-mcp-config --setting-sources --permission-prompts --no-session-persistence --settings --disable-slash-commands"
	oldInfo, err := probe.CheckWithLauncher(t.Context(), "claude", makeLauncher(baseHelp))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(oldInfo.Capabilities, "claude_exclude_dynamic_system=supported") || slices.Contains(oldInfo.Capabilities, "claude_system_prompt_snapshot=supported") {
		t.Fatalf("old claude help unexpectedly reported optional cache flags: %v", oldInfo.Capabilities)
	}

	newHelp := baseHelp + " --exclude-dynamic-system-prompt-sections --system-prompt-snapshot"
	newInfo, err := probe.CheckWithLauncher(t.Context(), "claude", makeLauncher(newHelp))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(newInfo.Capabilities, "claude_exclude_dynamic_system=supported") || !slices.Contains(newInfo.Capabilities, "claude_system_prompt_snapshot=supported") {
		t.Fatalf("new claude help did not report optional cache flags: %v", newInfo.Capabilities)
	}
}
