package exec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/tool/registry"
)

func TestTaskCommandHelper(t *testing.T) {
	if os.Getenv("COCOGEM_TASK_COMMAND_HELPER") != "1" {
		return
	}
	if err := os.WriteFile("result.unlisted", []byte{0, 1, 2, 3, 255}, 0600); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestTaskCommandExecutesInFullAccessAndCaptures(t *testing.T) {
	t.Setenv("COCOGEM_TASK_COMMAND_HELPER", "1")
	root := t.TempDir()
	var captured []domconv.Source
	scope := registry.Scope{Root: root, WorkDir: root, Capture: func(s domconv.Source) (domconv.Source, error) {
		s.ID = "captured"
		captured = append(captured, s)
		return s, nil
	}}
	raw, _ := json.Marshal(map[string]any{"argv": []string{os.Args[0], "-test.run=^TestTaskCommandHelper$"}})
	if _, err := ExecuteCommand(t.Context(), raw, scope); err == nil {
		t.Fatal("controlled execution ran a command")
	}
	scope.ExecutionMode = domperm.ExecutionFullAccess
	result, err := ExecuteCommand(t.Context(), raw, scope)
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		ExitCode int `json:"exit_code"`
	}
	if err := json.Unmarshal([]byte(result), &receipt); err != nil || receipt.ExitCode != 0 {
		t.Fatalf("command receipt=%s, %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(root, "result.unlisted")); err != nil {
		t.Fatalf("expected output file from command: %v", err)
	}
	if len(captured) != 1 || captured[0].Kind != "command" {
		t.Fatal("missing command observation")
	}
}
