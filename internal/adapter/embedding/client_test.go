package embedding

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

func TestEmbedBatchingRedactionAndFailOpen(t *testing.T) {
	var seenBatches int
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenBatches++
		raw, _ := io.ReadAll(r.Body)
		seenBody += string(raw)
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.Unmarshal(raw, &req)
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(req.Input))
		for i := range req.Input {
			data[i] = item{Index: i, Embedding: []float32{0.5, 0.5, 0.5}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	c := New()
	cfg := domlearn.EmbeddingConfig{Enabled: true, Endpoint: srv.URL, Model: "bge-m3"}
	texts := make([]string, 70)
	for i := range texts {
		texts[i] = "sample text"
	}
	texts[0] = "secret sk-proj-abcdefghijklmnopqrstuvwxyz123456"
	vecs, err := c.Embed(t.Context(), cfg, texts)
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 70 || seenBatches != 2 {
		t.Fatalf("expected 70 vectors across 2 batches, got %d vectors / %d batches", len(vecs), seenBatches)
	}
	if strings.Contains(seenBody, "sk-proj-") {
		t.Fatal("secret leaked in outbound embedding request")
	}

	res := c.Test(t.Context(), cfg)
	if !res.OK || res.Dim != 3 {
		t.Fatalf("expected Test OK dim=3, got %+v", res)
	}

	// Unreachable endpoint fails cleanly (fail-open).
	badCfg := domlearn.EmbeddingConfig{Enabled: true, Endpoint: "http://127.0.0.1:1/v1/embeddings", Model: "bge-m3"}
	badRes := c.Test(t.Context(), badCfg)
	if badRes.OK || badRes.Error == "" {
		t.Fatalf("expected unreachable endpoint failure, got %+v", badRes)
	}
}
