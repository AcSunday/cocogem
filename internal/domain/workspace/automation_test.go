package workspace

import (
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

func TestAutomaticDeliveryNeverInheritsWorkspaceOrSiblingGrants(t *testing.T) {
	hash := strings.Repeat("a", 64)
	g := RepositoryGrant{RepoURL: "git@github.com:org/project.git", BaseBranch: "main", Categories: []string{task.ScopeDocumentation}, AutoPush: true, AutoAccept: true, AutoMerge: true, WorkflowDigest: hash, EffectsConfirmed: true}
	a := &task.ChangeAssessment{WorkflowDigest: hash, Category: task.ScopeDocumentation}
	p := &DeliveryAutomationPolicy{Repositories: []RepositoryGrant{g}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, allowed := p.Grant(g.RepoURL, g.BaseBranch, a); !allowed {
		t.Fatal("explicit scoped permission denied")
	}
	if p.ReportsEnabled() {
		t.Fatal("repo grant enables reports")
	}
	var none *DeliveryAutomationPolicy
	if _, ok := none.Grant(g.RepoURL, g.BaseBranch, a); ok || none.ReportsEnabled() {
		t.Fatal("default permission")
	}
	for _, c := range []struct {
		repo, branch string
		assessment   *task.ChangeAssessment
	}{
		{g.RepoURL, "next", a}, {"git@github.com:org/sibling.git", "main", a}, {g.RepoURL, "main", nil},
		{g.RepoURL, "main", &task.ChangeAssessment{WorkflowDigest: hash, Category: task.ScopePresentation}},
		{g.RepoURL, "main", &task.ChangeAssessment{WorkflowDigest: hash, Category: task.ScopeDocumentation, Reason: "unknown"}},
		{g.RepoURL, "main", &task.ChangeAssessment{WorkflowDigest: strings.Repeat("1", 64), Category: task.ScopeDocumentation}},
	} {
		if _, ok := p.Grant(c.repo, c.branch, c.assessment); ok {
			t.Errorf("implicit scope: %+v", c)
		}
	}
	p.Paused = true
	p.AcceptReports = true
	if _, ok := p.Grant(g.RepoURL, g.BaseBranch, a); ok || p.ReportsEnabled() {
		t.Fatal("pause ineffective")
	}
	p.Paused = false
	p.Repositories[0].Paused = true
	if _, ok := p.Grant(g.RepoURL, g.BaseBranch, a); ok || !p.ReportsEnabled() {
		t.Fatal("repository pause changed unrelated permissions")
	}
	different := g
	different.Categories = []string{task.ScopePresentation}
	different.AutoMerge = false
	p.Repositories = []RepositoryGrant{g, different}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	presentation := &task.ChangeAssessment{Category: task.ScopePresentation, WorkflowDigest: hash}
	if v, ok := p.Grant(g.RepoURL, g.BaseBranch, presentation); !ok || v.AutoMerge {
		t.Fatal("action spilled to another category")
	}
	p.Repositories = []RepositoryGrant{g, g}
	if p.Validate() == nil {
		t.Fatal("ambiguous duplicate allowed")
	}
	for _, change := range []func(*RepositoryGrant){
		func(r *RepositoryGrant) { r.BaseBranch = "*" },
		func(r *RepositoryGrant) { r.RepoURL = "https://token@github.com/org/repo" },
		func(r *RepositoryGrant) { r.RepoURL = "http://example.com/org/repo" },
		func(r *RepositoryGrant) { r.Categories = []string{"*"} },
		func(r *RepositoryGrant) { r.Categories = []string{task.ScopeReport} },
		func(r *RepositoryGrant) { r.AutoAccept = false },
		func(r *RepositoryGrant) { r.AutoPush = false },
		func(r *RepositoryGrant) { r.EffectsConfirmed = false },
		func(r *RepositoryGrant) { r.WorkflowDigest = "" },
	} {
		x := g
		change(&x)
		p.Repositories = []RepositoryGrant{x}
		if p.Validate() == nil {
			t.Errorf("invalid permission: %+v", x)
		}
		if _, ok := p.Grant(x.RepoURL, x.BaseBranch, a); ok {
			t.Error("invalid permission matched")
		}
	}
}
