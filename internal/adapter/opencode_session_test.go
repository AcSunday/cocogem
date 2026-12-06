package adapter

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestManagedSessionRequiresSupportedExecutorAndIdentity(t *testing.T) {
	provider := Provider{command: fakeProvider("success").command}
	request := testRequest()
	request.Executor = "unsupported_cli"
	request.SessionKey = "unsupported-session-key"
	err := provider.run(t.Context(), request, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(string, map[string]any) error { return nil }, runOptions{SkipCheck: true})
	if err == nil || !strings.Contains(err.Error(), "不支持") && !strings.Contains(err.Error(), "does not support") {
		t.Fatalf("unsupported executor obtained managed session storage: %v", err)
	}
}
