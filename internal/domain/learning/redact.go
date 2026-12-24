package learning

import (
	"regexp"
	"strings"
)

const redactedMarker = "[REDACTED]"

var (
	privateKeyBlockRe = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	bearerRe          = regexp.MustCompile(`(?i)\b(Bearer)\s+[A-Za-z0-9._\-~+/=]{16,}`)
	jwtRe             = regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\b`)
	providerTokenRe   = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_\-]{16,}|sk-proj-[A-Za-z0-9_\-]{16,}|sk-[A-Za-z0-9_\-]{20,}|ghp_[A-Za-z0-9]{20,}|gho_[A-Za-z0-9]{20,}|ghs_[A-Za-z0-9]{20,}|ghu_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{22,}|AKIA[0-9A-Z]{16}|xox[baprs]-[A-Za-z0-9\-]{16,}|AIza[0-9A-Za-z_\-]{30,})\b`)
	kvSecretRe        = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|client[_-]?secret|secret[_-]?key|password|passwd|token)\s*([:=])\s*["']?([^\s"',;\n]{8,})["']?`)
)

// RedactSecrets replaces common credentials, API keys, private key blocks,
// Bearer tokens, JWTs, and secret assignments with a redacted marker before
// writing Markdown files or sending text to an external embedding service.
func RedactSecrets(s string) (string, int) {
	if s == "" {
		return "", 0
	}
	count := 0
	out := privateKeyBlockRe.ReplaceAllStringFunc(s, func(string) string {
		count++
		return redactedMarker
	})
	out = bearerRe.ReplaceAllStringFunc(out, func(match string) string {
		parts := strings.SplitN(match, " ", 2)
		count++
		if len(parts) == 2 {
			return parts[0] + " " + redactedMarker
		}
		return redactedMarker
	})
	out = jwtRe.ReplaceAllStringFunc(out, func(string) string {
		count++
		return redactedMarker
	})
	out = providerTokenRe.ReplaceAllStringFunc(out, func(string) string {
		count++
		return redactedMarker
	})
	out = kvSecretRe.ReplaceAllStringFunc(out, func(match string) string {
		sub := kvSecretRe.FindStringSubmatch(match)
		if len(sub) != 4 {
			return match
		}
		// Never redact our own placeholder or obvious non-secret placeholders.
		val := sub[3]
		if val == redactedMarker || strings.HasPrefix(val, "$") || strings.HasPrefix(val, "<") {
			return match
		}
		count++
		return sub[1] + sub[2] + " " + redactedMarker
	})
	return out, count
}
