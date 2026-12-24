package learningdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// SearchOptions scopes a hybrid FTS5 + vector search.
type SearchOptions struct {
	WorkspaceID string
	Type        domlearn.EntryType
	Statuses    []domlearn.Status
	Limit       int
}

// UpsertVector stores an L2-normalized float32 vector for entryID.
func (s *Store) UpsertVector(ctx context.Context, entryID, contentSHA256, modelID string, vec []float32) error {
	if entryID == "" || len(vec) == 0 {
		return nil
	}
	normed := normalizeFloat32(vec)
	blob := encodeFloat32(normed)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO entry_vectors(entry_id, content_sha256, model_id, dim, vector, updated_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(entry_id) DO UPDATE SET
			content_sha256=excluded.content_sha256,
			model_id=excluded.model_id,
			dim=excluded.dim,
			vector=excluded.vector,
			updated_at=excluded.updated_at`,
		entryID, contentSHA256, modelID, len(normed), blob, domid.Now(),
	)
	return err
}

// CheckEmbeddingMeta anchors model_id, dim, and endpoint_digest. If any value
// changed, old entry_vectors are cleared so they will be recomputed cleanly.
func (s *Store) CheckEmbeddingMeta(ctx context.Context, modelID string, dim int, endpointDigest string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	want := map[string]string{
		"model_id":        modelID,
		"dim":             fmt.Sprintf("%d", dim),
		"endpoint_digest": endpointDigest,
	}
	changed := false
	for k, v := range want {
		var cur string
		err := tx.QueryRowContext(ctx, `SELECT value FROM embedding_meta WHERE key=?`, k).Scan(&cur)
		if err != nil && err != sql.ErrNoRows {
			return false, err
		}
		if cur != v {
			changed = true
		}
	}
	if !changed {
		return false, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM entry_vectors`); err != nil {
		return false, err
	}
	for k, v := range want {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO embedding_meta(key, value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// SearchHybrid combines trigram FTS5 (with progressive relaxation + short-query
// LIKE fallback) and optional pure-Go cosine vector similarity via asymmetric RRF
// (1.5x vector weight for CJK queries). Strict workspace isolation is enforced.
func (s *Store) SearchHybrid(ctx context.Context, query string, queryVec []float32, opts SearchOptions) ([]domlearn.SearchHit, error) {
	query = strings.TrimSpace(query)
	limit := opts.Limit
	if limit <= 0 || limit > domlearn.MaxSearchResults {
		limit = domlearn.MaxSearchResults
	}
	statuses := opts.Statuses
	if len(statuses) == 0 {
		statuses = []domlearn.Status{domlearn.StatusActive, domlearn.StatusPullOnly, domlearn.StatusNeedsReview}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	filter := ListFilter{
		WorkspaceID:           opts.WorkspaceID,
		Type:                  opts.Type,
		Statuses:              statuses,
		IncludeGlobalAndSkill: true,
	}
	baseQ, baseArgs := buildEntryQuery(filter)
	eligible, err := queryEntries(ctx, s.db, baseQ, baseArgs...)
	if err != nil {
		return nil, err
	}
	if len(eligible) == 0 {
		return nil, nil
	}
	byID := make(map[string]domlearn.Entry, len(eligible))
	for _, e := range eligible {
		byID[e.ID] = e
	}

	if query == "" && len(queryVec) == 0 {
		slices.SortFunc(eligible, func(a, b domlearn.Entry) int {
			if a.Pinned != b.Pinned {
				if a.Pinned {
					return -1
				}
				return 1
			}
			return strings.Compare(b.UpdatedAt, a.UpdatedAt)
		})
		if len(eligible) > limit {
			eligible = eligible[:limit]
		}
		out := make([]domlearn.SearchHit, 0, len(eligible))
		for _, e := range eligible {
			out = append(out, domlearn.SearchHit{Entry: e, Score: 1, Matched: "recent"})
		}
		return out, nil
	}

	// Stage 1: progressive relaxation FTS5 + short-query LIKE fallback.
	ftsOrder, ftsMode := s.searchFTSRelaxed(ctx, query, byID, max(limit*4, 20))

	// Stage 2: optional pure-Go cosine vector ranking.
	var vecOrder []string
	if len(queryVec) > 0 {
		qNorm := normalizeFloat32(queryVec)
		rows, vErr := s.db.QueryContext(ctx, `SELECT entry_id, dim, vector FROM entry_vectors`)
		if vErr == nil {
			type scored struct {
				id    string
				score float64
			}
			var cands []scored
			for rows.Next() {
				var id string
				var dim int
				var blob []byte
				if scanErr := rows.Scan(&id, &dim, &blob); scanErr != nil {
					continue
				}
				if _, ok := byID[id]; !ok || dim != len(qNorm) || len(blob) != dim*4 {
					continue
				}
				vec := decodeFloat32(blob, dim)
				sim := dotFloat32(qNorm, vec)
				if sim > 0.05 {
					cands = append(cands, scored{id: id, score: float64(sim)})
				}
			}
			_ = rows.Close()
			slices.SortFunc(cands, func(a, b scored) int {
				if a.score > b.score {
					return -1
				}
				if a.score < b.score {
					return 1
				}
				return strings.Compare(a.id, b.id)
			})
			maxC := max(limit*4, 20)
			for i := 0; i < len(cands) && i < maxC; i++ {
				vecOrder = append(vecOrder, cands[i].id)
			}
		}
	}

	if len(ftsOrder) == 0 && len(vecOrder) == 0 {
		return nil, nil
	}

	vecWeight := 1.0
	if domlearn.HasCJK(query) {
		vecWeight = domlearn.CJKVectorWeight
	}
	ftsWeight := domlearn.DefaultFTSWeight

	scores := map[string]float64{}
	inFTS := map[string]bool{}
	inVec := map[string]bool{}
	for rank, id := range ftsOrder {
		inFTS[id] = true
		scores[id] += ftsWeight / (domlearn.RRFConstant + float64(rank+1))
	}
	for rank, id := range vecOrder {
		inVec[id] = true
		scores[id] += vecWeight / (domlearn.RRFConstant + float64(rank+1))
	}

	var hits []domlearn.SearchHit
	for id, sc := range scores {
		e, ok := byID[id]
		if !ok {
			continue
		}
		mode := ftsMode
		switch {
		case inFTS[id] && inVec[id]:
			mode = "hybrid"
		case inVec[id]:
			mode = "vector"
		}
		hits = append(hits, domlearn.SearchHit{Entry: e, Score: sc, Matched: mode})
	}
	slices.SortFunc(hits, func(a, b domlearn.SearchHit) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		if a.Entry.Pinned != b.Entry.Pinned {
			if a.Entry.Pinned {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Entry.UpdatedAt, a.Entry.UpdatedAt)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (s *Store) searchFTSRelaxed(ctx context.Context, query string, eligible map[string]domlearn.Entry, limit int) ([]string, string) {
	if query == "" {
		return nil, ""
	}
	seen := map[string]bool{}
	var out []string
	mode := "fts"
	appendMatches := func(ids []string) {
		for _, id := range ids {
			if !seen[id] {
				if _, ok := eligible[id]; ok {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
	}

	terms := strings.Fields(query)
	var trigramTerms []string
	for _, t := range terms {
		if utf8.RuneCountInString(t) >= 3 {
			trigramTerms = append(trigramTerms, t)
		}
	}

	// Tier 1: exact phrase MATCH (only valid for >= 3 runes in trigram tokenizer).
	if utf8.RuneCountInString(query) >= 3 {
		appendMatches(s.runFTSMatch(ctx, ftsQuote(query), limit))
	}
	// Tier 2: AND across >=3-rune terms.
	if len(out) < limit && len(trigramTerms) > 1 {
		quoted := make([]string, len(trigramTerms))
		for i, t := range trigramTerms {
			quoted[i] = ftsQuote(t)
		}
		appendMatches(s.runFTSMatch(ctx, strings.Join(quoted, " AND "), limit))
	}
	// Tier 3: OR across >=3-rune terms.
	if len(out) < limit && len(trigramTerms) > 1 {
		quoted := make([]string, len(trigramTerms))
		for i, t := range trigramTerms {
			quoted[i] = ftsQuote(t)
		}
		appendMatches(s.runFTSMatch(ctx, strings.Join(quoted, " OR "), limit))
	}
	// Tier 4: LIKE fallback for 1–2 rune Chinese/English terms or sparse FTS hits.
	if len(out) < limit {
		likeHits := s.runLikeFallback(ctx, terms, query, limit)
		if len(out) == 0 && len(likeHits) > 0 {
			mode = "like"
		}
		appendMatches(likeHits)
	}
	return out, mode
}

func (s *Store) runFTSMatch(ctx context.Context, expr string, limit int) []string {
	rows, err := s.db.QueryContext(ctx, `SELECT entry_id FROM entries_fts WHERE entries_fts MATCH ? ORDER BY bm25(entries_fts) LIMIT ?`, expr, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *Store) runLikeFallback(ctx context.Context, terms []string, fullQuery string, limit int) []string {
	if len(terms) == 0 {
		terms = []string{fullQuery}
	}
	var conds []string
	var args []any
	for _, term := range terms {
		term = strings.TrimSpace(term)
		if term == "" {
			continue
		}
		pat := "%" + strings.ToLower(term) + "%"
		conds = append(conds, `(lower(title) LIKE ? OR lower(body) LIKE ? OR lower(hints) LIKE ?)`)
		args = append(args, pat, pat, pat)
	}
	if len(conds) == 0 {
		return nil
	}
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, `
		SELECT entry_id FROM file_index
		WHERE parse_error='' AND status IN ('active','pull_only','needs_review')
		  AND (`+strings.Join(conds, " OR ")+`)
		ORDER BY pinned DESC, updated_at DESC
		LIMIT ?`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func ftsQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func normalizeFloat32(v []float32) []float32 {
	out := make([]float32, len(v))
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return out
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

func dotFloat32(a, b []float32) float32 {
	var sum float32
	for i := range a {
		sum += a[i] * b[i]
	}
	return sum
}

func encodeFloat32(v []float32) []byte {
	b := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

func decodeFloat32(b []byte, dim int) []float32 {
	v := make([]float32, dim)
	for i := 0; i < dim; i++ {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}
