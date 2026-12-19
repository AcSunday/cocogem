package usagesvc

import (
	"strings"
)

// ModelPrice holds per-million-token USD rates for one model.
// CacheWritePerMTok is the 5-minute cache-write rate (the lower of the two
// write durations). Zero means the rate is unknown and no estimate is produced.
type ModelPrice struct {
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheReadPerMTok  float64
	CacheWritePerMTok float64 // 5-minute write; 0 = unknown
}

// pricingTable maps a canonical model key to its rates. Keys are lower-case
// and executor-qualified: "claude:claude-opus-5-5", "codex:gpt-5.4", etc.
// A bare key with no executor prefix (e.g. "deepseek-flash") is a
// cross-executor fallback used when the executor is unknown or non-standard.
var pricingTable = map[string]ModelPrice{
	// ── Anthropic / claude ───────────────────────────────────────────────────
	// Source: https://platform.claude.com/docs/en/about-claude/pricing (2026-11)
	"claude:claude-opus-5-5":   {4, 20, 0.20, 5},
	"claude:claude-opus-5":     {5, 25, 0.50, 6.25},
	"claude:claude-opus-4-8":   {5, 25, 0.50, 6.25},
	"claude:claude-opus-4-7":   {5, 25, 0.50, 6.25},
	"claude:claude-opus-4-6":   {5, 25, 0.50, 6.25},
	"claude:claude-opus-4-5":   {5, 25, 0.50, 6.25},
	"claude:claude-opus-4-1":   {15, 75, 1.50, 18.75},
	"claude:claude-opus-4":     {15, 75, 1.50, 18.75},
	"claude:claude-sonnet-5-5": {2, 10, 0.10, 2.50},
	"claude:claude-sonnet-5":   {2, 10, 0.20, 2.50},
	"claude:claude-sonnet-4-6": {3, 15, 0.30, 3.75},
	"claude:claude-sonnet-4-5": {3, 15, 0.30, 3.75},
	"claude:claude-sonnet-4":   {3, 15, 0.30, 3.75},
	"claude:claude-haiku-5-5":  {0.10, 0.50, 0.01, 0.125},
	"claude:claude-haiku-4-5":  {1, 5, 0.10, 1.25},
	// Fable / Mythos families
	"claude:claude-fable-5-2":  {8, 40, 0.20, 10},
	"claude:claude-fable-5-1":  {10, 50, 0.25, 12.50},
	"claude:claude-fable-5":    {10, 50, 1.00, 12.50},
	"claude:claude-mythos-5-2": {8, 40, 0.20, 10},
	"claude:claude-mythos-5-1": {10, 50, 0.25, 12.50},
	"claude:claude-mythos-5":   {10, 50, 1.00, 12.50},

	// ── OpenAI / codex ───────────────────────────────────────────────────────
	// Sources: platform.openai.com/pricing (2026-12, short-context ≤272k tier),
	//          models.litellm.ai (o4-mini, codex-mini, gpt-5.1-codex-mini)
	"codex:gpt-6.3-astra":      {8, 40, 0.40, 10},
	"codex:gpt-6.2-astra":      {8, 40, 0.40, 10},
	"codex:gpt-6.2-sol":        {2, 10, 0.10, 2.50},
	"codex:gpt-6-astra":        {10, 50, 1.00, 12.50},
	"codex:gpt-6-sol":          {2, 10, 0.20, 2.50},
	"codex:gpt-6.1-sol":        {2, 10, 0.10, 2.50},
	"codex:gpt-6.1-terra":      {1, 5, 0.05, 1.25},
	"codex:gpt-6-luna":         {0.10, 0.50, 0.01, 0.125},
	"codex:gpt-5.6-sol":        {4, 20, 0.40, 5},
	"codex:gpt-5.6-terra":      {2, 12, 0.20, 2.50},
	"codex:gpt-5.6-luna":       {0.20, 1.20, 0.02, 0.25},
	"codex:gpt-5.5":            {5, 30, 0.50, 6.25},
	"codex:gpt-5.5-pro":        {30, 180, 0, 0},
	"codex:gpt-5.4":            {2.50, 15, 0.25, 3.125},
	"codex:gpt-5.4-mini":       {0.75, 4.50, 0.075, 0.9375},
	"codex:gpt-5.2":            {1.75, 14, 0.175, 2.1875},
	"codex:gpt-5":              {1.25, 10, 0.125, 1.5625},
	"codex:gpt-5-mini":         {0.25, 2, 0.025, 0.3125},
	"codex:gpt-5-nano":         {0.05, 0.40, 0.005, 0.0625},
	"codex:gpt-5.1-codex-mini": {0.25, 2, 0.025, 0.3125},
	"codex:codex-mini":         {1.50, 6, 0.375, 1.875},
	"codex:gpt-4.1":            {2, 8, 0.50, 2.50},
	"codex:gpt-4o":             {2.50, 10, 0, 0},
	"codex:gpt-4o-mini":        {0.15, 0.60, 0.075, 0.1875},
	"codex:o3":                 {2, 8, 0.50, 2.50},
	"codex:o4-mini":            {1.10, 4.40, 0.275, 1.375},
	"codex:o3-mini":            {1.10, 4.40, 0.275, 1.375},

	// ── Google Gemini / agy ──────────────────────────────────────────────────
	// Source: aistudio.google.com/docs/pricing (2026-12 standard rates;
	//         Carbon/Argon intro $2/$10 pricing ended 2026-11-30)
	"agy:gemini-4-carbon":        {4, 20, 0.20, 5},
	"agy:gemini-4-argon":         {4, 20, 0.20, 5},
	"agy:gemini-4-neon":          {3, 15, 0.15, 3.75},
	"agy:gemini-4-hydrogen":      {1.50, 7.50, 0.075, 1.875},
	"agy:gemini-helium":          {1.50, 7.50, 0.075, 1.875},
	"agy:gemini-3.8-flash":       {0.75, 3.75, 0.075, 0.9375},
	"agy:gemini-3.6-flash":       {0.75, 3.75, 0.075, 0.9375},
	"agy:gemini-3.5-flash-lite":  {0.30, 2.50, 0.03, 0.375},
	"agy:gemini-3.1-flash-lite":  {0.25, 1.50, 0.025, 0.3125},
	"agy:gemini-3.1-pro-preview": {2, 12, 0.20, 2.50},
	"agy:gemini-3-flash-preview": {0.50, 3, 0.05, 0.625},
	"agy:gemini-2.5-pro":         {1.25, 10, 0.125, 1.5625},
	"agy:gemini-2.5-flash":       {0.30, 2.50, 0.03, 0.375},
	"agy:gemini-2.5-flash-lite":  {0.10, 0.40, 0.01, 0.125},
	"agy:gemini-2.0-flash":       {0.10, 0.40, 0.025, 0.125},
	"agy:gemini-1.5-pro":         {1.25, 5, 0.3125, 1.5625},
	"agy:gemini-1.5-flash":       {0.075, 0.30, 0.01875, 0.09375},
	// OpenAI open-weight GPT-OSS 120B hosted via Google Cloud Vertex AI MaaS
	// (model ID: openai/gpt-oss-120b-maas, $0.09/1M input, $0.36/1M output;
	// cache rates not published).
	"agy:gpt-oss-120b": {0.09, 0.36, 0, 0},

	// ── DeepSeek — bare keys (cross-executor fallback) ───────────────────────
	// Source: api-docs.deepseek.com/quick_start/pricing (2026-11), peak rates.
	// deepseek-chat and deepseek-reasoner were retired 2026-07-24; requests
	// now route to deepseek-flash and deepseek-v4-pro respectively.
	// Using peak input rates; off-peak is half price (platform-side discount,
	// not something we can estimate from stored token counts).
	"deepseek-flash":       {0.30, 1.20, 0.006, 0},
	"deepseek-v4.1-flash":  {0.30, 1.20, 0.006, 0}, // underlying model ID of deepseek-flash
	"deepseek-v4-flash":    {0.30, 1.20, 0.006, 0}, // legacy alias → flash price
	"deepseek-v4-pro":      {1.32, 3.96, 0.044, 0},
	"deepseek-v4-pro-0813": {1.32, 3.96, 0.044, 0}, // underlying model ID of deepseek-v4-pro
	"deepseek-chat":        {0.30, 1.20, 0.006, 0}, // retired → flash
	"deepseek-reasoner":    {1.32, 3.96, 0.044, 0}, // retired → v4-pro
	"deepseek-v3":          {0.27, 1.10, 0.014, 0}, // v3 historical price
	"deepseek-r1":          {0.55, 2.19, 0.14, 0},  // R1 historical price
}

// barePricingTable maps a bare lower-case model ID (without executor prefix)
// to its rates for cross-executor fallback (e.g. pi or opencode with custom
// proxy providers). Explicit bare entries in pricingTable take precedence over
// entries derived from executor-qualified keys.
var barePricingTable = buildBarePricingTable()

func buildBarePricingTable() map[string]ModelPrice {
	bare := make(map[string]ModelPrice, len(pricingTable))
	for k, p := range pricingTable {
		if !strings.Contains(k, ":") {
			bare[k] = p
		}
	}
	for k, p := range pricingTable {
		if _, model, ok := strings.Cut(k, ":"); ok {
			if _, exists := bare[model]; !exists {
				bare[model] = p
			}
		}
	}
	return bare
}

// NormalizeModelKey returns the canonical lookup key "executor:model-id" for a
// given executor and raw model string. It strips:
//   - context-window bracket suffixes: claude-opus-5-5[1M] → claude-opus-5-5
//   - effort/thinking parenthetical suffixes: Gemini 4 Neon (High) → gemini-4-neon
//   - date-stamped suffixes: -20251101
//   - OpenCode / Pi provider prefixes: anthropic/claude-sonnet-4-6
//   - variant suffixes: #extended
//
// normalises whitespace, underscores and remaining parentheses to lower-case
// dashes, and maps named Antigravity Orchestrator modes (e.g.
// "Orchestrator (Neon)" / "gemini-pro-orchestrator-neon") to their underlying
// Gemini 4 planner model.
func NormalizeModelKey(executor, rawModel string) string {
	exec := strings.ToLower(strings.TrimSpace(executor))
	m := strings.ToLower(strings.TrimSpace(rawModel))

	// OpenCode and Pi use "provider/model" (with optional "#variant" suffix).
	if exec == "opencode" || exec == "pi" {
		if slash := strings.Index(m, "/"); slash >= 0 {
			provider := m[:slash]
			rest := m[slash+1:]
			if hash := strings.Index(rest, "#"); hash >= 0 {
				rest = rest[:hash]
			}
			// Map multi-provider names to canonical executors for pricing lookup.
			switch provider {
			case "anthropic", "anthropic-vertex", "bedrock", "amazon-bedrock":
				exec = "claude"
			case "openai", "openai-codex", "azure-openai":
				exec = "codex"
			case "google", "google-vertex", "google-gemini-cli", "google-antigravity", "vertex":
				exec = "agy"
			default:
				exec = provider
			}
			m = rest
		}
	}

	// Strip "#variant" suffix (OpenCode thinking variants etc).
	if hash := strings.Index(m, "#"); hash >= 0 {
		m = m[:hash]
	}

	// Strip context-window bracket suffixes like "[1M]", "[200k]", "[128k]".
	if bracket := strings.Index(m, "["); bracket >= 0 {
		m = m[:bracket]
	}
	m = strings.TrimSpace(m)

	// Strip trailing effort/thinking parentheticals recorded in agy display
	// names (e.g. "(high)", "(xhigh)", "(medium)", "(low)", "(minimal)",
	// "(thinking)"), while preserving model-identifying parentheticals such as
	// "(neon)" in "Orchestrator (Neon)".
	m = stripTrailingEffortParens(m)

	// Normalise spaces, underscores, remaining parentheses and repeated dashes
	// into single lower-case dashes.
	m = normalizeModelSeparators(m)

	// Strip date-stamped suffixes like "-20251101" (8-digit date after the last dash).
	if len(m) > 9 {
		tail := m[len(m)-9:]
		if tail[0] == '-' && isDigits(tail[1:]) {
			m = m[:len(m)-9]
		}
	}

	// Map named Antigravity Orchestrator modes to their named Gemini 4 planner
	// model; leave unspecified "orchestrator" / "gemini-pro-orchestrator"
	// unmapped so no price is fabricated.
	if variant, ok := strings.CutPrefix(m, "gemini-pro-orchestrator-"); ok && isGemini4OrchestratorVariant(variant) {
		m = "gemini-4-" + variant
	} else if exec == "agy" {
		if variant, ok := strings.CutPrefix(m, "orchestrator-"); ok && isGemini4OrchestratorVariant(variant) {
			m = "gemini-4-" + variant
		}
	}

	return exec + ":" + m
}

func stripTrailingEffortParens(m string) string {
	for strings.HasSuffix(m, ")") {
		open := strings.LastIndexByte(m, '(')
		if open < 0 {
			break
		}
		inner := strings.TrimSpace(m[open+1 : len(m)-1])
		if !isEffortTierParen(inner) {
			break
		}
		m = strings.TrimSpace(m[:open])
	}
	return m
}

func isEffortTierParen(inner string) bool {
	inner = strings.ToLower(strings.TrimSpace(inner))
	if inner == "" {
		return false
	}
	fields := strings.FieldsFunc(inner, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == '/' || r == '-' || r == '_'
	})
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		switch f {
		case "high", "xhigh", "medium", "low", "minimal", "thinking", "reasoning", "extra", "max", "none", "off":
		default:
			return false
		}
	}
	return true
}

var effortSlugSuffixes = []string{
	"-extra-high",
	"_extra_high",
	"-xhigh",
	"_xhigh",
	"-high",
	"_high",
	"-medium",
	"_medium",
	"-low",
	"_low",
	"-minimal",
	"_minimal",
	"-thinking",
	"_thinking",
}

func stripTrailingEffortSlug(m string) string {
	for {
		lower := strings.ToLower(m)
		stripped := false
		for _, suffix := range effortSlugSuffixes {
			if len(m) > len(suffix) && strings.HasSuffix(lower, suffix) {
				m = strings.TrimRight(m[:len(m)-len(suffix)], " -_")
				stripped = true
				break
			}
		}
		if !stripped {
			break
		}
	}
	return m
}

// ModelBreakdownKeyAndLabel strips thinking/effort tier variants (such as
// "#variant", "(High)"/"(Medium)"/"(Low)"/"(XHigh)"/"(Thinking)", and trailing
// "-high"/"-medium"/"-low"/"-xhigh" slug suffixes) so different reasoning tiers
// of the same model merge into one row in the Usage "By model" breakdown while
// preserving model-identifying parentheses like "Orchestrator (Neon)".
func ModelBreakdownKeyAndLabel(rawModel string) (groupKey, displayLabel string) {
	label := strings.TrimSpace(rawModel)
	if label == "" {
		return "unknown", "unknown"
	}
	// Strip "#variant" thinking suffixes (e.g. "openai/gpt-5.4#high").
	if hash := strings.IndexByte(label, '#'); hash >= 0 {
		label = strings.TrimSpace(label[:hash])
	}
	// Strip trailing effort/thinking parentheticals while keeping original casing.
	label = stripTrailingEffortParens(label)
	// Strip trailing slug effort suffixes (e.g. "gemini-4-neon-high").
	label = stripTrailingEffortSlug(label)
	label = strings.TrimSpace(label)
	if label == "" {
		label = strings.TrimSpace(rawModel)
	}

	// Build a canonical group key so display names ("Gemini 4 Neon (High)")
	// and slugs ("gemini-4-neon-medium") for the same model merge cleanly.
	key := strings.ToLower(label)
	if slash := strings.IndexByte(key, '/'); slash >= 0 {
		provider := strings.TrimSpace(key[:slash])
		rest := normalizeModelSeparators(strings.TrimSpace(key[slash+1:]))
		rest = swapVersionSeparator(rest, '.', '-')
		key = provider + "/" + rest
	} else {
		key = normalizeModelSeparators(key)
		key = swapVersionSeparator(key, '.', '-')
	}
	if key == "" {
		key = "unknown"
	}
	return key, label
}

// preferModelDisplayLabel picks the more human-readable display label when
// merging a display name (e.g. "Gemini 4 Neon") with a raw slug ("gemini-4-neon").
func preferModelDisplayLabel(current, candidate string) string {
	if current == "" {
		return candidate
	}
	if candidate == "" || current == candidate {
		return current
	}
	score := func(s string) int {
		v := 0
		if strings.ContainsRune(s, ' ') {
			v += 2
		}
		if strings.ToLower(s) != s {
			v += 1
		}
		return v
	}
	if score(candidate) > score(current) {
		return candidate
	}
	return current
}

func normalizeModelSeparators(m string) string {
	var b strings.Builder
	b.Grow(len(m))
	prevDash := false
	for i := 0; i < len(m); i++ {
		c := m[i]
		switch c {
		case ' ', '\t', '\n', '\r', '_', '(', ')', '-':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		default:
			b.WriteByte(c)
			prevDash = false
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func isGemini4OrchestratorVariant(variant string) bool {
	first, _, _ := strings.Cut(variant, "-")
	switch first {
	case "neon", "carbon", "argon", "hydrogen":
		return true
	default:
		return false
	}
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(s) > 0
}

// swapVersionSeparator converts numeric version separators (e.g. "5.5" ↔ "5-5")
// when surrounded on both sides by ASCII digits.
func swapVersionSeparator(s string, from, to byte) string {
	if strings.IndexByte(s, from) < 0 {
		return s
	}
	b := []byte(s)
	changed := false
	for i := 1; i+1 < len(b); i++ {
		if b[i] == from && isASCIIDigit(b[i-1]) && isASCIIDigit(b[i+1]) {
			b[i] = to
			changed = true
		}
	}
	if !changed {
		return s
	}
	return string(b)
}

func lookupWithVersionVariants(table map[string]ModelPrice, prefix, model string) (ModelPrice, bool) {
	if p, ok := table[prefix+model]; ok {
		return p, true
	}
	if dashed := swapVersionSeparator(model, '.', '-'); dashed != model {
		if p, ok := table[prefix+dashed]; ok {
			return p, true
		}
	}
	if dotted := swapVersionSeparator(model, '-', '.'); dotted != model {
		if p, ok := table[prefix+dotted]; ok {
			return p, true
		}
	}
	return ModelPrice{}, false
}

func lookupPrefixChain(table map[string]ModelPrice, prefix, model string) (ModelPrice, bool) {
	cur := model
	for cur != "" {
		if p, ok := lookupWithVersionVariants(table, prefix, cur); ok {
			return p, true
		}
		idx := strings.LastIndexByte(cur, '-')
		if idx <= 0 {
			break
		}
		cur = cur[:idx]
	}
	return ModelPrice{}, false
}

// LookupPrice returns the ModelPrice for the given executor and model string,
// and whether it was found. The search order is:
//  1. Exact executor-qualified key (with dot/dash version compatibility)
//  2. Progressive prefix fallback on the qualified key (never crossing ':')
//  3. Exact bare model name (cross-executor fallback, with dot/dash version compatibility)
//  4. Progressive prefix fallback on the bare model name
func LookupPrice(executor, rawModel string) (ModelPrice, bool) {
	key := NormalizeModelKey(executor, rawModel)
	exec, bare, hasColon := strings.Cut(key, ":")
	if !hasColon {
		bare = key
		exec = ""
	}
	if bare == "" {
		return ModelPrice{}, false
	}
	if hasColon {
		if p, ok := lookupPrefixChain(pricingTable, exec+":", bare); ok {
			return p, true
		}
	}
	// Cross-executor bare-name fallback: strip the "executor:" prefix and try
	// the plain model name, allowing agy/pi/opencode with cross-provider models
	// to match any known model in the pricing table.
	return lookupPrefixChain(barePricingTable, "", bare)
}

// EstimateCostUSD computes a token-based USD estimate when native cost is
// unavailable. Returns (estimate, true) when a price entry is found and usage
// is non-zero; (0, false) otherwise.
func EstimateCostUSD(executor, rawModel string, inputTokens, outputTokens, cacheReadTokens, cacheCreationTokens int64) (float64, bool) {
	if inputTokens == 0 && outputTokens == 0 && cacheReadTokens == 0 && cacheCreationTokens == 0 {
		return 0, false
	}
	price, ok := LookupPrice(executor, rawModel)
	if !ok {
		return 0, false
	}
	const million = 1_000_000.0
	cost := float64(inputTokens)*price.InputPerMTok/million +
		float64(outputTokens)*price.OutputPerMTok/million +
		float64(cacheReadTokens)*price.CacheReadPerMTok/million +
		float64(cacheCreationTokens)*price.CacheWritePerMTok/million
	return cost, true
}
