package permission

import (
	"slices"
	"testing"
)

func TestRequestableActionsCoverDeniableClasses(t *testing.T) {
	for _, action := range []string{"read", "write", "run_test", "execute", "network", "publish_artifact"} {
		if !slices.Contains(RequestableActions(ExecutionWorkspaceAutonomous), action) {
			t.Fatalf("%s cannot request %q: %v", ExecutionWorkspaceAutonomous, action, RequestableActions(ExecutionWorkspaceAutonomous))
		}
	}
	if got := RequestableActions(ExecutionFullAccess); len(got) != 0 {
		t.Fatalf("full access should ask nothing: %v", got)
	}
}

func TestGrantCoversActionLevels(t *testing.T) {
	if !GrantCoversAction("write", "read") || !GrantCoversAction("execute", "write") {
		t.Fatal("a higher grant level must cover a lower request")
	}
	if GrantCoversAction("read", "write") || GrantCoversAction("read", "execute") {
		t.Fatal("a read grant must not authorize a write or command")
	}
	if got := ActionForTool("list_history"); got != "read" {
		t.Fatalf("ActionForTool(list_history) = %q, want read", got)
	}
}

func TestActionForNativeToolCoversModernCLITools(t *testing.T) {
	cases := map[string]string{
		"patch":              "write",
		"NotebookEdit":       "write",
		"manage_task":        "execute",
		"send_command_input": "execute",
		"update_steps":       "read",
	}
	for tool, want := range cases {
		if got := ActionForNativeTool(tool); got != want {
			t.Errorf("ActionForNativeTool(%q) = %q, want %q", tool, got, want)
		}
	}
}
