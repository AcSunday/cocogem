package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPushUsesExactLeaseAndCannotRetarget(t *testing.T) {
	fx, proof, dir := deliveryFixture(t)
	ctx := t.Context()
	initial := PushRequest{Root: fx.repoRoot, RepoURL: fx.bareDir, Branch: proof.Branch, Head: proof.Head}
	// A lost response after a successful push can be reconciled with ls-remote.
	res, err := fx.manager.PushBranch(ctx, initial)
	if err != nil || res.HeadOID != proof.Head || res.Output != "" {
		t.Fatalf("repeated push: %+v %v", res, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "doc.md"), []byte("follow-up"), 0600); err != nil {
		t.Fatal(err)
	}
	next, err := fx.manager.CommitPRCandidate(ctx, proof.ExecutionID, proof.TaskID, "docs(app): refine example", true)
	if err != nil {
		t.Fatal(err)
	}
	update := initial
	update.Head, update.Previous = next.CommitOID, proof.Head
	if _, err := fx.manager.PushBranch(ctx, initial); !errors.Is(err, errRemoteChanged) {
		t.Fatalf("pushed moved local ref: %v", err)
	}
	ref := "refs/heads/" + proof.Branch
	other := runGitCmd(t, fx.bareDir, "rev-parse", "main")
	// Even a fast forward must not replace a branch advanced independently.
	runGitCmd(t, fx.bareDir, "update-ref", ref, other, proof.Head)
	if _, err := fx.manager.PushBranch(ctx, update); !errors.Is(err, errRemoteChanged) {
		t.Fatalf("stale lease: %v", err)
	}
	if got := runGitCmd(t, fx.bareDir, "rev-parse", ref); got != other {
		t.Fatalf("overwrote unrelated ref: %s", got)
	}
	if RemoteContainsDelivery(ctx, initial) {
		t.Fatal("local record was mistaken for remote confirmation")
	}
	sibling := t.TempDir()
	runGitCmd(t, sibling, "init", "--bare", "--initial-branch=main")
	runGitCmd(t, fx.repoRoot, "remote", "set-url", "--push", "origin", sibling)
	if _, err := fx.manager.PushBranch(ctx, update); !errors.Is(err, errRemoteChanged) {
		t.Fatalf("followed modified push URL: %v", err)
	}
	if refs := runGitCmd(t, sibling, "for-each-ref"); refs != "" {
		t.Fatalf("wrote to sibling: %s", refs)
	}
}

func TestDeliveryRetainsOfflineBranchForExplicitRetry(t *testing.T) {
	fx, proof, _ := deliveryFixture(t)
	req := PushRequest{Root: fx.repoRoot, RepoURL: fx.bareDir, Branch: proof.Branch, Head: proof.Head}
	offline := fx.bareDir + ".offline"
	if err := os.Rename(fx.bareDir, offline); err != nil {
		t.Fatal(err)
	}
	if RemoteContainsDelivery(t.Context(), req) {
		t.Fatal("reported a local tracking ref as a live remote")
	}
	if _, err := fx.manager.PushBranch(t.Context(), req); err == nil {
		t.Fatal("offline operation silently succeeded")
	}
	if err := os.Rename(offline, fx.bareDir); err != nil {
		t.Fatal(err)
	}
	if !RemoteContainsDelivery(t.Context(), req) {
		t.Fatal("failed to recover after reconnect")
	}
}
