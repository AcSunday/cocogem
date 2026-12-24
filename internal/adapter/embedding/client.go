// Package embedding provides a pure-Go HTTP client for OpenAI/Ollama
// compatible /v1/embeddings endpoints with a 3s timeout, batching, secret
// redaction, and fail-open behavior.
package embedding

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

const (
	// DefaultTimeout enforces non-blocking fail-open behavior.
	DefaultTimeout = 3 * time.Second
	// MaxBatchSize caps texts per HTTP /v1/embeddings request.
	MaxBatchSize = 64
)

// Client calls an external OpenAI/Ollama compatible embeddings endpoint.
type Client struct {
	http *http.Client
}

// New constructs a Client with the 3-second fail-open timeout.
func New() *Client {
	return &Client{
		http: &http.Client{Timeout: DefaultTimeout},
	}
}

// EndpointDigest hashes the endpoint URL and model for embedding_meta anchoring.
func EndpointDigest(cfg domlearn.EmbeddingConfig) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(cfg.Endpoint) + "|" + strings.TrimSpace(cfg.Model)))
	return hex.EncodeToString(sum[:8])
}

// TestResult reports a live connectivity probe result.
type TestResult struct {
	OK        bool   `json:"ok"`
	Dim       int    `json:"dim,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// Embed requests normalized embeddings in batches of up to 64 texts.
// Secrets are redacted before leaving the machine.
func (c *Client) Embed(ctx context.Context, cfg domlearn.EmbeddingConfig, texts []string) ([][]float32, error) {
	if !cfg.Enabled || strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, errors.New("embedding endpoint is disabled")
	}
	if len(texts) == 0 {
		return nil, nil
	}
	endpoint := normalizeEndpoint(cfg.Endpoint)
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("embedding model is required")
	}
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += MaxBatchSize {
		end := min(len(texts), start+MaxBatchSize)
		batch := make([]string, end-start)
		for i, t := range texts[start:end] {
			redacted, _ := domlearn.RedactSecrets(t)
			batch[i] = redacted
		}
		vecs, err := c.postBatch(ctx, endpoint, model, cfg.APIKey, batch)
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
	}
	return out, nil
}

// Test probes cfg with a single short string and reports latency and dimension.
func (c *Client) Test(ctx context.Context, cfg domlearn.EmbeddingConfig) TestResult {
	start := time.Now()
	testCfg := cfg
	testCfg.Enabled = true
	vecs, err := c.Embed(ctx, testCfg, []string{"cocogem embedding connectivity check"})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return TestResult{OK: false, LatencyMS: latency, Error: err.Error()}
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return TestResult{OK: false, LatencyMS: latency, Error: "embedding endpoint returned empty vector"}
	}
	return TestResult{OK: true, Dim: len(vecs[0]), LatencyMS: latency}
}

func (c *Client) postBatch(ctx context.Context, endpoint, model, apiKey string, inputs []string) ([][]float32, error) {
	reqCtx, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	payload, err := json.Marshal(map[string]any{
		"model": model,
		"input": inputs,
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("embedding HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid embedding response JSON: %w", err)
	}
	if len(parsed.Data) != len(inputs) {
		return nil, fmt.Errorf("embedding count mismatch: got %d want %d", len(parsed.Data), len(inputs))
	}
	out := make([][]float32, len(inputs))
	for _, item := range parsed.Data {
		if item.Index < 0 || item.Index >= len(inputs) || len(item.Embedding) == 0 {
			return nil, errors.New("embedding response contains invalid vector index or empty vector")
		}
		out[item.Index] = item.Embedding
	}
	return out, nil
}

func normalizeEndpoint(raw string) string {
	ep := strings.TrimRight(strings.TrimSpace(raw), "/")
	if !strings.HasSuffix(ep, "/embeddings") {
		ep += "/v1/embeddings"
	}
	return ep
}
