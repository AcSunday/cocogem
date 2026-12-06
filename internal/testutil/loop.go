package testutil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

// Loop drives one synthetic test member's step against an in-process Model;
// production code never runs Loop (all production execution uses CLI adapters).
type Loop struct {
	Model     contract.Model
	MaxRounds int
	MaxTools  int
}

// Run executes tools with exact identities and never treats missing termination as success.
func (l Loop) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
	rounds := l.MaxRounds
	if rounds == 0 {
		rounds = 12
	}
	toolLimit := l.MaxTools
	if toolLimit == 0 {
		toolLimit = contract.MaxToolCalls
	}
	calls := 0
	seen := map[string]bool{}
	for round := 0; round < rounds; round++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		// An explicit member limit avoids silently dropping required upstream
		// input; zero follows the CLI's configured context window.
		if budget := contract.InputTokenBudget(request.ContextSize); budget > 0 {
			encoded, err := json.Marshal(request)
			if err != nil {
				return err
			}
			if contract.EstimateTokens(string(encoded)) > budget {
				return fmt.Errorf("required context exceeds the %d-token host input budget", budget)
			}
		}
		response, err := l.Model.Complete(ctx, request, func(text string) error { return observe("text", map[string]any{"text": text}) })
		if err != nil {
			return err
		}
		// Each response is one turn; the workflow accumulates turns, while the
		// native adapter reports one cumulative total per attempt.
		usagePayload := map[string]any{
			"input_tokens":          response.InputTokens,
			"output_tokens":         response.OutputTokens,
			"cache_read_tokens":     response.CacheReadTokens,
			"cache_creation_tokens": response.CacheCreationTokens,
			"known":                 response.UsageKnown,
			"semantics":             "turn",
		}
		if response.CostKnown {
			usagePayload["cost_known"] = true
			usagePayload["reported_cost_usd"] = response.ReportedCostUSD
		}
		if err := observe("usage", usagePayload); err != nil {
			return err
		}
		if response.StopReason != "tool_use" {
			if response.StopReason == "end_turn" || response.StopReason == "stop_sequence" {
				return nil
			}
			return errors.New("model completion is unconfirmed")
		}
		request.Messages = append(request.Messages, contract.Message{Role: "assistant", Content: response.Blocks})
		results := []contract.Block{}
		for _, block := range response.Blocks {
			if block.Type != "tool_use" {
				continue
			}
			calls++
			if calls > toolLimit {
				return errors.New("tool-call budget exceeded")
			}
			if block.ID == "" || seen[block.ID] {
				return errors.New("duplicate or missing tool-call identity")
			}
			seen[block.ID] = true
			if err := observe("tool_started", map[string]any{"tool_call_id": block.ID, "name": block.Name, "input": block.Input}); err != nil {
				return err
			}
			started := time.Now()
			var output string
			var callErr error
			if !slices.ContainsFunc(request.Tools, func(t contract.Tool) bool { return t.Name == block.Name }) {
				callErr = errors.New("tool is not allowed for this member")
			} else {
				output, callErr = execute(contract.WithToolCall(ctx, block.ID), block.Name, block.Input)
			}
			status := "ok"
			if callErr != nil {
				status = "error"
				output = "Tool error: " + callErr.Error()
			}
			if len(output) > 65536 {
				return errors.New("tool observation exceeds 64 KiB")
			}
			if err := observe("tool_finished", map[string]any{"tool_call_id": block.ID, "name": block.Name, "status": status, "output": output, "duration_ms": time.Since(started).Milliseconds()}); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			results = append(results, contract.Block{Type: "tool_result", ToolUseID: block.ID, Content: output, IsError: callErr != nil})
		}
		if len(results) == 0 {
			return errors.New("tool continuation contains no tool calls")
		}
		request.Messages = append(request.Messages, contract.Message{Role: "user", Content: results})
	}
	return fmt.Errorf("model-turn budget exceeded (%d)", rounds)
}
