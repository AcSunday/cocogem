package conversation

import (
	"slices"
	"testing"
)

func TestAudienceMetaVisibilityAndFlow(t *testing.T) {
	pub := AudienceMeta{}
	if pub.NormalizedAudience() != AudiencePublic || pub.IsRestricted() || !pub.VisibleToMember("anyone") || !pub.VisibleToMember("") {
		t.Fatalf("empty audience should behave as public: %+v", pub)
	}

	privAB := AudienceMeta{Audience: AudiencePrivate, VisibleTo: NormalizeVisibleTo("cat-b", "cat-a", "cat-a", " ")}
	if !slices.Equal(privAB.VisibleTo, []string{"cat-a", "cat-b"}) {
		t.Fatalf("NormalizeVisibleTo = %v", privAB.VisibleTo)
	}
	if !privAB.IsRestricted() || !privAB.VisibleToMember("cat-a") || !privAB.VisibleToMember("cat-b") || privAB.VisibleToMember("cat-c") || privAB.VisibleToMember("") {
		t.Fatalf("private visibility mismatch: %+v", privAB)
	}

	blindSealed := AudienceMeta{Audience: AudienceBlind, VisibleTo: []string{"cat-a"}, BlindBatchID: "blind:1"}
	if !blindSealed.IsRestricted() || blindSealed.IsUnsealed() || !blindSealed.VisibleToMember("cat-a") || blindSealed.VisibleToMember("cat-b") {
		t.Fatalf("sealed blind visibility mismatch: %+v", blindSealed)
	}

	blindUnsealed := blindSealed
	blindUnsealed.UnsealedAt = "2026-01-01T00:00:00Z"
	if blindUnsealed.IsRestricted() || !blindUnsealed.IsUnsealed() || !blindUnsealed.VisibleToMember("cat-b") {
		t.Fatalf("unsealed blind should be public: %+v", blindUnsealed)
	}

	unknown := AudienceMeta{Audience: "secret_unknown", VisibleTo: []string{"cat-a"}}
	if unknown.VisibleToMember("cat-a") {
		t.Fatal("unknown audience must fail closed")
	}

	// Flow checks: public/unsealed -> anywhere; private -> subset only, never wider or public.
	privA := AudienceMeta{Audience: AudiencePrivate, VisibleTo: []string{"cat-a"}}
	privABC := AudienceMeta{Audience: AudiencePrivate, VisibleTo: []string{"cat-a", "cat-b", "cat-c"}}
	if !pub.CanFlowTo(privA) || !blindUnsealed.CanFlowTo(pub) || !privAB.CanFlowTo(privA) || !privAB.CanFlowTo(privAB) {
		t.Fatal("allowed audience flow rejected")
	}
	if privAB.CanFlowTo(pub) || privAB.CanFlowTo(privABC) || blindSealed.CanFlowTo(pub) || blindSealed.CanFlowTo(privAB) {
		t.Fatal("widening audience flow was not blocked")
	}
	// Permanently private content must never flow into an auto-unsealing blind step.
	if privAB.CanFlowTo(blindSealed) {
		t.Fatal("private -> blind flow must be blocked because blind auto-unseals to public")
	}
	// Sealed blind content cannot flow into a different blind batch.
	blindOtherBatch := AudienceMeta{Audience: AudienceBlind, VisibleTo: []string{"cat-a"}, BlindBatchID: "b2"}
	if blindSealed.CanFlowTo(blindOtherBatch) {
		t.Fatal("cross-batch blind -> blind flow must be blocked")
	}
	// Sealed blind content may flow within the same batch or into a narrowed private target.
	if !blindSealed.CanFlowTo(blindSealed) || !blindSealed.CanFlowTo(privA) {
		t.Fatal("same-batch blind or narrowed private flow unexpectedly rejected")
	}
}
