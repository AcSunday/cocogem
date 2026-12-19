package usagesvc

import (
	"math"
	"strings"
	"testing"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

// ── NormalizeModelKey ────────────────────────────────────────────────────────

func TestNormalizeModelKeyDateSuffix(t *testing.T) {
	cases := []struct {
		exec, model, want string
	}{
		{"claude", "claude-sonnet-4-6-20251101", "claude:claude-sonnet-4-6"},
		{"claude", "claude-haiku-5-5-20260301", "claude:claude-haiku-5-5"},
		{"codex", "gpt-4o-20240806", "codex:gpt-4o"},
		{"agy", "gemini-2.5-pro-20250601", "agy:gemini-2.5-pro"},
		{"claude", "claude-opus-5-5", "claude:claude-opus-5-5"},
	}
	for _, tc := range cases {
		got := NormalizeModelKey(tc.exec, tc.model)
		if got != tc.want {
			t.Errorf("NormalizeModelKey(%q,%q) = %q, want %q", tc.exec, tc.model, got, tc.want)
		}
	}
}

func TestNormalizeModelKeyContextBracketSuffix(t *testing.T) {
	cases := []struct {
		exec, model, want string
	}{
		// Context-window bracket suffixes recorded by Claude CLI.
		{"claude", "claude-opus-5-5[1M]", "claude:claude-opus-5-5"},
		{"claude", "claude-sonnet-4-6[200k]", "claude:claude-sonnet-4-6"},
		{"claude", "claude-haiku-4-5[64k]", "claude:claude-haiku-4-5"},
		{"claude", "claude-sonnet-4-6[200k]-20251101", "claude:claude-sonnet-4-6"},
		{"agy", "gemini-2.5-pro[1M]", "agy:gemini-2.5-pro"},
	}
	for _, tc := range cases {
		got := NormalizeModelKey(tc.exec, tc.model)
		if got != tc.want {
			t.Errorf("NormalizeModelKey(%q,%q) = %q, want %q", tc.exec, tc.model, got, tc.want)
		}
	}
}

func TestLookupPriceBracketSuffixHitsExactModel(t *testing.T) {
	// claude-opus-5-5[1M] must hit claude-opus-5-5 ($4 input), not fall back to
	// claude-opus-5 ($5 input).
	price, ok := LookupPrice("claude", "claude-opus-5-5[1M]")
	if !ok {
		t.Fatal("expected bracket-suffixed model to match")
	}
	if !almostEqual(price.InputPerMTok, 4) {
		t.Errorf("claude-opus-5-5[1M] input = %v, want 4 (exact opus-5-5 price, not the opus-5 fallback 5)", price.InputPerMTok)
	}
	price2, ok2 := LookupPrice("claude", "claude-sonnet-4-6[200k]")
	if !ok2 {
		t.Fatal("expected sonnet bracket match")
	}
	if !almostEqual(price2.OutputPerMTok, 15) {
		t.Errorf("sonnet-4-6[200k] output = %v, want 15", price2.OutputPerMTok)
	}
}

func TestLookupPriceBareNameCrossExecutorFallback(t *testing.T) {
	// pi and unknown executors using DeepSeek models must resolve via bare keys.
	cases := []struct {
		exec, model string
		wantInput   float64
		wantOutput  float64
	}{
		{"pi", "deepseek-flash", 0.30, 1.20},
		{"pi", "deepseek-v4-pro", 1.32, 3.96},
		{"opencode", "8stoken/deepseek-v4.1-flash-1017", 0.30, 1.20},
		{"pi", "deepseek-chat", 0.30, 1.20},
		{"pi", "deepseek-reasoner", 1.32, 3.96},
		{"", "deepseek-flash", 0.30, 1.20},
	}
	for _, tc := range cases {
		price, ok := LookupPrice(tc.exec, tc.model)
		if !ok {
			t.Fatalf("LookupPrice(%q,%q) miss, want hit at %v input", tc.exec, tc.model, tc.wantInput)
		}
		if !almostEqual(price.InputPerMTok, tc.wantInput) {
			t.Errorf("LookupPrice(%q,%q) input = %v, want %v", tc.exec, tc.model, price.InputPerMTok, tc.wantInput)
		}
		if !almostEqual(price.OutputPerMTok, tc.wantOutput) {
			t.Errorf("LookupPrice(%q,%q) output = %v, want %v", tc.exec, tc.model, price.OutputPerMTok, tc.wantOutput)
		}
	}
}

func TestEstimateCostUSDDepSeekViaPi(t *testing.T) {
	got, ok := EstimateCostUSD("pi", "deepseek-flash", 1_000_000, 500_000, 2_000_000, 0)
	if !ok {
		t.Fatal("expected pi/deepseek-flash estimate")
	}
	want := 1_000_000*0.30/1e6 + 500_000*1.20/1e6 + 2_000_000*0.006/1e6
	if !almostEqual(got, want) {
		t.Errorf("pi/deepseek-flash = %v, want %v", got, want)
	}
}

func TestNormalizeModelKeyOpenCodeProviderPrefix(t *testing.T) {
	cases := []struct {
		model, wantExec, wantKey string
	}{
		{"anthropic/claude-sonnet-4-6", "claude", "claude:claude-sonnet-4-6"},
		{"openai/gpt-4o", "codex", "codex:gpt-4o"},
		{"google/gemini-2.5-pro", "agy", "agy:gemini-2.5-pro"},
		{"anthropic/claude-opus-5-5#extended", "claude", "claude:claude-opus-5-5"},
	}
	for _, tc := range cases {
		got := NormalizeModelKey("opencode", tc.model)
		if got != tc.wantKey {
			t.Errorf("NormalizeModelKey(opencode,%q) = %q, want %q", tc.model, got, tc.wantKey)
		}
	}
}

func TestNormalizeModelKeyUnderscoreToDash(t *testing.T) {
	// Underscores in model names are normalised to dashes.
	got := NormalizeModelKey("agy", "gemini_2.5_pro")
	if got != "agy:gemini-2.5-pro" {
		t.Errorf("underscore normalisation: got %q, want %q", got, "agy:gemini-2.5-pro")
	}
}

func TestNormalizeModelKeyCaseInsensitive(t *testing.T) {
	got := NormalizeModelKey("Claude", "Claude-Sonnet-4-6")
	if got != "claude:claude-sonnet-4-6" {
		t.Errorf("case normalisation failed: got %q", got)
	}
}

// ── LookupPrice ─────────────────────────────────────────────────────────────

func TestLookupPriceExactHit(t *testing.T) {
	price, ok := LookupPrice("claude", "claude-opus-5-5")
	if !ok {
		t.Fatal("expected price found, got miss")
	}
	if !almostEqual(price.InputPerMTok, 4) || !almostEqual(price.OutputPerMTok, 20) {
		t.Errorf("unexpected price: %+v", price)
	}
}

func TestLookupPriceDateSuffixFallback(t *testing.T) {
	price, ok := LookupPrice("claude", "claude-sonnet-4-6-20251101")
	if !ok {
		t.Fatal("expected fallback match for date-suffixed model")
	}
	if !almostEqual(price.InputPerMTok, 3) || !almostEqual(price.OutputPerMTok, 15) {
		t.Errorf("unexpected sonnet-4-6 price: %+v", price)
	}
}

func TestLookupPriceOpenCodeAnthropic(t *testing.T) {
	price, ok := LookupPrice("opencode", "anthropic/claude-sonnet-4-6#extended")
	if !ok {
		t.Fatal("expected opencode anthropic route to match")
	}
	if !almostEqual(price.InputPerMTok, 3) {
		t.Errorf("unexpected price: %+v", price)
	}
}

func TestLookupPriceOpenCodeOpenAI(t *testing.T) {
	price, ok := LookupPrice("opencode", "openai/gpt-5.4")
	if !ok {
		t.Fatal("expected opencode openai route to match")
	}
	if !almostEqual(price.InputPerMTok, 2.50) {
		t.Errorf("unexpected gpt-5.4 price: %+v", price)
	}
}

func TestLookupPriceOpenCodeGoogle(t *testing.T) {
	price, ok := LookupPrice("opencode", "google/gemini-2.5-flash")
	if !ok {
		t.Fatal("expected opencode google route to match")
	}
	if !almostEqual(price.InputPerMTok, 0.30) {
		t.Errorf("unexpected gemini-2.5-flash price: %+v", price)
	}
}

func TestLookupPriceMiss(t *testing.T) {
	_, ok := LookupPrice("claude", "claude-unknown-9-9")
	if ok {
		t.Fatal("expected miss for unknown model, got hit")
	}
}

func TestLookupPriceCodexGPT4o(t *testing.T) {
	price, ok := LookupPrice("codex", "gpt-4o")
	if !ok {
		t.Fatal("expected gpt-4o to have a price")
	}
	if !almostEqual(price.InputPerMTok, 2.50) || !almostEqual(price.OutputPerMTok, 10) {
		t.Errorf("unexpected gpt-4o price: %+v", price)
	}
}

func TestLookupPriceAgyGemini25Pro(t *testing.T) {
	price, ok := LookupPrice("agy", "gemini-2.5-pro")
	if !ok {
		t.Fatal("expected gemini-2.5-pro to have a price")
	}
	if !almostEqual(price.InputPerMTok, 1.25) || !almostEqual(price.OutputPerMTok, 10) {
		t.Errorf("unexpected gemini-2.5-pro price: %+v", price)
	}
}

func TestLookupPriceCodexO4Mini(t *testing.T) {
	price, ok := LookupPrice("codex", "o4-mini")
	if !ok {
		t.Fatal("expected o4-mini price")
	}
	if !almostEqual(price.InputPerMTok, 1.10) || !almostEqual(price.OutputPerMTok, 4.40) {
		t.Errorf("unexpected o4-mini price: %+v", price)
	}
}

func TestLookupPriceProgressivePrefixFallback(t *testing.T) {
	// "claude-sonnet-4-6-preview" should fall back to "claude:claude-sonnet-4-6"
	price, ok := LookupPrice("claude", "claude-sonnet-4-6-preview")
	if !ok {
		t.Fatal("expected prefix fallback to match claude-sonnet-4-6")
	}
	if !almostEqual(price.InputPerMTok, 3) {
		t.Errorf("unexpected price from prefix fallback: %+v", price)
	}
}

// ── EstimateCostUSD ──────────────────────────────────────────────────────────

func TestEstimateCostUSDClaudeSonnet46(t *testing.T) {
	// 300 input + 2000 cache_read + 500 cache_write + 150 output
	// = 300*3/1e6 + 2000*0.3/1e6 + 500*3.75/1e6 + 150*15/1e6
	// = 0.0009 + 0.0006 + 0.001875 + 0.00225 = 0.005625
	got, ok := EstimateCostUSD("claude", "claude-sonnet-4-6", 300, 150, 2000, 500)
	if !ok {
		t.Fatal("expected cost estimate, got none")
	}
	want := 300*3/1e6 + 150*15/1e6 + 2000*0.3/1e6 + 500*3.75/1e6
	if !almostEqual(got, want) {
		t.Errorf("EstimateCostUSD = %v, want %v", got, want)
	}
}

func TestEstimateCostUSDGemini25Flash(t *testing.T) {
	got, ok := EstimateCostUSD("agy", "gemini-2.5-flash", 1000, 500, 0, 0)
	if !ok {
		t.Fatal("expected cost estimate")
	}
	want := 1000*0.30/1e6 + 500*2.50/1e6
	if !almostEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestEstimateCostUSDNoUsage(t *testing.T) {
	_, ok := EstimateCostUSD("claude", "claude-opus-5-5", 0, 0, 0, 0)
	if ok {
		t.Fatal("expected no estimate for zero usage")
	}
}

func TestEstimateCostUSDUnknownModel(t *testing.T) {
	_, ok := EstimateCostUSD("claude", "claude-unknown-9-9", 100, 50, 0, 0)
	if ok {
		t.Fatal("expected no estimate for unknown model")
	}
}

func TestEstimateCostUSDOpenCodeAnthropicRoute(t *testing.T) {
	got, ok := EstimateCostUSD("opencode", "anthropic/claude-sonnet-4-6", 1000, 500, 0, 0)
	if !ok {
		t.Fatal("expected opencode anthropic estimate")
	}
	want := 1000*3/1e6 + 500*15/1e6
	if !almostEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestEstimateCostUSDGPT5Mini(t *testing.T) {
	got, ok := EstimateCostUSD("codex", "gpt-5-mini", 2000, 1000, 500, 0)
	if !ok {
		t.Fatal("expected gpt-5-mini estimate")
	}
	want := 2000*0.25/1e6 + 1000*2/1e6 + 500*0.025/1e6
	if !almostEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestLookupPricePiProviderPrefixedModels(t *testing.T) {
	cases := []struct {
		exec, model string
		wantKey     string
		wantInput   float64
		wantOutput  float64
	}{
		{"pi", "openai/gpt-5.4", "codex:gpt-5.4", 2.50, 15},
		{"pi", "openai-codex/gpt-5.4", "codex:gpt-5.4", 2.50, 15},
		{"pi", "anthropic/claude-sonnet-4-6", "claude:claude-sonnet-4-6", 3, 15},
		{"pi", "google/gemini-2.5-pro", "agy:gemini-2.5-pro", 1.25, 10},
		{"pi", "deepseek/deepseek-v4-pro", "deepseek:deepseek-v4-pro", 1.32, 3.96},
		{"opencode", "8stoken/claude-sonnet-4-6", "8stoken:claude-sonnet-4-6", 3, 15},
		{"opencode", "8stoken/gpt-5.4", "8stoken:gpt-5.4", 2.50, 15},
		{"pi", "claude-sonnet-4-6", "pi:claude-sonnet-4-6", 3, 15},
	}
	for _, tc := range cases {
		if gotKey := NormalizeModelKey(tc.exec, tc.model); gotKey != tc.wantKey {
			t.Errorf("NormalizeModelKey(%q,%q) = %q, want %q", tc.exec, tc.model, gotKey, tc.wantKey)
		}
		price, ok := LookupPrice(tc.exec, tc.model)
		if !ok {
			t.Fatalf("LookupPrice(%q,%q) miss, want hit", tc.exec, tc.model)
		}
		if !almostEqual(price.InputPerMTok, tc.wantInput) || !almostEqual(price.OutputPerMTok, tc.wantOutput) {
			t.Errorf("LookupPrice(%q,%q) = %+v, want input=%v output=%v", tc.exec, tc.model, price, tc.wantInput, tc.wantOutput)
		}
	}
}

func TestLookupPriceHyphenatedExecutorDoesNotCrossColon(t *testing.T) {
	if _, ok := LookupPrice("deepseek-flash-proxy", "unknown"); ok {
		t.Fatal("expected miss when executor contains a priced bare model prefix")
	}
}

func TestPricingTableNoBareKeyCollision(t *testing.T) {
	seen := make(map[string]ModelPrice, len(pricingTable))
	for k, p := range pricingTable {
		bare := k
		if _, model, ok := strings.Cut(k, ":"); ok {
			bare = model
		}
		if prev, exists := seen[bare]; exists && prev != p {
			t.Errorf("bare model key %q has conflicting prices: %+v vs %+v (from %q)", bare, prev, p, k)
		}
		seen[bare] = p
	}
}

// ── Antigravity (agy) display names, slugs, version dot/dash, Orchestrator & GPT-OSS ──

func TestNormalizeModelKeyAgyDisplayNamesAndSlugs(t *testing.T) {
	cases := []struct {
		exec, model, want string
	}{
		{"agy", "Gemini 4 Neon (High)", "agy:gemini-4-neon"},
		{"agy", "Gemini 4 Carbon (Medium)", "agy:gemini-4-carbon"},
		{"agy", "Gemini 4 Argon (Low)", "agy:gemini-4-argon"},
		{"agy", "Gemini 4 Hydrogen (XHigh)", "agy:gemini-4-hydrogen"},
		{"agy", "Gemini Helium (Medium)", "agy:gemini-helium"},
		{"agy", "Gemini Helium (High)", "agy:gemini-helium"},
		{"agy", "Gemini 3.8 Flash (High)", "agy:gemini-3.8-flash"},
		{"agy", "Gemini 3.8 Flash (Minimal)", "agy:gemini-3.8-flash"},
		{"agy", "Claude Opus 5.5 (High)", "agy:claude-opus-5.5"},
		{"agy", "Claude Opus 5.5 (Thinking)", "agy:claude-opus-5.5"},
		{"agy", "Claude Sonnet 5.5 (Medium)", "agy:claude-sonnet-5.5"},
		{"agy", "Orchestrator (Neon)", "agy:gemini-4-neon"},
		{"agy", "Orchestrator (Carbon)", "agy:gemini-4-carbon"},
		{"agy", "Orchestrator (Argon)", "agy:gemini-4-argon"},
		{"agy", "Orchestrator (Neon) (High)", "agy:gemini-4-neon"},
		{"agy", "gemini-pro-orchestrator-neon", "agy:gemini-4-neon"},
		{"agy", "gemini-pro-orchestrator-carbon", "agy:gemini-4-carbon"},
		{"agy", "gemini-pro-orchestrator-argon", "agy:gemini-4-argon"},
		{"agy", "GPT-OSS 120B (Medium)", "agy:gpt-oss-120b"},
		{"agy", "gemini-4-neon-high", "agy:gemini-4-neon-high"},
		{"agy", "gemini-helium-medium", "agy:gemini-helium-medium"},
		{"agy", "claude-opus-5-5-high", "agy:claude-opus-5-5-high"},
		{"agy", "gpt-oss-120b-medium", "agy:gpt-oss-120b-medium"},
	}
	for _, tc := range cases {
		got := NormalizeModelKey(tc.exec, tc.model)
		if got != tc.want {
			t.Errorf("NormalizeModelKey(%q,%q) = %q, want %q", tc.exec, tc.model, got, tc.want)
		}
	}
}

func TestLookupPriceAgyDisplayNamesAndSlugs(t *testing.T) {
	cases := []struct {
		exec, model           string
		wantInput, wantOutput float64
		wantCacheRead         float64
		wantCacheWrite        float64
	}{
		// Real agy display names with spaces and effort parentheticals.
		{"agy", "Gemini 4 Neon (High)", 3, 15, 0.15, 3.75},
		{"agy", "Gemini 4 Carbon (Medium)", 4, 20, 0.20, 5},
		{"agy", "Gemini 4 Argon (Low)", 4, 20, 0.20, 5},
		{"agy", "Gemini 4 Hydrogen (XHigh)", 1.50, 7.50, 0.075, 1.875},
		{"agy", "Gemini Helium (Medium)", 1.50, 7.50, 0.075, 1.875},
		{"agy", "Gemini 3.8 Flash (High)", 0.75, 3.75, 0.075, 0.9375},
		{"agy", "Gemini 3.8 Flash (Minimal)", 0.75, 3.75, 0.075, 0.9375},
		// Claude models hosted via agy (dot version 5.5 -> dash key 5-5, exact hit not opus-5).
		{"agy", "Claude Opus 5.5 (High)", 4, 20, 0.20, 5},
		{"agy", "Claude Opus 5.5 (Thinking)", 4, 20, 0.20, 5},
		{"agy", "Claude Sonnet 5.5 (Medium)", 2, 10, 0.10, 2.50},
		{"agy", "Claude Sonnet 4.6 (Thinking)", 3, 15, 0.30, 3.75},
		// Orchestrator named variants -> planner Gemini 4 rates.
		{"agy", "Orchestrator (Neon)", 3, 15, 0.15, 3.75},
		{"agy", "Orchestrator (Carbon)", 4, 20, 0.20, 5},
		{"agy", "Orchestrator (Argon)", 4, 20, 0.20, 5},
		{"agy", "gemini-pro-orchestrator-neon", 3, 15, 0.15, 3.75},
		{"agy", "gemini-pro-orchestrator-carbon", 4, 20, 0.20, 5},
		{"agy", "gemini-pro-orchestrator-argon", 4, 20, 0.20, 5},
		{"agy", "gemini-pro-orchestrator-neon-high", 3, 15, 0.15, 3.75},
		// GPT-OSS 120B (Vertex AI MaaS published pricing).
		{"agy", "GPT-OSS 120B (Medium)", 0.09, 0.36, 0, 0},
		{"agy", "gpt-oss-120b-medium", 0.09, 0.36, 0, 0},
		// Slugs with effort suffixes and dot/dash version variants.
		{"agy", "gemini-4-neon-high", 3, 15, 0.15, 3.75},
		{"agy", "gemini-4-carbon-medium", 4, 20, 0.20, 5},
		{"agy", "gemini-helium", 1.50, 7.50, 0.075, 1.875},
		{"agy", "gemini-helium-low", 1.50, 7.50, 0.075, 1.875},
		{"agy", "gemini-helium-medium", 1.50, 7.50, 0.075, 1.875},
		{"agy", "gemini-helium-high", 1.50, 7.50, 0.075, 1.875},
		{"agy", "gemini-helium-xhigh", 1.50, 7.50, 0.075, 1.875},
		{"agy", "gemini-3-8-flash-high", 0.75, 3.75, 0.075, 0.9375},
		{"agy", "claude-opus-5-5-high", 4, 20, 0.20, 5},
		{"agy", "claude-opus-5.5-high", 4, 20, 0.20, 5},
		{"claude", "claude-opus-5.5", 4, 20, 0.20, 5},
		{"codex", "gpt-5-4", 2.50, 15, 0.25, 3.125},
		{"codex", "gpt-6.3-astra", 8, 40, 0.40, 10},
		{"codex", "gpt-6.2-astra", 8, 40, 0.40, 10},
		{"codex", "gpt-6.2-sol", 2, 10, 0.10, 2.50},
		{"codex", "gpt-6-sol", 2, 10, 0.20, 2.50},
		{"codex", "gpt-5.6-terra", 2, 12, 0.20, 2.50},
		{"codex", "gpt-5.6-luna", 0.20, 1.20, 0.02, 0.25},
		{"opencode", "opencode-go/gpt-5.6-luna", 0.20, 1.20, 0.02, 0.25},
	}
	for _, tc := range cases {
		price, ok := LookupPrice(tc.exec, tc.model)
		if !ok {
			t.Fatalf("LookupPrice(%q,%q) miss, want hit", tc.exec, tc.model)
		}
		if !almostEqual(price.InputPerMTok, tc.wantInput) ||
			!almostEqual(price.OutputPerMTok, tc.wantOutput) ||
			!almostEqual(price.CacheReadPerMTok, tc.wantCacheRead) ||
			!almostEqual(price.CacheWritePerMTok, tc.wantCacheWrite) {
			t.Errorf("LookupPrice(%q,%q) = %+v, want {%v %v %v %v}",
				tc.exec, tc.model, price, tc.wantInput, tc.wantOutput, tc.wantCacheRead, tc.wantCacheWrite)
		}
	}
}

func TestLookupPriceUnpricedOrchestratorDoesNotFabricate(t *testing.T) {
	for _, raw := range []string{"Orchestrator", "gemini-pro-orchestrator", "Orchestrator (Unknown)"} {
		if price, ok := LookupPrice("agy", raw); ok {
			t.Errorf("LookupPrice(agy, %q) = %+v, want miss for unspecified orchestrator variant", raw, price)
		}
	}
}

func TestEstimateCostUSDAgyDisplayModels(t *testing.T) {
	// Gemini 4 Neon (High): 1M input ($3) + 500k output ($7.50) + 2M cache read ($0.30) = $10.80
	gotNeon, ok := EstimateCostUSD("agy", "Gemini 4 Neon (High)", 1_000_000, 500_000, 2_000_000, 0)
	if !ok {
		t.Fatal("expected estimate for agy Gemini 4 Neon (High)")
	}
	wantNeon := 3.0 + 7.50 + 0.30
	if !almostEqual(gotNeon, wantNeon) {
		t.Errorf("Gemini 4 Neon (High) estimate = %v, want %v", gotNeon, wantNeon)
	}

	// Claude Opus 5.5 (High): 1M input ($4) + 200k output ($4) + 1M cache read ($0.20) + 100k cache write ($0.50) = $8.70
	gotOpus, ok := EstimateCostUSD("agy", "Claude Opus 5.5 (High)", 1_000_000, 200_000, 1_000_000, 100_000)
	if !ok {
		t.Fatal("expected estimate for agy Claude Opus 5.5 (High)")
	}
	wantOpus := 4.0 + 4.0 + 0.20 + 0.50
	if !almostEqual(gotOpus, wantOpus) {
		t.Errorf("Claude Opus 5.5 (High) estimate = %v, want %v", gotOpus, wantOpus)
	}

	// GPT-OSS 120B (Medium): 1M input ($0.09) + 1M output ($0.36) = $0.45
	gotOSS, ok := EstimateCostUSD("agy", "GPT-OSS 120B (Medium)", 1_000_000, 1_000_000, 0, 0)
	if !ok {
		t.Fatal("expected estimate for agy GPT-OSS 120B (Medium)")
	}
	wantOSS := 0.09 + 0.36
	if !almostEqual(gotOSS, wantOSS) {
		t.Errorf("GPT-OSS 120B (Medium) estimate = %v, want %v", gotOSS, wantOSS)
	}
}
