package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter"
	"testing"
)

func TestReviewOnlyRecoverableSignalStaysRecoverable(t *testing.T) {
	for _, kind := range []adapter.FailureKind{adapter.FailureStallTimeout, adapter.FailureFirstResponseTimeout, adapter.FailureContextOverflow} {
		recoverable := &adapter.Failure{Kind: kind, Reason: "checkpoint requested"}
		got := classifyStepError(errors.Join(context.Canceled, recoverable), context.Canceled, false, false, false, false)
		if got.step != "interrupted" || got.kind != string(kind) {
			t.Fatalf("recoverable signal changed without independent evidence: %+v", got)
		}
	}
}

func TestReviewRealFailureOutranksRecoverableSignal(t *testing.T) {
	auth := &adapter.Failure{Kind: adapter.FailureAuthentication, Reason: "provider independently rejected the request"}
	unknown := errors.New("independent persistence failure")
	for _, kind := range []adapter.FailureKind{adapter.FailureStallTimeout, adapter.FailureFirstResponseTimeout, adapter.FailureContextOverflow} {
		t.Run(string(kind), func(t *testing.T) {
			for _, real := range []struct {
				err  error
				kind string
			}{{auth, string(adapter.FailureAuthentication)}, {unknown, failureUnknown}} {
				recoverable := &adapter.Failure{Kind: kind, Reason: "checkpoint requested"}
				got := classifyStepError(errors.Join(context.Canceled, recoverable, real.err), context.Canceled, false, false, false, false)
				if got.step != "failed" || got.attempt != "failed" || got.kind != real.kind {
					t.Fatalf("recoverable signal masked an independent real failure (%v): %+v", real.err, got)
				}
			}
		})
	}
}

func TestReviewIndependentFailureBesideProcessUncertainty(t *testing.T) {
	uncertain := &adapter.Failure{Kind: adapter.FailureProcessUncertain, Reason: "group cleanup unverified"}
	real := errors.New("independent usage persistence failure")
	got := classifyStepError(errors.Join(context.Canceled, uncertain, real), context.Canceled, false, false, false, false)
	if got.step != "failed" || got.attempt != "failed" || got.kind != failureUnknown || got.recovery != recoveryProcessUncertain {
		t.Fatalf("process uncertainty hid a real persistence failure: %+v", got)
	}
}
