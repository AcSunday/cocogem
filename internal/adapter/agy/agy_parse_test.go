package agy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func TestParseAgyPerStepUsageSummingAndAbort(t *testing.T) {
	t.Run("2-step turn aborted before result sums distinct steps and deduplicates duplicate step_index", func(t *testing.T) {
		var usageSeen map[string]any
		gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
			return "{}", nil
		}, func(kind string, data map[string]any) error {
			if kind == "usage" {
				usageSeen = data
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")

		stream := strings.Join([]string{
			`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
			`{"event":"step_update","step_update":{"step_index":1,"state":"ACTIVE","step_type":"agent_response","usage":{"input_tokens":100,"output_tokens":15,"cache_read_tokens":20}}}`,
			`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":100,"output_tokens":40,"cache_read_tokens":20}}}`,
			`{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"agent_response","text_delta":"partial","usage":{"input_tokens":80,"output_tokens":25,"cache_read_tokens":120}}}`,
		}, "\n") + "\n"

		parseErr := parseAgy(strings.NewReader(stream), gate, live)
		if parseErr == nil {
			t.Fatal("expected protocol error when stream aborts before result")
		}
		if err := gate.EmitUsage(); err != nil {
			t.Fatal(err)
		}
		if usageSeen["known"] != true ||
			usageSeen["input_tokens"] != 180 ||
			usageSeen["output_tokens"] != 65 ||
			usageSeen["cache_read_tokens"] != 140 {
			t.Fatalf("aborted 2-step usage = %+v, want known=true input=180 output=65 cache_read=140", usageSeen)
		}
	})

	t.Run("resumed turn uses step_update usage instead of cumulative result.usage", func(t *testing.T) {
		var usageSeen map[string]any
		gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
			return "{}", nil
		}, func(kind string, data map[string]any) error {
			if kind == "usage" {
				usageSeen = data
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		gate.SetSession("resume", "11111111-1111-4111-8111-111111111111", true)
		live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")

		stream := strings.Join([]string{
			`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
			`{"event":"step_update","step_update":{"step_index":5,"state":"DONE","step_type":"agent_response","text_delta":"resumed ok","usage":{"input_tokens":50,"output_tokens":30,"cache_read_tokens":150}}}`,
			`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"resumed ok","usage":{"input_tokens":290,"output_tokens":140,"cache_read_tokens":430}}}`,
		}, "\n") + "\n"

		if err := parseAgy(strings.NewReader(stream), gate, live); err != nil {
			t.Fatalf("parseAgy error: %v", err)
		}
		if err := gate.EmitUsage(); err != nil {
			t.Fatal(err)
		}
		if usageSeen["known"] != true ||
			usageSeen["input_tokens"] != 50 ||
			usageSeen["output_tokens"] != 30 ||
			usageSeen["cache_read_tokens"] != 150 {
			t.Fatalf("resumed turn usage = %+v, want known=true input=50 output=30 cache_read=150", usageSeen)
		}
	})

	t.Run("resumed turn without step_update usage does not record cumulative result.usage", func(t *testing.T) {
		var usageSeen map[string]any
		gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
			return "{}", nil
		}, func(kind string, data map[string]any) error {
			if kind == "usage" {
				usageSeen = data
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		gate.SetSession("resume", "11111111-1111-4111-8111-111111111111", true)
		live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")

		stream := strings.Join([]string{
			`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
			`{"event":"step_update","step_update":{"step_index":5,"state":"DONE","step_type":"agent_response","text_delta":"resumed ok"}}`,
			`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"resumed ok","usage":{"input_tokens":290,"output_tokens":140,"cache_read_tokens":430}}}`,
		}, "\n") + "\n"

		if err := parseAgy(strings.NewReader(stream), gate, live); err != nil {
			t.Fatalf("parseAgy error: %v", err)
		}
		if err := gate.EmitUsage(); err != nil {
			t.Fatal(err)
		}
		if usageSeen["known"] != false || usageSeen["input_tokens"] != 0 || usageSeen["output_tokens"] != 0 {
			t.Fatalf("resumed turn without step usage recorded %+v, want known=false 0/0", usageSeen)
		}
	})

	t.Run("negative and overflowing step token counts fail protocol", func(t *testing.T) {
		cases := []struct {
			name   string
			stream string
		}{
			{
				name: "negative input",
				stream: strings.Join([]string{
					`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
					`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":-1,"output_tokens":5}}}`,
					`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"ok"}}`,
				}, "\n") + "\n",
			},
			{
				name: "overflow sum across steps",
				stream: strings.Join([]string{
					`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
					fmt.Sprintf(`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":%d,"output_tokens":1}}}`, math.MaxInt),
					`{"event":"step_update","step_update":{"step_index":2,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":1,"output_tokens":1}}}`,
					`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"ok"}}`,
				}, "\n") + "\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
					return "{}", nil
				}, func(string, map[string]any) error { return nil })
				if err != nil {
					t.Fatal(err)
				}
				defer gate.Close()
				live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")
				err = parseAgy(strings.NewReader(tc.stream), gate, live)
				var failure *contract.Failure
				if !errors.As(err, &failure) || failure.Kind != contract.FailureProtocol || !strings.Contains(failure.Reason, "invalid token usage") {
					t.Fatalf("got err=%v, want FailureProtocol with invalid token usage", err)
				}
			})
		}
	})
}

func TestParseAgyPreInitResultFailureAndFailedResumeOrdering(t *testing.T) {
	t.Run("pre-init error result with empty conversation_id classifies actual error without native_session", func(t *testing.T) {
		var sawSession bool
		gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
			return "{}", nil
		}, func(kind string, _ map[string]any) error {
			if kind == "native_session" {
				sawSession = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")

		stream := `{"event":"result","result":{"conversation_id":"","status":"ERROR","error":"unauthenticated: invalid API key"}}` + "\n"
		err = parseAgy(strings.NewReader(stream), gate, live)
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.FailureAuthentication || !failure.IsConfirmed() {
			t.Errorf("pre-init error result = %v, want confirmed FailureAuthentication", err)
		}
		if sawSession {
			t.Error("pre-init error result must not emit native_session")
		}
	})

	t.Run("pre-init failed resume with UUID conversation_id does not emit native_session and uses finished_reason", func(t *testing.T) {
		var sawSession bool
		gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
			return "{}", nil
		}, func(kind string, _ map[string]any) error {
			if kind == "native_session" {
				sawSession = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		gate.SetSession("resume", "11111111-1111-4111-8111-111111111111", true)
		live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")

		stream := `{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"ERROR","finished_reason":"RATE_LIMIT_EXCEEDED","error":""}}` + "\n"
		err = parseAgy(strings.NewReader(stream), gate, live)
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.FailureQuota || !failure.IsConfirmed() {
			t.Errorf("pre-init failed resume result = %v, want confirmed FailureQuota", err)
		}
		if sawSession {
			t.Error("failed resume result before init must not emit native_session")
		}
	})
}

func TestAgyStartupFailureShortErrorAndNonZeroOutput(t *testing.T) {
	protoErr := contract.NewFailure(contract.FailureProtocol, "native CLI ended without a confirmed terminal result")

	t.Run("parses short_error when message is absent", func(t *testing.T) {
		err := agyStartupFailure(protoErr, `AGY_ERROR: {"short_error":"rate limit exceeded"}`, 0)
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.FailureQuota || !failure.IsConfirmed() {
			t.Fatalf("short_error AGY_ERROR = %v, want confirmed FailureQuota", err)
		}
	})

	t.Run("classifies AGY_ERROR even when outputBytes > 0 if parseErr is unconfirmed", func(t *testing.T) {
		err := agyStartupFailure(protoErr, `AGY_ERROR: {"status":"RESOURCE_EXHAUSTED","error_code":429,"short_error":"quota reached"}`, 256)
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.FailureQuota || !failure.IsConfirmed() {
			t.Fatalf("non-zero stdout AGY_ERROR = %v, want confirmed FailureQuota", err)
		}
	})

	t.Run("does not overwrite already-confirmed parseErr", func(t *testing.T) {
		confirmedErr := contract.ConfirmedFailure(contract.FailureContextOverflow, "already confirmed overflow")
		err := agyStartupFailure(confirmedErr, `AGY_ERROR: {"status":"RESOURCE_EXHAUSTED","error_code":429,"short_error":"quota reached"}`, 256)
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.FailureContextOverflow {
			t.Fatalf("confirmed parseErr was overwritten: got %v, want FailureContextOverflow", err)
		}
	})
}

func TestParseAgyErrorMessageStepDoesNotResetLiveness(t *testing.T) {
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(string, map[string]any) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()

	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	now := t0
	live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")
	live.SetClock(func() time.Time { return now })

	pr := &clockSteppingReader{
		lines: []string{
			`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}` + "\n",
			`{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"error_message"}}` + "\n",
		},
		onLine: func(idx int) {
			if idx == 1 {
				now = t0.Add(30 * time.Second)
			}
		},
	}

	_ = parseAgy(pr, gate, live)
	firstSeen, lastProgress, lastType := live.State()
	if !firstSeen {
		t.Fatal("expected init to mark firstSeen=true")
	}
	if !lastProgress.Equal(t0) {
		t.Fatalf("error_message step_update reset lastProgress: got %v, want %v (t0)", lastProgress, t0)
	}
	if lastType != "error_message" {
		t.Fatalf("lastType = %q, want %q", lastType, "error_message")
	}
}

func TestParseAgyAlignsStepCallIDAndDeduplicatesActiveFrames(t *testing.T) {
	var startedID, finishedID string
	var thinkingCount int
	gate, err := bridge.New(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(kind string, data map[string]any) error {
		switch kind {
		case "tool_started":
			startedID, _ = data["tool_call_id"].(string)
		case "tool_finished":
			finishedID, _ = data["tool_call_id"].(string)
		case "thinking":
			thinkingCount++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()

	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	now := t0
	live := bridge.NewLiveness(t.Context(), func() {}, func(string, map[string]any) error { return nil }, 0, 0, "")
	live.SetClock(func() time.Time { return now })
	gate.SetLiveness(live)

	stepCalls := newAgyStepCalls()
	stepCalls.bind(3, bridge.NativeToolID("agy", "call-abc"))

	pr := &clockSteppingReader{
		lines: []string{
			`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}` + "\n",
			`{"event":"step_update","step_update":{"step_index":2,"state":"ACTIVE","step_type":"PLANNER_RESPONSE","thought":"checking"}}` + "\n",
			`{"event":"step_update","step_update":{"step_index":3,"state":"ACTIVE","step_type":"TOOL","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"sleep 60"}}}}` + "\n",
			// Exact duplicate ACTIVE frame 30s later must not advance lastProgress.
			`{"event":"step_update","step_update":{"step_index":3,"state":"ACTIVE","step_type":"TOOL","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"sleep 60"}}}}` + "\n",
		},
		onLine: func(idx int) {
			if idx == 3 {
				now = t0.Add(30 * time.Second)
			}
		},
	}

	_ = parseAgyWithCalls(pr, gate, live, stepCalls)
	if startedID != "agy:call-abc" {
		t.Fatalf("tool_started call_id = %q, want %q", startedID, "agy:call-abc")
	}
	if thinkingCount != 1 {
		t.Fatalf("uppercase PLANNER_RESPONSE thinkingCount = %d, want 1", thinkingCount)
	}
	_, lastProgress, _ := live.State()
	if !lastProgress.Equal(t0) {
		t.Fatalf("duplicate ACTIVE tool frame advanced lastProgress: got %v, want %v", lastProgress, t0)
	}

	// Terminal tool frame uses the exact same aligned call ID.
	streamDone := strings.Join([]string{
		`{"event":"init","conversation_id":"11111111-1111-4111-8111-111111111111","init":{}}`,
		`{"event":"step_update","step_update":{"step_index":3,"state":"DONE","step_type":"tool","tool_name":"run_command","tool_info":{"name":"run_command","parameters":{"CommandLine":"echo ok"},"output":"ok"}}}`,
		`{"event":"result","result":{"conversation_id":"11111111-1111-4111-8111-111111111111","status":"SUCCESS","response":"done"}}`,
	}, "\n") + "\n"
	if err := parseAgyWithCalls(strings.NewReader(streamDone), gate, live, stepCalls); err != nil {
		t.Fatalf("parseAgyWithCalls error: %v", err)
	}
	if finishedID != "agy:call-abc" {
		t.Fatalf("tool_finished call_id = %q, want %q", finishedID, "agy:call-abc")
	}
}

type clockSteppingReader struct {
	lines  []string
	idx    int
	onLine func(idx int)
}

func (r *clockSteppingReader) Read(p []byte) (int, error) {
	if r.idx >= len(r.lines) {
		return 0, io.EOF
	}
	if r.onLine != nil {
		r.onLine(r.idx)
	}
	n := copy(p, r.lines[r.idx])
	r.idx++
	return n, nil
}
