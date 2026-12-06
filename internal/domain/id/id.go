// Package id defines pure domain identities, timestamps, canonical digests,
// token estimation and bounded text paging with zero external or IO dependencies.
package id

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

// ErrConflict is returned on stale revisions, duplicate keys or terminal writes.
var ErrConflict = errors.New("workspace: conflict")

// ErrBudgetExhausted marks a root budget account with no remaining automatic
// continuation allowance.
var ErrBudgetExhausted = errors.New("workspace: automatic continuation budget exhausted")

// ErrRepairLimit stops repeated failed automatic repair loops for human guidance.
var ErrRepairLimit = errors.New("workspace: automatic repair policy limit reached")

// ErrExecutionBusy leaves a queued run intact until a shared execution slot is released.
var ErrExecutionBusy = errors.New("workspace: execution capacity occupied")

// Content formats: empty and "inline" are the legacy complete body; new
// streamed messages store an immutable chunk series in message_chunks.
const (
	ContentFormatInline   = "inline"
	ContentFormatChunksV1 = "chunks_v1"

	MaxMessageChunkBytes   = 8 << 10
	MaxMessagePreviewBytes = 64 << 10
)

// NewID returns a cryptographically random UUID v4.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Errorf("uuid entropy: %w", err))
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Now returns an unambiguous UTC RFC3339Nano timestamp.
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// ContentDigest computes the canonical SHA-256 hex digest of raw bytes.
func ContentDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ContentDigestString computes the canonical SHA-256 hex digest of UTF-8 text.
func ContentDigestString(s string) string {
	return ContentDigest([]byte(s))
}

// EstimateTokens provides a conservative single-source token estimate for text
// (approximately 1 token per 3 UTF-8 bytes, matching mixed CJK/ASCII budgets).
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	// UTF-8 byte length / 3 + 1 naturally charges ~1 token per CJK char (3 bytes)
	// and ~1 token per 3 ASCII bytes, staying safely conservative for context budgets.
	n := len(text)
	if !utf8.ValidString(text) {
		return n/3 + 1
	}
	return n/3 + 1
}
