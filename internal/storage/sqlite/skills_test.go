package sqlite

import (
	"path/filepath"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestSkillBundleDedupInheritanceAndReadEvents(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := domid.Now()
	body := "---\nname: dbg\ndescription: dbg.\n---\nhello\n"
	blobDigest := domid.ContentDigestString(body)
	resolved := domskill.ResolvedBundle{
		Bundle: domskill.Bundle{
			BundleDigest: domid.ContentDigestString("bundle-1"),
			SnapshotHash: "snap-1",
			Skills: []domskill.BundleSkill{
				{SkillID: "dbg", Version: blobDigest, Source: "project", Name: "dbg", Description: "dbg."},
			},
		},
		Versions: map[string]domskill.SkillVersion{
			"dbg": {SkillID: "dbg", Version: blobDigest, Source: "project", Name: "dbg", Description: "dbg.", Resources: map[string]string{"SKILL.md": blobDigest}},
		},
		Blobs: map[string]string{blobDigest: body},
	}

	if err := db.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: "ws", Name: "ws", Revision: 1, CreatedAt: now}); err != nil {
			return err
		}
		if err := tx.SaveThread(domconv.Thread{ID: "th", WorkspaceID: "ws", Title: "th", Revision: 1, UpdatedAt: now}); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{ID: "r-root", WorkspaceID: "ws", ThreadID: "th", Status: "succeeded", CreatedAt: now}, "k1", "h1"); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{ID: "r-child", WorkspaceID: "ws", ThreadID: "th", Status: "queued", CreatedAt: now}, "k2", "h2"); err != nil {
			return err
		}
		if err := tx.SaveSkillBundle(resolved); err != nil {
			return err
		}
		if err := tx.SaveSkillBundle(resolved); err != nil {
			return err
		}
		if err := tx.BindRunSkillBundle(domskill.RunBinding{
			RunID: "r-root", ChainRootRunID: "r-root", BundleDigest: resolved.Bundle.BundleDigest,
		}); err != nil {
			return err
		}
		child, inherited, err := tx.InheritRunSkillBundle("r-root", "r-child")
		if err != nil || !inherited || child.ChainRootRunID != "r-root" || child.ParentRunID != "r-root" || child.BundleDigest != resolved.Bundle.BundleDigest {
			t.Fatalf("unexpected child binding: %+v inherited=%v err=%v", child, inherited, err)
		}
		return tx.AppendEvent("r-root", "s1", "a1", "skill_read", map[string]any{
			"skill_id": "dbg", "resource": "SKILL.md", "version": blobDigest,
			"content_digest": blobDigest, "bundle_digest": resolved.Bundle.BundleDigest,
		})
	}); err != nil {
		t.Fatal(err)
	}

	if err := db.Read(t.Context(), func(tx *Tx) error {
		n, err := tx.SkillBlobCount()
		if err != nil || n != 1 {
			t.Fatalf("SkillBlobCount = %d, err=%v; want 1", n, err)
		}
		loaded, err := tx.LoadSkillBundle(resolved.Bundle.BundleDigest)
		if err != nil || loaded.Blobs[blobDigest] != body {
			t.Fatalf("LoadSkillBundle mismatch: err=%v blobs=%v", err, loaded.Blobs)
		}
		reads, err := tx.SkillReadEvents("r-root")
		if err != nil || len(reads) != 1 || reads[0].ContentDigest != blobDigest || reads[0].BundleDigest != resolved.Bundle.BundleDigest {
			t.Fatalf("SkillReadEvents = %+v, err=%v", reads, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Primary key mismatch in skill_bundles.body must fail closed.
	if err := db.Write(t.Context(), func(tx *Tx) error {
		return tx.exec(`UPDATE skill_bundles SET body = json_set(body, '$.bundle_digest', 'wrong-digest') WHERE bundle_digest=?`, resolved.Bundle.BundleDigest)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *Tx) error {
		_, err := tx.LoadSkillBundle(resolved.Bundle.BundleDigest)
		return err
	}); err == nil {
		t.Fatal("LoadSkillBundle accepted mismatched bundle_digest PK")
	}
}
