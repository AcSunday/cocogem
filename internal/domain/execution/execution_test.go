package execution

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

func TestRunExecutionPolicyDistinguishesUnsetFromExplicitZero(t *testing.T) {
	b, err := json.Marshal(Run{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "execution_policy") {
		t.Fatalf("unset policy was serialized: %s", b)
	}
	run := Run{ExecutionPolicy: &ExecutionPolicy{StallAction: "warn"}}
	b, err = json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	var got Run
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.ExecutionPolicy == nil || got.ExecutionPolicy.RunTimeout != 0 || got.ExecutionPolicy.FirstResponse != 0 {
		t.Fatalf("explicit zero policy lost: %+v", got.ExecutionPolicy)
	}
	run.ExecutionPolicy.RunTimeout = 90 * time.Minute
	b, _ = json.Marshal(run)
	if !strings.Contains(string(b), `"run_timeout_ns":5400000000000`) {
		t.Fatalf("duration was not an integer nanosecond value: %s", b)
	}
}

func TestAttemptAndMessageRecoveryFieldsRoundTrip(t *testing.T) {
	attempt := Attempt{FailureKind: "context_overflow", InputPlanDigest: "plan", CheckpointDigest: "checkpoint", RecoveredFrom: "attempt-old", UsageKnown: true, InputTokens: 12, OutputTokens: 3}
	b, err := json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	var got Attempt
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.FailureKind != attempt.FailureKind || got.InputPlanDigest != "plan" || got.CheckpointDigest != "checkpoint" || got.RecoveredFrom != "attempt-old" || !got.UsageKnown || got.InputTokens != 12 || got.OutputTokens != 3 {
		t.Fatalf("attempt recovery fields lost: %+v", got)
	}
	if (conversation.Message{}).Format() != id.ContentFormatInline {
		t.Fatal("legacy message format is not inline")
	}
	message := conversation.Message{ContentFormat: id.ContentFormatChunksV1, ContentBytes: 9000, ContentTruncated: true}
	if message.Format() != id.ContentFormatChunksV1 {
		t.Fatal("chunked message format lost")
	}
}

func TestTerminal(t *testing.T) {
	for _, s := range []string{"succeeded", "failed", "canceled", "interrupted", "yielded"} {
		if !Terminal(s) {
			t.Fatal(s)
		}
	}
	if Terminal("canceling") {
		t.Fatal("unconfirmed cancellation is terminal")
	}
}

func TestDeliveredArtifactsMatchExactVersion(t *testing.T) {
	run := Run{ID: "run", Status: "succeeded", Delivery: &conversation.Delivery{ArtifactRefs: []conversation.ArtifactRef{{ID: "artifact", Version: 2}}}}
	first := conversation.Artifact{ID: "artifact", Version: 1, RunID: run.ID}
	second := conversation.Artifact{ID: "artifact", Version: 2, RunID: run.ID}
	foreign := conversation.Artifact{ID: "artifact", Version: 2, RunID: "other"}

	if IsDeliveredArtifact(run, first) {
		t.Fatal("an undelivered version was accepted")
	}
	if !IsDeliveredArtifact(run, second) {
		t.Fatal("the exact delivered version was rejected")
	}
	if IsDeliveredArtifact(run, foreign) {
		t.Fatal("an artifact from another run was accepted")
	}
	if got := FinalArtifacts(run, []conversation.Artifact{first, second, foreign}); len(got) != 1 || got[0].Version != 2 {
		t.Fatalf("final artifacts = %+v", got)
	}
}

func TestLegacyTerminalArtifactsStayVisibleWithoutDelivery(t *testing.T) {
	artifact := conversation.Artifact{ID: "artifact", Version: 1, RunID: "legacy"}
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{"queued", false},
		{"running", false},
		{"canceling", false},
		{"succeeded", true},
		{"failed", true},
		{"canceled", true},
		{"interrupted", true},
	} {
		run := Run{ID: "legacy", Status: tc.status}
		if got := IsDeliveredArtifact(run, artifact); got != tc.want {
			t.Fatalf("status %s: delivered = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestRecordedDeliveryRequiresSucceededRun(t *testing.T) {
	artifact := conversation.Artifact{ID: "artifact", Version: 1, RunID: "run"}
	delivery := &conversation.Delivery{ArtifactRefs: []conversation.ArtifactRef{{ID: "artifact", Version: 1}}}
	for _, status := range []string{"queued", "running", "canceling", "failed", "canceled", "interrupted"} {
		run := Run{ID: "run", Status: status, Delivery: delivery}
		if IsDeliveredArtifact(run, artifact) {
			t.Fatalf("status %s: a non-succeeded run exposed a draft artifact", status)
		}
	}
	if !IsDeliveredArtifact(Run{ID: "run", Status: "succeeded", Delivery: delivery}, artifact) {
		t.Fatal("the succeeded run's exact delivered version was rejected")
	}
}
