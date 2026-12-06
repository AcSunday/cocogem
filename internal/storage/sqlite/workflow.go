package sqlite

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

const previewField = `COALESCE(substr(json_extract(body,'$.content'),1,?),'')`
const previewLength = `COALESCE(length(CAST(json_extract(body,'$.content') AS BLOB)),0)`

// MessagePreviews returns stable timeline order with each body bounded to maxBytes.
func (t *Tx) MessagePreviews(threadID string, maxBytes int) ([]conversation.Message, error) {
	if maxBytes <= 0 {
		return nil, errors.New("message preview byte budget must be positive")
	}
	rows, err := t.tx.QueryContext(t.ctx, "SELECT json_set(body,'$.content',"+previewField+"),"+previewLength+" FROM messages WHERE thread_id=? ORDER BY position", maxBytes, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []conversation.Message{}
	for rows.Next() {
		var body string
		var total int
		if err := rows.Scan(&body, &total); err != nil {
			return nil, err
		}
		message, err := messageFromPreview(body, total, maxBytes)
		if err != nil {
			return nil, err
		}
		out = append(out, message)
	}
	return out, rows.Err()
}

// MessagePreview returns one bounded timeline item, never its whole body.
func (t *Tx) MessagePreview(msgID string, maxBytes int) (conversation.Message, error) {
	if maxBytes <= 0 {
		return conversation.Message{}, errors.New("message preview byte budget must be positive")
	}
	var body string
	var total int
	err := t.tx.QueryRowContext(t.ctx, "SELECT json_set(body,'$.content',"+previewField+"),"+previewLength+" FROM messages WHERE id=?", maxBytes, msgID).Scan(&body, &total)
	if err != nil {
		return conversation.Message{}, err
	}
	return messageFromPreview(body, total, maxBytes)
}

// MessagesMetadata lists a conversation without transferring any body text.
func (t *Tx) MessagesMetadata(threadID string) ([]conversation.Message, error) {
	return list[conversation.Message](t, "SELECT json_remove(body,'$.content') FROM messages WHERE thread_id=? ORDER BY position", threadID)
}

// DeleteUnfinishedStepMessages removes the reply an explicit member retry replaces.
func (t *Tx) DeleteUnfinishedStepMessages(runID, stepID string) error {
	return t.exec("DELETE FROM messages WHERE run_id=? AND json_extract(body,'$.step_id')=? AND COALESCE(json_extract(body,'$.status'),'')<>'completed'", runID, stepID)
}

// LatestStepMessage returns the newest timeline message for one logical step.
func (t *Tx) LatestStepMessage(runID, stepID string) (conversation.Message, error) {
	values, err := list[conversation.Message](t, "SELECT body FROM messages WHERE run_id=? AND json_extract(body,'$.step_id')=? ORDER BY position DESC LIMIT 1", runID, stepID)
	if err != nil {
		return conversation.Message{}, err
	}
	if len(values) == 0 {
		return conversation.Message{}, ErrNotFound
	}
	return values[0], nil
}

// MessageLastChunkSeq returns the highest committed chunk sequence.
func (t *Tx) MessageLastChunkSeq(messageID string) (int, error) {
	var seq int
	err := t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(MAX(seq),0) FROM message_chunks WHERE message_id=?", messageID).Scan(&seq)
	return seq, err
}

// SetMessageStatus changes only the lifecycle field.
func (t *Tx) SetMessageStatus(msgID, status string) error {
	return t.exec("UPDATE messages SET body=json_set(body,'$.status',?) WHERE id=?", status, msgID)
}

// ArtifactsMetadata lists exact versions without transferring bodies or structured payloads.
func (t *Tx) ArtifactsMetadata(threadID string) ([]conversation.Artifact, error) {
	return list[conversation.Artifact](t, "SELECT json_remove(body,'$.body','$.findings','$.limitations','$.source_ids') FROM artifacts WHERE thread_id=? ORDER BY rowid", threadID)
}

// ArtifactPreview returns one exact version with a bounded body preview.
func (t *Tx) ArtifactPreview(artifactID string, version, maxBytes int) (conversation.Artifact, error) {
	if maxBytes <= 0 {
		return conversation.Artifact{}, errors.New("artifact preview byte budget must be positive")
	}
	var body string
	err := t.tx.QueryRowContext(t.ctx, "SELECT json_set(body,'$.body',COALESCE(substr(json_extract(body,'$.body'),1,?),'')) FROM artifacts WHERE id=? AND version=?", maxBytes, artifactID, version).Scan(&body)
	if err != nil {
		return conversation.Artifact{}, err
	}
	if !utf8.ValidString(body) {
		return conversation.Artifact{}, errors.New("stored artifact preview is not valid UTF-8")
	}
	var artifact conversation.Artifact
	if err := json.Unmarshal([]byte(body), &artifact); err != nil {
		return conversation.Artifact{}, err
	}
	if len(artifact.Body) > maxBytes {
		artifact.Body = trimUTF8(artifact.Body, maxBytes)
	}
	return artifact, nil
}

func messageFromPreview(body string, total, maxBytes int) (conversation.Message, error) {
	if !utf8.ValidString(body) {
		return conversation.Message{}, errors.New("stored message preview is not valid UTF-8")
	}
	var message conversation.Message
	if err := json.Unmarshal([]byte(body), &message); err != nil {
		return conversation.Message{}, err
	}
	if len(message.Content) > maxBytes {
		message.Content = trimUTF8(message.Content, maxBytes)
	}
	if message.ContentBytes < total {
		message.ContentBytes = total
	}
	if message.ContentBytes > len(message.Content) {
		message.ContentTruncated = true
	}
	return message, nil
}

func trimUTF8(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

// MessageMeta reads one timeline item without transferring its body.
func (t *Tx) MessageMeta(msgID string) (conversation.Message, error) {
	var encoded string
	var inlineBytes, chunkedBytes int
	err := t.tx.QueryRowContext(t.ctx, "SELECT json_remove(body,'$.content'),COALESCE(length(CAST(json_extract(body,'$.content') AS BLOB)),0),COALESCE(json_extract(body,'$.content_bytes'),0) FROM messages WHERE id=?", msgID).Scan(&encoded, &inlineBytes, &chunkedBytes)
	if err != nil {
		return conversation.Message{}, err
	}
	var message conversation.Message
	if err := json.Unmarshal([]byte(encoded), &message); err != nil {
		return conversation.Message{}, err
	}
	message.Content = ""
	if message.Format() == id.ContentFormatInline {
		message.ContentBytes = inlineBytes
	} else if message.ContentBytes == 0 {
		message.ContentBytes = chunkedBytes
	}
	return message, nil
}

// MessageDigest hashes one complete body by streaming SQLite rows.
func (t *Tx) MessageDigest(msgID string) (string, int, string, error) {
	meta, err := t.MessageMeta(msgID)
	if err != nil {
		return "", 0, "", err
	}
	format := meta.Format()
	hash := sha256.New()
	if format == id.ContentFormatInline {
		total := meta.ContentBytes
		for offset := 0; offset < total; {
			chunk, err := t.inlineBlob(msgID, offset, min(id.MaxMessageChunkBytes, total-offset))
			if err != nil {
				return "", 0, "", err
			}
			if len(chunk) == 0 {
				return "", 0, "", errors.New("legacy message body ended before its declared length")
			}
			hash.Write(chunk)
			offset += len(chunk)
		}
		return hex.EncodeToString(hash.Sum(nil)), total, format, nil
	}
	rows, err := t.tx.QueryContext(t.ctx, "SELECT content FROM message_chunks WHERE message_id=? ORDER BY seq", msgID)
	if err != nil {
		return "", 0, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return "", 0, "", err
		}
		hash.Write([]byte(content))
	}
	if err := rows.Err(); err != nil {
		return "", 0, "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), meta.ContentBytes, format, nil
}

func (t *Tx) inlineBlob(msgID string, offset, length int) ([]byte, error) {
	var chunk []byte
	err := t.tx.QueryRowContext(t.ctx, "SELECT substr(CAST(json_extract(body,'$.content') AS BLOB),?,?) FROM messages WHERE id=?", offset+1, length, msgID).Scan(&chunk)
	return chunk, err
}

// MessageWindow returns at most maxBytes of one message body starting at an
// immutable chunk position, without loading the whole body.
func (t *Tx) MessageWindow(msgID string, afterSeq, afterOffset, maxBytes int) (string, int, int, int, bool, error) {
	if maxBytes < 1 || maxBytes > id.MaxMessageChunkBytes {
		return "", 0, 0, 0, false, errors.New("message window must be between 1 and 8192 bytes")
	}
	if afterSeq < 1 {
		afterSeq = 1
	}
	if afterOffset < 0 {
		return "", 0, 0, 0, false, errors.New("message window offset is invalid")
	}
	meta, err := t.MessageMeta(msgID)
	if err != nil {
		return "", 0, 0, 0, false, err
	}
	if meta.Format() == id.ContentFormatInline {
		return t.inlineWindow(meta, afterSeq, afterOffset, maxBytes)
	}
	var base int
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(SUM(length(CAST(content AS BLOB))),0) FROM message_chunks WHERE message_id=? AND seq<?", msgID, afterSeq).Scan(&base); err != nil {
		return "", 0, 0, 0, false, err
	}
	absolute := base + afterOffset
	if absolute > meta.ContentBytes {
		return "", 0, 0, 0, false, errors.New("message window is outside the chunked body")
	}
	rows, err := t.tx.QueryContext(t.ctx, "SELECT seq,content FROM message_chunks WHERE message_id=? AND seq>=? ORDER BY seq", msgID, afterSeq)
	if err != nil {
		return "", 0, 0, 0, false, err
	}
	defer rows.Close()
	var body strings.Builder
	nextSeq, nextOffset := afterSeq, afterOffset
	seenSeq := false
	hasMore := false
	for rows.Next() {
		var seq int
		var content string
		if err := rows.Scan(&seq, &content); err != nil {
			return "", 0, 0, 0, false, err
		}
		if seq < afterSeq {
			continue
		}
		start := 0
		if seq == afterSeq {
			seenSeq = true
			if afterOffset > len(content) || (afterOffset < len(content) && !utf8.RuneStart(content[afterOffset])) {
				return "", 0, 0, 0, false, errors.New("message window offset is outside the chunk")
			}
			start = afterOffset
			if start == len(content) {
				continue
			}
		}
		for start < len(content) {
			_, size := utf8.DecodeRuneInString(content[start:])
			if body.Len()+size > maxBytes {
				if body.Len() == 0 {
					return "", 0, 0, 0, false, errors.New("max_bytes is too small for the next character")
				}
				nextSeq, nextOffset = seq, start
				hasMore = true
				return body.String(), nextSeq, nextOffset, absolute, true, rows.Err()
			}
			body.WriteString(content[start : start+size])
			start += size
		}
		nextSeq, nextOffset = seq+1, 0
	}
	if err := rows.Err(); err != nil {
		return "", 0, 0, 0, false, err
	}
	if !seenSeq && afterSeq > 1 {
		return "", 0, 0, 0, false, errors.New("message window sequence is outside the chunked body")
	}
	if body.Len() == 0 {
		if absolute == meta.ContentBytes {
			return "", afterSeq, afterOffset, absolute, false, nil
		}
		return "", 0, 0, 0, false, errors.New("message window is outside the chunked body")
	}
	return body.String(), nextSeq, nextOffset, absolute, hasMore, nil
}

func (t *Tx) inlineWindow(meta conversation.Message, afterSeq, afterOffset, maxBytes int) (string, int, int, int, bool, error) {
	if afterSeq > 1 {
		return "", 0, 0, 0, false, errors.New("message window sequence is outside the inline body")
	}
	total := meta.ContentBytes
	if afterOffset > total {
		return "", 0, 0, 0, false, errors.New("message window is outside the inline body")
	}
	if afterOffset == total {
		return "", 1, total, afterOffset, false, nil
	}
	window, err := t.inlineBlob(meta.ID, afterOffset, min(maxBytes+utf8.UTFMax, total-afterOffset))
	if err != nil {
		return "", 0, 0, 0, false, err
	}
	end := 0
	for end < len(window) {
		r, size := utf8.DecodeRune(window[end:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		if end+size > maxBytes {
			break
		}
		end += size
	}
	if end == 0 && afterOffset < total {
		return "", 0, 0, 0, false, errors.New("max_bytes is too small for the next character")
	}
	return string(window[:end]), 1, afterOffset + end, afterOffset, afterOffset+end < total, nil
}

// UpdateRunBody records policy/checkpoint metadata without changing status.
func (t *Tx) UpdateRunBody(v execution.Run) error {
	return t.exec("UPDATE runs SET body=? WHERE id=? AND status=?", body(v), v.ID, v.Status)
}

// TransitionRun is the narrow CAS for terminalizing an interrupted checkpoint.
func (t *Tx) TransitionRun(from string, v execution.Run) error {
	result, err := t.tx.ExecContext(t.ctx, "UPDATE runs SET status=?,body=? WHERE id=? AND status=?", v.Status, body(v), v.ID, from)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return id.ErrConflict
	}
	return nil
}
