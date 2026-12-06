package adapter

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"testing"
)

func TestReviewJoinedFailureIsNotDeduplicatedByCancellation(t *testing.T) {
	provider := &contract.Failure{Kind: contract.FailureAuthentication, Reason: "provider rejected request"}
	failures := contract.AppendFailure(nil, context.Canceled)
	failures = contract.AppendFailure(failures, errors.Join(context.Canceled, provider))
	result := errors.Join(failures...)
	var actual *contract.Failure
	if !errors.Is(result, context.Canceled) || !errors.As(result, &actual) || actual != provider {
		t.Fatalf("failure aggregation discarded independent provider evidence: %v", result)
	}
}
