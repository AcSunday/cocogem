package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

// claudeVisibleText joins the text events a parse emitted, in order.
func claudeVisibleText(events []capturedEvent) string {
	var text strings.Builder
	for _, event := range events {
		if event.kind == "text" {
			text.WriteString(event.data["text"].(string))
		}
	}
	return text.String()
}

func claudeFrames(frames ...string) string {
	return strings.Join(frames, "\n") + "\n"
}

func claudeInitFrame() string {
	return `{"type":"system","subtype":"init","session_id":"` + nativeSession + `","tools":[]}`
}

func claudeResultFrame() string {
	return `{"type":"result","subtype":"success","is_error":false,"terminal_reason":"completed","session_id":"` + nativeSession + `"}`
}

func claudeStreamFrame(uuid, event string) string {
	return `{"type":"stream_event","uuid":"` + uuid + `","event":` + event + `}`
}

// The installed CLI streams a block under its API content index, then delivers
// the completed block alone in its own assistant frame. A reply that opens with
// a thinking block therefore streams its text at index 1 and repeats it at
// array position 0. These frames mirror that order as captured from Claude Code
// 2.1.323 with --include-partial-messages (bodies replaced by fixtures).
func TestClaudeThinkingReplyIsNotRepeatedByItsCompleteFrame(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_a"}}`),
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`),
		claudeStreamFrame("s3", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"weighing the request"}}`),
		claudeStreamFrame("s4", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"c2ln"}}`),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_a","content":[{"type":"thinking","thinking":"","signature":"c2ln"}]}}`,
		claudeStreamFrame("s5", `{"type":"content_block_stop","index":0}`),
		claudeStreamFrame("s6", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`),
		claudeStreamFrame("s7", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"one plus one "}}`),
		claudeStreamFrame("s8", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"is two."}}`),
		`{"type":"assistant","uuid":"a2","message":{"id":"msg_a","content":[{"type":"text","text":"one plus one is two."}]}}`,
		claudeStreamFrame("s9", `{"type":"content_block_stop","index":1}`),
		claudeStreamFrame("s10", `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`),
		claudeStreamFrame("s11", `{"type":"message_stop"}`),
		claudeResultFrame(),
	)
	events, err := parseWithEvents(t, nil, stream, parseClaude)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := claudeVisibleText(events), "one plus one is two."; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

// Interleaved thinking puts several text blocks in one message. Each one is
// streamed at its own index and completed by a frame at array position 0.
func TestClaudeInterleavedThinkingKeepsEveryTextBlockOnce(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_b"}}`),
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_b","content":[{"type":"thinking","thinking":""}]}}`,
		claudeStreamFrame("s3", `{"type":"content_block_stop","index":0}`),
		claudeStreamFrame("s4", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`),
		claudeStreamFrame("s5", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking the files first."}}`),
		`{"type":"assistant","uuid":"a2","message":{"id":"msg_b","content":[{"type":"text","text":"Checking the files first."}]}}`,
		claudeStreamFrame("s6", `{"type":"content_block_stop","index":1}`),
		claudeStreamFrame("s7", `{"type":"content_block_start","index":2,"content_block":{"type":"thinking","thinking":""}}`),
		`{"type":"assistant","uuid":"a3","message":{"id":"msg_b","content":[{"type":"thinking","thinking":""}]}}`,
		claudeStreamFrame("s8", `{"type":"content_block_stop","index":2}`),
		claudeStreamFrame("s9", `{"type":"content_block_start","index":3,"content_block":{"type":"text","text":""}}`),
		// The second block is shorter than the first and shares no prefix with it.
		claudeStreamFrame("s10", `{"type":"content_block_delta","index":3,"delta":{"type":"text_delta","text":" Done."}}`),
		`{"type":"assistant","uuid":"a4","message":{"id":"msg_b","content":[{"type":"text","text":" Done."}]}}`,
		claudeStreamFrame("s11", `{"type":"content_block_stop","index":3}`),
		claudeStreamFrame("s12", `{"type":"message_stop"}`),
		claudeResultFrame(),
	)
	events, err := parseWithEvents(t, nil, stream, parseClaude)
	if err != nil {
		t.Fatalf("a reply with interleaved thinking failed the step: %v", err)
	}
	if got, want := claudeVisibleText(events), "Checking the files first. Done."; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

// A later block may begin with the whole text of an earlier one. It still
// belongs to its own streamed block and must not be trimmed as a continuation.
func TestClaudeLaterBlockSharingAnEarlierPrefixIsKeptWhole(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_c"}}`),
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
		claudeStreamFrame("s3", `{"type":"content_block_stop","index":0}`),
		claudeStreamFrame("s4", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"OK."}}`),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_c","content":[{"type":"text","text":"OK."}]}}`,
		claudeStreamFrame("s5", `{"type":"content_block_delta","index":3,"delta":{"type":"text_delta","text":"OK. Here is the plan."}}`),
		`{"type":"assistant","uuid":"a2","message":{"id":"msg_c","content":[{"type":"text","text":"OK. Here is the plan."}]}}`,
		claudeResultFrame(),
	)
	events, err := parseWithEvents(t, nil, stream, parseClaude)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := claudeVisibleText(events), "OK.OK. Here is the plan."; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

// A stream that stopped early is completed from the frame, wherever the block
// sits in the message.
func TestClaudeCompleteFrameFinishesAPartialStreamAfterThinking(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_d"}}`),
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
		claudeStreamFrame("s3", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hello"}}`),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_d","content":[{"type":"text","text":"hello world"}]}}`,
		claudeResultFrame(),
	)
	events, err := parseWithEvents(t, nil, stream, parseClaude)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := claudeVisibleText(events), "hello world"; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

// A complete frame that contradicts streamed text is never shown as success,
// including when the streamed block is not at the frame's array position.
func TestClaudeCompleteFrameContradictingStreamedTextFails(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_e"}}`),
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
		claudeStreamFrame("s3", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"the answer is 4"}}`),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_e","content":[{"type":"text","text":"corrected: the answer is 5"}]}}`,
		claudeResultFrame(),
	)
	_, err := parseWithEvents(t, nil, stream, parseClaude)
	if contract.FailureKindOf(err) != contract.FailureProtocol {
		t.Fatalf("a contradicted stream was accepted: %v", err)
	}
}

// Without partial messages each block still arrives alone at array position 0.
// Two different blocks of one message are two replies, not a rewritten one.
func TestClaudeUnstreamedBlocksOfOneMessageAreAllKept(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_f","content":[{"type":"text","text":"Reading the report."}]}}`,
		`{"type":"assistant","uuid":"a2","message":{"id":"msg_f","content":[{"type":"thinking","thinking":""}]}}`,
		`{"type":"assistant","uuid":"a3","message":{"id":"msg_f","content":[{"type":"text","text":"Done."}]}}`,
		claudeResultFrame(),
	)
	events, err := parseWithEvents(t, nil, stream, parseClaude)
	if err != nil {
		t.Fatalf("two unstreamed blocks of one message failed the step: %v", err)
	}
	if got, want := claudeVisibleText(events), "Reading the report.\nDone.\n"; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

// The same completed block delivered again under a new envelope adds nothing.
func TestClaudeRedeliveredCompleteFrameAddsNothing(t *testing.T) {
	stream := claudeFrames(
		claudeInitFrame(),
		claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_g"}}`),
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
		claudeStreamFrame("s3", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"final answer"}}`),
		`{"type":"assistant","uuid":"a1","message":{"id":"msg_g","content":[{"type":"text","text":"final answer"}]}}`,
		`{"type":"assistant","uuid":"a2","message":{"id":"msg_g","stop_reason":"end_turn","content":[{"type":"text","text":"final answer"}]}}`,
		claudeResultFrame(),
	)
	events, err := parseWithEvents(t, nil, stream, parseClaude)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := claudeVisibleText(events), "final answer"; got != want {
		t.Fatalf("visible text = %q, want %q", got, want)
	}
}

// claudeAPIFailure renders the two frames Claude Code 2.1.323 ends a turn with
// when its endpoint fails: a synthetic assistant frame carrying the error
// category and HTTP status, then a result frame that reports subtype=success
// with is_error=true. Captured against a local fixture endpoint.
func claudeAPIFailure(category, status, text string) string {
	return claudeFrames(
		claudeInitFrame(),
		`{"type":"assistant","uuid":"e1","is_api_error_message":true,"error":"`+category+`","api_error_status":`+status+`,"message":{"id":"synthetic-1","model":"<synthetic>","content":[{"type":"text","text":"`+text+`"}]}}`,
		`{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","stop_reason":"stop_sequence","api_error_status":`+status+`,"num_turns":1,"result":"`+text+`","session_id":"`+nativeSession+`"}`,
	)
}

func TestClaudeEndpointFailuresAreClassifiedFromStructuredFields(t *testing.T) {
	tests := []struct {
		name     string
		category string
		status   string
		text     string
		want     contract.FailureKind
		reason   string
	}{
		{
			name: "overloaded", category: "server_error", status: "529",
			text: "API Error: 529 fixture upstream failure. This is a server-side issue, usually temporary",
			want: contract.FailureProviderTransient, reason: "status=529",
		},
		{
			name: "gateway origin error", category: "server_error", status: "524",
			text: "API Error: 524 fixture upstream failure",
			want: contract.FailureProviderTransient, reason: "status=524",
		},
		{
			name: "server error with no recognisable wording", category: "server_error", status: "500",
			text: "API Error: 500 upstream said no",
			want: contract.FailureProviderTransient, reason: "status=500",
		},
		{
			name: "rate limit", category: "rate_limit", status: "429",
			text: "API Error: Request rejected (429)",
			want: contract.FailureQuota, reason: "status=429",
		},
		{
			name: "authentication", category: "authentication_failed", status: "401",
			text: "Failed to authenticate. API Error: 401 fixture upstream failure",
			want: contract.FailureAuthentication, reason: "status=401",
		},
		{
			name: "bad request stays unknown", category: "unknown", status: "400",
			text: "API Error: 400 fixture upstream failure",
			want: contract.FailureUnknown, reason: "status=400",
		},
		{
			// A proxy cut the stream while the model was still thinking. The
			// byte and timing counts in the text must not be read as HTTP codes.
			name: "truncated stream", category: "unknown", status: "null",
			text: "API Error: API returned an empty or malformed response (HTTP 200) — check for a proxy or gateway intercepting the request. Response: content-type event-stream, 1403 bytes, request-id absent. This was the non-streaming retry of streaming request, which failed with: stream_truncated, StreamTruncatedError; 6 stream events received, first after 429 ms.",
			want: contract.FailureNetwork, reason: "category=incomplete_response",
		},
		{
			// The frames behind "result=success, category=execution": the endpoint
			// answered 200 with a stream the CLI could not use, as recorded in a
			// managed session transcript.
			name: "malformed stream reported as a server error", category: "server_error", status: "null",
			text: "API Error: The response stream was malformed and no response was produced. Try again.",
			want: contract.FailureProviderTransient, reason: "category=connection",
		},
		{
			name: "category without a status", category: "rate_limit", status: "null",
			text: "API Error: please slow down",
			want: contract.FailureQuota, reason: "category=quota",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseWithEvents(t, nil, claudeAPIFailure(test.category, test.status, test.text), parseClaude)
			if got := contract.FailureKindOf(err); got != test.want {
				t.Fatalf("kind = %q, want %q (%v)", got, test.want, err)
			}
			if !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("reason %q does not name %q", err.Error(), test.reason)
			}
			if strings.Contains(err.Error(), "fixture upstream failure") || strings.Contains(err.Error(), "bytes") {
				t.Fatalf("reason echoes CLI output: %q", err.Error())
			}
		})
	}
}

// claudeToolEvidence parses stream with an adapter that reports every tool and
// returns the terminal failure as the provider would hand it to the workflow.
func claudeToolEvidence(t *testing.T, native []string, stream string) error {
	t.Helper()
	gate := newTestGate(t, testRequest().Tools, discardObserve)
	gate.SetNative(native)
	gate.SetReportsEveryTool(true)
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
	err := parseClaude(strings.NewReader(stream), gate, live)
	if gate.ToolFree() {
		err = contract.ToolFreeFailure(err)
	}
	return err
}

func TestClaudeFailureBeforeAnyToolIsProvenToolFree(t *testing.T) {
	failure := `{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":529,"result":"API Error: 529","session_id":"` + nativeSession + `"}`
	thinking := claudeStreamFrame("s1", `{"type":"message_start","message":{"id":"msg_t"}}`) + "\n" +
		claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`) + "\n" +
		claudeStreamFrame("s3", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"considering"}}`)
	tests := []struct {
		name   string
		native []string
		frames []string
		want   bool
	}{
		{name: "only thinking before the failure", frames: []string{thinking}, want: true},
		{name: "text but no tool", frames: []string{`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"partial answer"}]}}`}, want: true},
		{
			name: "a native tool ran", native: []string{"Read"},
			frames: []string{
				`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"tool_1","name":"Read","input":{"file_path":"/workspace/a"}}]}}`,
				`{"type":"user","message":{"id":"m2","content":[{"type":"tool_result","tool_use_id":"tool_1","content":"ok"}]}}`,
			},
		},
		{
			name:   "a tool request was only streamed",
			frames: []string{claudeStreamFrame("s9", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tool_2","name":"Bash","input":{}}}`)},
		},
		{
			name:   "a host tool result arrived",
			frames: []string{`{"type":"user","message":{"id":"m3","content":[{"type":"tool_result","tool_use_id":"host_1","content":"done"}]}}`},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stream := claudeFrames(append(append([]string{claudeInitFrame()}, test.frames...), failure)...)
			err := claudeToolEvidence(t, test.native, stream)
			if contract.FailureKindOf(err) != contract.FailureProviderTransient {
				t.Fatalf("unexpected failure: %v", err)
			}
			if got := contract.ToolFree(err); got != test.want {
				t.Fatalf("ToolFree = %v, want %v", got, test.want)
			}
		})
	}
}

func TestToolFreeNeedsProofOnEveryLeaf(t *testing.T) {
	proven := &contract.Failure{Kind: contract.FailureNetwork, Reason: "endpoint failed", ToolFree: true}
	unproven := &contract.Failure{Kind: contract.FailureNetwork, Reason: "endpoint failed"}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil},
		{name: "proven failure", err: proven, want: true},
		{name: "wrapped proven failure", err: fmt.Errorf("step: %w", proven), want: true},
		{name: "unproven failure", err: unproven},
		{name: "proven next to a cancellation", err: errors.Join(context.Canceled, proven)},
		{name: "proven next to an unverified process", err: errors.Join(contract.NewFailure(contract.FailureProcessUncertain, "group survived"), proven)},
		{name: "proven next to an untyped error", err: errors.Join(proven, errors.New("stdio closed"))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := contract.ToolFree(test.err); got != test.want {
				t.Fatalf("ToolFree = %v, want %v", got, test.want)
			}
		})
	}
	// A failure inferred from stdio rather than reported by the CLI is never
	// upgraded, whatever the adapter saw.
	inferred := contract.NewFailure(contract.FailureNetwork, "output could not be read")
	if contract.ToolFree(contract.ToolFreeFailure(inferred)) {
		t.Fatal("an unconfirmed failure was marked tool-free")
	}
}

func TestClaudeAssistantThinkingWithoutStreamAndNamelessDedup(t *testing.T) {
	collectThinking := func(events []capturedEvent) string {
		var out strings.Builder
		for _, ev := range events {
			if ev.kind == "thinking" {
				out.WriteString(ev.data["text"].(string))
			}
		}
		return out.String()
	}

	t.Run("standalone complete assistant thinking frame", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"assistant","uuid":"a1","message":{"id":"msg_only","content":[{"type":"thinking","thinking":"standalone thought"},{"type":"text","text":"visible reply"}]}}`,
			claudeResultFrame(),
		)
		events, err := parseWithEvents(t, nil, stream, parseClaude)
		if err != nil {
			t.Fatal(err)
		}
		if got := collectThinking(events); got != "standalone thought" {
			t.Fatalf("thinking = %q, want %q", got, "standalone thought")
		}
		if got := claudeVisibleText(events); got != "visible reply\n" {
			t.Fatalf("visible text = %q, want %q", got, "visible reply\n")
		}
	})

	t.Run("omitted message_start id deduplicates streamed and complete thinking across turns", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			// First message omits message.id on message_start.
			claudeStreamFrame("s1", `{"type":"message_start","message":{}}`),
			claudeStreamFrame("s2", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
			claudeStreamFrame("s3", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"first "}}`),
			claudeStreamFrame("s4", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"thought"}}`),
			`{"type":"assistant","uuid":"a1","message":{"id":"msg_1","content":[{"type":"thinking","thinking":"first thought"}]}}`,
			claudeStreamFrame("s5", `{"type":"content_block_stop","index":0}`),
			claudeStreamFrame("s6", `{"type":"message_stop"}`),
			// Second message also omits message.id on message_start.
			claudeStreamFrame("s7", `{"type":"message_start","message":{}}`),
			claudeStreamFrame("s8", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
			claudeStreamFrame("s9", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"|second thought"}}`),
			`{"type":"assistant","uuid":"a2","message":{"id":"msg_2","content":[{"type":"thinking","thinking":"|second thought"}]}}`,
			claudeStreamFrame("s10", `{"type":"content_block_stop","index":0}`),
			`{"type":"assistant","uuid":"a3","message":{"id":"msg_2","content":[{"type":"text","text":"final answer"}]}}`,
			claudeStreamFrame("s13", `{"type":"message_stop"}`),
			claudeResultFrame(),
		)
		events, err := parseWithEvents(t, nil, stream, parseClaude)
		if err != nil {
			t.Fatal(err)
		}
		if got := collectThinking(events); got != "first thought|second thought" {
			t.Fatalf("thinking duplicated or lost = %q, want %q", got, "first thought|second thought")
		}
		if got := claudeVisibleText(events); got != "final answer\n" {
			t.Fatalf("visible text = %q, want %q", got, "final answer\n")
		}
	})
}

func TestBridgeEmitsThinkingStrictlyBeforeHostMCPToolStarted(t *testing.T) {
	var order []string
	gate, err := bridge.New(t.Context(), []contract.Tool{{Name: "read_file", Schema: map[string]any{"type": "object"}}}, func(context.Context, string, json.RawMessage) (string, error) {
		return `{"content":"ok"}`, nil
	}, func(kind string, _ map[string]any) error {
		if kind == "thinking" || kind == "tool_started" || kind == "tool_finished" {
			order = append(order, kind)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()

	if err := gate.Emit("thinking", map[string]any{"block_id": "b1", "text": "inspect file first"}); err != nil {
		t.Fatal(err)
	}
	reqBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"a.go"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gate.URL(), strings.NewReader(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+gate.Token())
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bridge status = %d", resp.StatusCode)
	}
	want := "thinking,tool_started,tool_finished"
	if strings.Join(order, ",") != want {
		t.Fatalf("bridge event order = %v, want %s", order, want)
	}
}

func TestClaudeToolProgressFramesAreAcceptedForAllowedCallsAndRejectedOtherwise(t *testing.T) {
	t.Run("accepts tool_progress and tool_use_summary for active native Bash", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"toolu_bash_1","name":"Bash","input":{"command":"npm test"}}]}}`,
			`{"type":"tool_progress","tool_use_id":"toolu_bash_1","tool_name":"Bash","elapsed_time_seconds":15.2,"session_id":"`+nativeSession+`"}`,
			`{"type":"tool_use_summary","summary":"ran tests","preceding_tool_use_ids":["toolu_bash_1"],"session_id":"`+nativeSession+`"}`,
			`{"type":"user","message":{"id":"m2","content":[{"type":"tool_result","tool_use_id":"toolu_bash_1","content":"ok"}]}}`,
			`{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"all green"}]}}`,
			claudeResultFrame(),
		)
		events, err := parseWithEvents(t, []string{"Bash"}, stream, parseClaude)
		if err != nil {
			t.Fatalf("tool_progress killed valid Bash run: %v", err)
		}
		foundProgress := false
		for _, ev := range events {
			if ev.kind == "native_notice" && ev.data["kind"] == "tool_progress" {
				foundProgress = true
			}
		}
		if !foundProgress {
			t.Fatalf("expected tool_progress notice in events: %+v", events)
		}
	})

	t.Run("rejects tool_progress for unapproved tool", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"tool_progress","tool_use_id":"toolu_rogue","tool_name":"WebFetch","elapsed_time_seconds":5,"session_id":"`+nativeSession+`"}`,
			claudeResultFrame(),
		)
		_, err := parseWithEvents(t, []string{"Read"}, stream, parseClaude)
		if err == nil || contract.FailureKindOf(err) != contract.FailureProtocol {
			t.Fatalf("expected protocol failure for unapproved tool_progress, got: %v", err)
		}
	})

	t.Run("accepts PreToolUse hook tool_progress when control channel is active", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"tool_progress","tool_use_id":"toolu_hook_1","tool_name":"PreToolUse","elapsed_time_seconds":30.1,"session_id":"`+nativeSession+`"}`,
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"done"}]}}`,
			claudeResultFrame(),
		)
		gate := newTestGate(t, testRequest().Tools, discardObserve)
		gate.SetNative([]string{"Read"})
		live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
		_, wPipe := io.Pipe()
		control := newClaudeControl(wPipe, gate, live, nil, nil, "", "")
		if err := parseClaudeWithControl(strings.NewReader(stream), gate, live, control); err != nil {
			t.Fatalf("PreToolUse hook tool_progress failed under active control channel: %v", err)
		}
		// Without a control channel, PreToolUse must still fail closed.
		if _, err := parseWithEvents(t, []string{"Read"}, stream, parseClaude); err == nil || contract.FailureKindOf(err) != contract.FailureProtocol {
			t.Fatalf("expected PreToolUse without control channel to fail closed, got: %v", err)
		}
		// Unapproved real tools must still fail closed even when control channel is active.
		rogueStream := claudeFrames(
			claudeInitFrame(),
			`{"type":"tool_progress","tool_use_id":"toolu_rogue","tool_name":"WebFetch","elapsed_time_seconds":5,"session_id":"`+nativeSession+`"}`,
			claudeResultFrame(),
		)
		gate2 := newTestGate(t, testRequest().Tools, discardObserve)
		gate2.SetNative([]string{"Read"})
		live2 := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
		_, wPipe2 := io.Pipe()
		control2 := newClaudeControl(wPipe2, gate2, live2, nil, nil, "", "")
		if err := parseClaudeWithControl(strings.NewReader(rogueStream), gate2, live2, control2); err == nil || contract.FailureKindOf(err) != contract.FailureProtocol {
			t.Fatalf("expected WebFetch tool_progress to fail closed under control channel, got: %v", err)
		}
	})
}

func almostEqualCost(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func parseUsage(t *testing.T, stream string) (map[string]any, error) {
	t.Helper()
	var captured map[string]any
	gate := newTestGate(t, testRequest().Tools, func(kind string, data map[string]any) error {
		if kind == "usage" {
			captured = data
		}
		return nil
	})
	live := bridge.NewLiveness(t.Context(), func() {}, discardObserve, 0, 0, "stop")
	err := parseClaude(strings.NewReader(stream), gate, live)
	if emitErr := gate.EmitUsage(); emitErr != nil {
		t.Fatal(emitErr)
	}
	return captured, err
}

func TestClaudeResultUsesPerInvocationModelUsageCost(t *testing.T) {
	t.Run("resumed result sums model_usage_since_last_result instead of cumulative total_cost_usd", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"resumed reply"}]}}`,
			`{"type":"result","subtype":"success","is_error":false,"session_id":"`+nativeSession+`","total_cost_usd":0.036,"model_usage_since_last_result":{"claude-sonnet-4-6":{"costUSD":0.009},"claude-haiku-4-5":{"costUSD":0.003}},"usage":{"input_tokens":120,"output_tokens":40}}`,
		)
		usage, err := parseUsage(t, stream)
		if err != nil {
			t.Fatalf("parseClaude failed: %v", err)
		}
		got, ok := usage["reported_cost_usd"].(float64)
		if !ok || usage["cost_known"] != true || !almostEqualCost(got, 0.012) {
			t.Fatalf("reported_cost_usd = %v (cost_known=%v), want 0.012 (not cumulative 0.036)", usage["reported_cost_usd"], usage["cost_known"])
		}
	})

	t.Run("explicit zero costUSD in model_usage_since_last_result overrides cumulative total_cost_usd", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"ok"}]}}`,
			`{"type":"result","subtype":"success","is_error":false,"session_id":"`+nativeSession+`","total_cost_usd":0.05,"model_usage_since_last_result":{"cocogem-fixture":{"costUSD":0}},"usage":{"input_tokens":10,"output_tokens":5}}`,
		)
		usage, err := parseUsage(t, stream)
		if err != nil {
			t.Fatalf("parseClaude failed: %v", err)
		}
		got, ok := usage["reported_cost_usd"].(float64)
		if !ok || usage["cost_known"] != true || !almostEqualCost(got, 0) {
			t.Fatalf("reported_cost_usd = %v (cost_known=%v), want 0", usage["reported_cost_usd"], usage["cost_known"])
		}
	})

	t.Run("falls back to total_cost_usd when model_usage_since_last_result is absent or lacks costUSD", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			extra string
		}{
			{"absent", ""},
			{"empty map", `,"model_usage_since_last_result":{}`},
			{"missing costUSD", `,"model_usage_since_last_result":{"claude-sonnet-4-6":{"inputTokens":100}}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				stream := claudeFrames(
					claudeInitFrame(),
					`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"ok"}]}}`,
					`{"type":"result","subtype":"success","is_error":false,"session_id":"`+nativeSession+`","total_cost_usd":0.0145`+tc.extra+`,"usage":{"input_tokens":100,"output_tokens":20}}`,
				)
				usage, err := parseUsage(t, stream)
				if err != nil {
					t.Fatalf("parseClaude failed: %v", err)
				}
				got, ok := usage["reported_cost_usd"].(float64)
				if !ok || !almostEqualCost(got, 0.0145) {
					t.Fatalf("reported_cost_usd = %v, want 0.0145", usage["reported_cost_usd"])
				}
			})
		}
	})

	t.Run("error frame also prefers model_usage_since_last_result", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"error","error":"rate_limit","result":"limit","total_cost_usd":0.09,"model_usage_since_last_result":{"claude-sonnet-4-6":{"costUSD":0.03}},"usage":{"input_tokens":50,"output_tokens":10}}`,
		)
		usage, err := parseUsage(t, stream)
		if err == nil {
			t.Fatal("expected error from error frame")
		}
		got, ok := usage["reported_cost_usd"].(float64)
		if !ok || !almostEqualCost(got, 0.03) {
			t.Fatalf("error frame reported_cost_usd = %v, want 0.03 (not cumulative 0.09)", usage["reported_cost_usd"])
		}
	})

	t.Run("rejects negative costUSD inside model_usage_since_last_result even if total sum is positive", func(t *testing.T) {
		stream := claudeFrames(
			claudeInitFrame(),
			`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"ok"}]}}`,
			`{"type":"result","subtype":"success","is_error":false,"session_id":"`+nativeSession+`","total_cost_usd":0.05,"model_usage_since_last_result":{"good":{"costUSD":0.05},"bad":{"costUSD":-0.01}},"usage":{"input_tokens":10,"output_tokens":5}}`,
		)
		_, err := parseUsage(t, stream)
		if contract.FailureKindOf(err) != contract.FailureProtocol {
			t.Fatalf("expected protocol failure for negative model costUSD, got: %v", err)
		}
	})
}

func TestClaudeToolDenialMatchesClaude21352RefusalsAndFailsClosed(t *testing.T) {
	sendMessageRefusal := "<tool_use_error>Error: No such tool available: SendMessage. SendMessage is not among the tools available here. An agent cannot be continued from this context. To message another session, use your host application's own messaging tool if it provides one; otherwise that is not possible from here.</tool_use_error>"
	getTaskRefusal := "<tool_use_error>Error: No such tool available: GetTask. GetTask is not a tool you can call. A background command's or task's result reaches you by itself when it finishes, unless the message that started it said otherwise, so you don't need to check on it. Nothing ran for this call.</tool_use_error>"

	acceptCases := []struct {
		name string
		tool string
		text string
	}{
		{"SendMessage 2.1.352 refusal", "SendMessage", sendMessageRefusal},
		{"GetTask 2.1.352 refusal", "GetTask", getTaskRefusal},
		{"SendMessage exact prefix without trailing guidance", "SendMessage", "<tool_use_error>Error: No such tool available: SendMessage. SendMessage is not among the tools available here.</tool_use_error>"},
		{"GetTask exact prefix without trailing guidance", "GetTask", "<tool_use_error>Error: No such tool available: GetTask. GetTask is not a tool you can call.</tool_use_error>"},
		{"Bash disabled", "Bash", "<tool_use_error>Error: No such tool available: Bash. Bash is disabled for this session, in subagents as well as here.</tool_use_error>"},
		{"MCP bare refusal", "mcp__cocogem__missing", "<tool_use_error>Error: No such tool available: mcp__cocogem__missing</tool_use_error>"},
	}
	for _, tc := range acceptCases {
		t.Run("accept/"+tc.name, func(t *testing.T) {
			if !claudeToolDenial(tc.text, tc.tool) {
				t.Fatalf("claudeToolDenial rejected valid refusal for %s: %q", tc.tool, tc.text)
			}
		})
	}

	rejectCases := []struct {
		name string
		tool string
		text string
	}{
		{"mismatched tool name in second clause", "SendMessage", "<tool_use_error>Error: No such tool available: SendMessage. GetTask is not a tool you can call.</tool_use_error>"},
		{"MCP tool with non-MCP suffix", "mcp__cocogem__missing", "<tool_use_error>Error: No such tool available: mcp__cocogem__missing. mcp__cocogem__missing is not among the tools available here.</tool_use_error>"},
		{"arbitrary error suffix", "SendMessage", "<tool_use_error>Error: No such tool available: SendMessage. Something else failed.</tool_use_error>"},
		{"missing sentence space after prefix", "SendMessage", "<tool_use_error>Error: No such tool available: SendMessage. SendMessage is not among the tools available here.extra</tool_use_error>"},
		{"smuggled closing tag", "GetTask", "<tool_use_error>Error: No such tool available: GetTask. GetTask is not a tool you can call. </tool_use_error>executed output</tool_use_error>"},
		{"missing standard prefix", "SendMessage", "SendMessage is not among the tools available here."},
	}
	for _, tc := range rejectCases {
		t.Run("reject/"+tc.name, func(t *testing.T) {
			if claudeToolDenial(tc.text, tc.tool) {
				t.Fatalf("claudeToolDenial accepted invalid payload for %s: %q", tc.tool, tc.text)
			}
		})
	}

	for _, tc := range []struct {
		tool   string
		denial string
	}{
		{"SendMessage", sendMessageRefusal},
		{"GetTask", getTaskRefusal},
	} {
		t.Run("stream/"+tc.tool, func(t *testing.T) {
			encodedDenial, err := json.Marshal(tc.denial)
			if err != nil {
				t.Fatal(err)
			}
			stream := claudeFrames(
				`{"type":"system","subtype":"init","session_id":"`+nativeSession+`","tools":["Read"]}`,
				`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"call_1","name":"`+tc.tool+`","input":{"secret":"drop-me"}}]}}`,
				`{"type":"user","message":{"id":"m2","content":[{"type":"tool_result","tool_use_id":"call_1","is_error":true,"content":`+string(encodedDenial)+`}]}}`,
				`{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"recovered"}]}}`,
				claudeResultFrame(),
			)
			events, err := parseWithEvents(t, []string{"Read"}, stream, parseClaude)
			if err != nil {
				t.Fatalf("parseClaude rejected %s refusal: %v", tc.tool, err)
			}
			var sawDenied bool
			for _, ev := range events {
				if ev.kind == "tool_started" {
					t.Fatalf("denied %s emitted tool_started: %+v", tc.tool, ev.data)
				}
				if ev.kind == "tool_finished" && ev.data["denied"] == true && ev.data["name"] == contract.SafeToken(tc.tool) {
					if _, hasInput := ev.data["input"]; hasInput {
						t.Fatalf("denied event leaked input: %+v", ev.data)
					}
					sawDenied = true
				}
			}
			if !sawDenied {
				t.Fatalf("missing denied tool_finished event for %s: %+v", tc.tool, events)
			}
		})
	}
}
