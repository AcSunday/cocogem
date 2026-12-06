package opencode

import (
	"context"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOpenCodeMCPReadiness(t *testing.T) {
	for _, test := range []struct {
		name, body string
		kind       contract.FailureKind
	}{
		{"connected", `{"data":[{"name":"cocogem","status":{"status":"connected"}}]}`, ""},
		{"foreign server", `{"data":[{"name":"other","status":{"status":"connected"}}]}`, contract.FailureProtocol},
		{"failed connection", `{"data":[{"name":"cocogem","status":{"status":"failed"}}]}`, contract.FailureToolUnavailable},
		{"malformed", `invalid`, contract.FailureProtocol},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, password, ok := r.BasicAuth()
				if !ok || user != "opencode" || password != "synthetic" || r.URL.Query().Get("location[directory]") != "/public fixture" {
					t.Error("private server discovery lost its scope or authentication")
				}
				fmt.Fprint(w, test.body)
			}))
			defer server.Close()
			err := waitOpenCodeMCP(t.Context(), server.Client(), server.URL, "/public fixture", "synthetic")
			if contract.FailureKindOf(err) != test.kind || test.kind == "" && err != nil {
				t.Fatalf("err=%v want=%v", err, test.kind)
			}
		})
	}
}

func TestOpenCodeMCPReadinessCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"data":[]}`) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := waitOpenCodeMCP(ctx, server.Client(), server.URL, "/public", "synthetic")
	if contract.FailureKindOf(err) != contract.FailureToolUnavailable {
		t.Fatal(err)
	}
}

func TestOpenCodeModelReadinessWaitsForAsyncCatalog(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "opencode" || password != "synthetic" || r.URL.Query().Get("location[directory]") != "/public fixture" {
			t.Error("private server model readiness lost its scope or authentication")
		}
		calls++
		if calls < 3 {
			fmt.Fprint(w, `{"data":[{"providerID":"opencode","id":"big-pickle"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"providerID":"opencode","id":"big-pickle"},{"providerID":"custom","id":"model-v2"}]}`)
	}))
	defer server.Close()
	if err := waitOpenCodeModel(t.Context(), server.Client(), server.URL, "/public fixture", "synthetic", "custom/model-v2#high"); err != nil {
		t.Fatalf("waitOpenCodeModel failed: %v", err)
	}
	if calls < 3 {
		t.Fatalf("expected polling until model appears, got %d calls", calls)
	}
}

func TestOpenCodeModelReadinessTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[]}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer cancel()
	err := waitOpenCodeModel(ctx, server.Client(), server.URL, "/public", "synthetic", "custom/missing")
	if contract.FailureKindOf(err) != contract.FailureModelUnavailable {
		t.Fatalf("err=%v want=%v", err, contract.FailureModelUnavailable)
	}
}

func TestWaitOpenCodeCatalogReadyStopsOnModelUpdated(t *testing.T) {
	triggered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/event":
			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			fmt.Fprint(w, "data: {\"type\":\"server.connected\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-triggered:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, "data: {\"type\":\"provider.updated\"}\n\ndata: {\"type\":\"model.updated\"}\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case "/api/model/default":
			select {
			case triggered <- struct{}{}:
			default:
			}
			fmt.Fprint(w, `{"data":null}`)
		}
	}))
	defer server.Close()
	start := time.Now()
	waitOpenCodeCatalogReady(t.Context(), server.Client(), server.URL, "?location[directory]=%2Ftmp", "synthetic")
	if time.Since(start) > 2*time.Second {
		t.Fatalf("waitOpenCodeCatalogReady took too long: %v", time.Since(start))
	}
}
