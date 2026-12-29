package skill

import (
	"strings"
	"testing"
)

func TestDeliverySkillsAreIndividuallySelectableAndPinned(t *testing.T) {
	reg := mustBuiltinRegistry(t)
	for _, tc := range []struct{ id, other, check string }{
		{"verified-delivery", "research-verification", "prepare_change"},
		{"research-verification", "verified-delivery", "publish_artifact"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			bundle, err := reg.Snapshot(t.TempDir()).BuildBundle([]string{tc.id})
			if err != nil {
				t.Fatal(err)
			}
			view, err := NewBoundView(bundle)
			if err != nil {
				t.Fatal(err)
			}
			body, version, digest, err := view.Read(tc.id, "")
			if err != nil || version == "" || digest == "" || !strings.Contains(body, tc.check) {
				t.Fatalf("missing versioned delivery guidance for %s: %q, %q, %v", tc.id, version, digest, err)
			}
			if _, _, _, err := view.Read(tc.other, ""); err == nil {
				t.Fatalf("disabled delivery skill %s is accessible", tc.other)
			}
		})
	}
}

func TestMethodSelectionLoadsOnlyRequestedDetails(t *testing.T) {
	builtins := mustBuiltinRegistry(t)
	ids := []string{"method-guide", "task-orchestration", "clear-communication", "verified-delivery", "improve-from-feedback", "evaluate-results"}
	bundle, err := builtins.Snapshot(t.TempDir()).BuildBundle(ids)
	if err != nil {
		t.Fatal(err)
	}
	view, err := NewBoundView(bundle)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ id, resource, needle string }{
		{"method-guide", "", "先看用户最终要决定什么"},
		{"method-guide", "references/investigation.md", "原型不能作为"},
		{"task-orchestration", "references/long-running.md", "开发依赖"},
		{"clear-communication", "", "短评"},
		{"verified-delivery", "references/rollout.md", "verify_combination"},
		{"verified-delivery", "references/retention.md", "实验数据"},
		{"improve-from-feedback", "references/verification.md", "误报"},
		{"evaluate-results", "", "分母"},
	} {
		if strings.Contains(view.CataloguePrompt(), tc.needle) {
			t.Fatalf("reference eagerly included: %s", tc.id)
		}
		body, version, digest, err := view.Read(tc.id, tc.resource)
		if err != nil || !strings.Contains(body, tc.needle) || version == "" || digest == "" {
			t.Errorf("unavailable %s %s: %v", tc.id, tc.resource, err)
		}
	}
}
