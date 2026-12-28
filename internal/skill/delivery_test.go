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
