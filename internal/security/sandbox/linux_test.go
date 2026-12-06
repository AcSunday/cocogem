//go:build linux

package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLinuxBubblewrapProbeReportsHonestly(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	err := ProbeLinuxBubblewrap(ctx)
	if err != nil {
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("probe error is not a fail-closed capability gap: %v", err)
		}
		return
	}
	if _, err := PrepareCommand(ctx, t.TempDir(), Policy{}, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unverified cross-build was admitted: %v", err)
	}
}
