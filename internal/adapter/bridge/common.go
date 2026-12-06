package bridge

import (
	"os"

	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

func debugNative() bool { return os.Getenv("COCOGEM_DEBUG_NATIVE") == "1" }

// DebugNative reports whether verbose native adapter diagnostics are enabled.
func DebugNative() bool { return debugNative() }

func firstString(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// FirstString returns the first non-empty string in values.
func FirstString(values ...string) string { return firstString(values...) }

// TruncateDebug returns a bounded string preview of raw JSON for COCOGEM_DEBUG_NATIVE logs.
func TruncateDebug(raw []byte) string {
	if len(raw) > 600 {
		return string(raw[:600])
	}
	return string(raw)
}

// shellQuote is shared by every adapter that builds a private shell command.
func shellQuote(value string) string {
	return sandbox.ShellQuote(value)
}

// appendUnique keeps ordered scope lists deterministic.
func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}
