package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
)

// SaveSkillBundle persists an immutable ResolvedBundle using content-addressed
// deduplication. If the bundle digest already exists, it returns immediately
// without re-writing blobs or versions (O(1) steady-state admission).
func (t *Tx) SaveSkillBundle(resolved domskill.ResolvedBundle) error {
	b := resolved.Bundle
	if b.BundleDigest == "" {
		return errors.New("bundle digest is required")
	}
	var exists int
	err := t.tx.QueryRowContext(t.ctx, "SELECT 1 FROM skill_bundles WHERE bundle_digest=?", b.BundleDigest).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	now := domid.Now()
	blobKeys := make([]string, 0, len(resolved.Blobs))
	for k := range resolved.Blobs {
		blobKeys = append(blobKeys, k)
	}
	slices.Sort(blobKeys)
	for _, digest := range blobKeys {
		content := resolved.Blobs[digest]
		if err := t.exec(
			`INSERT OR IGNORE INTO skill_blobs(digest,content,bytes,created_at) VALUES(?,?,?,?)`,
			digest, content, len(content), now,
		); err != nil {
			return err
		}
	}

	verKeys := make([]string, 0, len(resolved.Versions))
	for k := range resolved.Versions {
		verKeys = append(verKeys, k)
	}
	slices.Sort(verKeys)
	for _, k := range verKeys {
		ver := resolved.Versions[k]
		if ver.CreatedAt == "" {
			ver.CreatedAt = now
		}
		raw, err := json.Marshal(ver)
		if err != nil {
			return err
		}
		if err := t.exec(
			`INSERT OR IGNORE INTO skill_versions(skill_id,version,source,official_digest,body,created_at) VALUES(?,?,?,?,?,?)`,
			ver.SkillID, ver.Version, ver.Source, ver.OfficialDigest, string(raw), ver.CreatedAt,
		); err != nil {
			return err
		}
	}

	if b.CreatedAt == "" {
		b.CreatedAt = now
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return t.exec(
		`INSERT OR IGNORE INTO skill_bundles(bundle_digest,snapshot_hash,bootstrap_digest,shared_digest,body,created_at) VALUES(?,?,?,?,?,?)`,
		b.BundleDigest, b.SnapshotHash, b.BootstrapDigest, b.SharedDigest, string(raw), b.CreatedAt,
	)
}

// BindRunSkillBundle atomically binds run_id to an immutable bundle and chain root.
func (t *Tx) BindRunSkillBundle(binding domskill.RunBinding) error {
	if binding.RunID == "" || binding.ChainRootRunID == "" || binding.BundleDigest == "" {
		return errors.New("run binding requires run_id, chain_root_run_id, and bundle_digest")
	}
	if binding.CreatedAt == "" {
		binding.CreatedAt = domid.Now()
	}
	return t.exec(
		`INSERT INTO run_skill_bindings(run_id,chain_root_run_id,parent_run_id,bundle_digest,created_at) VALUES(?,?,?,?,?)`,
		binding.RunID, binding.ChainRootRunID, binding.ParentRunID, binding.BundleDigest, binding.CreatedAt,
	)
}

// InheritRunSkillBundle binds childRunID to parentRunID's exact ChainRootRunID
// and BundleDigest if parentRunID has a binding. Returns inherited=false when
// parentRunID is a legacy unbound Run.
func (t *Tx) InheritRunSkillBundle(parentRunID, childRunID string) (domskill.RunBinding, bool, error) {
	parent, err := t.RunSkillBinding(parentRunID)
	if errors.Is(err, ErrNotFound) {
		return domskill.RunBinding{}, false, nil
	}
	if err != nil {
		return domskill.RunBinding{}, false, err
	}
	child := domskill.RunBinding{
		RunID:          childRunID,
		ChainRootRunID: parent.ChainRootRunID,
		ParentRunID:    parentRunID,
		BundleDigest:   parent.BundleDigest,
		CreatedAt:      domid.Now(),
	}
	if err := t.BindRunSkillBundle(child); err != nil {
		return domskill.RunBinding{}, false, err
	}
	return child, true, nil
}

// RunSkillBinding returns the immutable binding for runID or ErrNotFound.
func (t *Tx) RunSkillBinding(runID string) (domskill.RunBinding, error) {
	var b domskill.RunBinding
	err := t.tx.QueryRowContext(
		t.ctx,
		`SELECT run_id,chain_root_run_id,parent_run_id,bundle_digest,created_at FROM run_skill_bindings WHERE run_id=?`,
		runID,
	).Scan(&b.RunID, &b.ChainRootRunID, &b.ParentRunID, &b.BundleDigest, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domskill.RunBinding{}, ErrNotFound
	}
	return b, err
}

// LoadSkillBundle fetches a Bundle, its SkillVersions, and all referenced Blobs
// using batched queries (no N+1 blob reads).
func (t *Tx) LoadSkillBundle(bundleDigest string) (domskill.ResolvedBundle, error) {
	b, err := get[domskill.Bundle](t, `SELECT body FROM skill_bundles WHERE bundle_digest=?`, bundleDigest)
	if err != nil {
		return domskill.ResolvedBundle{}, err
	}
	if b.BundleDigest != bundleDigest {
		return domskill.ResolvedBundle{}, errors.New("skill bundle primary key digest mismatch")
	}
	out := domskill.ResolvedBundle{
		Bundle:   b,
		Versions: make(map[string]domskill.SkillVersion, len(b.Skills)),
		Blobs:    map[string]string{},
	}

	neededSet := map[string]struct{}{}
	if b.BootstrapDigest != "" {
		neededSet[b.BootstrapDigest] = struct{}{}
	}
	for _, digest := range b.SharedRefs {
		neededSet[digest] = struct{}{}
	}
	for _, s := range b.Skills {
		ver, err := get[domskill.SkillVersion](
			t,
			`SELECT body FROM skill_versions WHERE skill_id=? AND version=?`,
			s.SkillID, s.Version,
		)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue // caller's NewBoundView fails closed with ErrBundleCorrupted
			}
			return domskill.ResolvedBundle{}, err
		}
		out.Versions[s.SkillID] = ver
		for _, digest := range ver.Resources {
			neededSet[digest] = struct{}{}
		}
	}

	if len(neededSet) > 0 {
		digests := make([]string, 0, len(neededSet))
		for d := range neededSet {
			digests = append(digests, d)
		}
		slices.Sort(digests)
		placeholders := make([]string, len(digests))
		args := make([]any, len(digests))
		for i, d := range digests {
			placeholders[i] = "?"
			args[i] = d
		}
		rows, err := t.tx.QueryContext(
			t.ctx,
			`SELECT digest,content FROM skill_blobs WHERE digest IN (`+strings.Join(placeholders, ",")+`)`,
			args...,
		)
		if err != nil {
			return domskill.ResolvedBundle{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var d, content string
			if err := rows.Scan(&d, &content); err != nil {
				return domskill.ResolvedBundle{}, err
			}
			out.Blobs[d] = content
		}
		if err := rows.Err(); err != nil {
			return domskill.ResolvedBundle{}, err
		}
	}
	return out, nil
}

// SkillBlobCount returns the total number of deduplicated rows in skill_blobs.
func (t *Tx) SkillBlobCount() (int, error) {
	var n int
	err := t.tx.QueryRowContext(t.ctx, `SELECT COUNT(*) FROM skill_blobs`).Scan(&n)
	return n, err
}

// SkillReadEvents returns all skill_read receipts recorded for runID in order.
func (t *Tx) SkillReadEvents(runID string) ([]domexec.SkillReadReceipt, error) {
	rows, err := t.tx.QueryContext(
		t.ctx,
		`SELECT body FROM events WHERE run_id=? AND type='skill_read' ORDER BY seq`,
		runID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domexec.SkillReadReceipt
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var ev domconv.Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return nil, err
		}
		var receipt domexec.SkillReadReceipt
		if err := json.Unmarshal(ev.Data, &receipt); err != nil {
			return nil, err
		}
		if receipt.StepID == "" {
			receipt.StepID = ev.StepID
		}
		if receipt.ObservedAt == "" {
			receipt.ObservedAt = ev.OccurredAt
		}
		out = append(out, receipt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		if archived, ok := t.archivedSkillReadEvents(runID); ok {
			return archived, nil
		}
	}
	return out, nil
}
