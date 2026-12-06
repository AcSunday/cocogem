package opencode

import (
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func discardObserve(string, map[string]any) error { return nil }

func testRequest() contract.Request {
	return contract.Request{
		Executor: "opencode",
		Model:    "default",
		System:   "A scoped public test.",
		Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "read the fixture"}}}},
		Tools:    []contract.Tool{{Name: "read_file", Description: "Read fixture", Schema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}, "additionalProperties": false}}},
	}
}
