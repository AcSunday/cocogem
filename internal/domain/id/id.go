// Package id defines pure domain identities, timestamps, canonical digests,
// token estimation and bounded text paging with zero external or IO dependencies.
package id

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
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

// ContentDigestJSON computes the canonical SHA-256 hex digest of a JSON-encoded struct.
func ContentDigestJSON(v any) string {
	encoded, _ := json.Marshal(v)
	return ContentDigest(encoded)
}

// EstimateTokens returns a conservative single-source token estimate without a
// provider tokenizer. ASCII is counted at roughly four bytes per token; every
// non-ASCII rune is counted as one token.
func EstimateTokens(text string) int {
	ascii, other := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
			continue
		}
		other++
	}
	return (ascii+3)/4 + other
}
