package worktree

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

// Classify a frozen, single-parent Git change. Nothing the author writes in
// the title, plan, priority or explanation grants a lighter delivery policy.
func (m *Manager) AssessChange(ctx context.Context, root, base, head string) task.ChangeAssessment {
	result := task.ChangeAssessment{Reason: "unknown"}
	if root == "" || !fullGitOID.MatchString(base) || !fullGitOID.MatchString(head) {
		return result
	}
	// If the merge environment changes, a prior grant loses its effect.
	workflow, err := m.gitBinary(ctx, root, "--no-replace-objects", "ls-tree", "-r", "-z", base, "--", ".github/workflows", ".github/actions", ".gitlab-ci.yml", "Jenkinsfile", ".circleci", "azure-pipelines.yml", "buildkite.yml", "cloudbuild.yaml", "netlify.toml", "vercel.json")
	if err != nil {
		return result
	}
	result.WorkflowDigest = digest(string(workflow))
	parents, err := m.git(ctx, root, "--no-replace-objects", "rev-list", "--parents", "-1", head)
	if err != nil || parents != head+" "+base {
		result.Reason = "multiple_commits"
		return result
	}
	raw, err := m.gitBinary(ctx, root, "--no-replace-objects", "diff-tree", "-r", "-z", "--raw", "--no-abbrev", "--no-commit-id", "--no-renames", "--no-ext-diff", base, head)
	if err != nil {
		return result
	}
	records := bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0})
	if len(records) != 2 {
		result.Reason = "scope"
		return result
	}
	header := strings.Fields(string(records[0]))
	if len(header) != 5 || header[0] != ":100644" || header[1] != "100644" || header[4] != "M" {
		result.Reason = "file_type"
		return result
	}
	name := string(records[1])
	if !safePath.MatchString(name) || strings.Contains(name, "..") || protectedChange.MatchString(name) {
		result.Reason = "protected"
		return result
	}
	before, err := m.readAssessmentBlob(ctx, root, header[2])
	if err != nil {
		return result
	}
	after, err := m.readAssessmentBlob(ctx, root, header[3])
	if err != nil {
		return result
	}
	result.Category = classifiedEdit(name, before, after)
	if result.Category == task.ScopeRegressionTest {
		source := strings.TrimSuffix(name, "_test.go") + ".go"
		oid, err := m.git(ctx, root, "--no-replace-objects", "rev-parse", "--verify", base+":"+source)
		if err != nil || !fullGitOID.MatchString(oid) {
			result.Category = ""
		} else if original, err := m.readAssessmentBlob(ctx, root, oid); err == nil {
			result.AddedTest = safeExtraTest(before, after, original)
			if result.AddedTest == "" {
				result.Category = ""
			}
		} else {
			result.Category = ""
		}
	}
	if result.Category != "" {
		tree, err := m.git(ctx, root, "--no-replace-objects", "rev-parse", "--verify", base+"^{tree}")
		if err != nil || !fullGitOID.MatchString(tree) {
			result.Category = ""
		} else {
			result.BaseTreeOID = tree
		}
	}
	if result.Category == "" {
		result.Reason = "scope"
	} else {
		result.Reason = ""
	}
	return result
}

func (m *Manager) readAssessmentBlob(ctx context.Context, root, oid string) (string, error) {
	if !fullGitOID.MatchString(oid) {
		return "", errCandidateOwnership
	}
	size, err := m.git(ctx, root, "--no-replace-objects", "cat-file", "-s", oid)
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(size)
	if err != nil || n < 1 || n > 128<<10 {
		return "", fmt.Errorf("unsupported file size")
	}
	raw, err := m.gitBinary(ctx, root, "--no-replace-objects", "cat-file", "blob", oid)
	if err != nil || len(raw) != n || !utf8.Valid(raw) || bytes.ContainsRune(raw, 0) {
		return "", errCandidateOwnership
	}
	return string(raw), nil
}

var (
	safePath        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./-]*$`)
	protectedChange = regexp.MustCompile(`(?i)(auth|access|login|security|secrets?|passw|crypto|credentials?|token|safety|permi|privacy|sandbox|account|billing|money|wallet|price|payment|refund|checkout|settle|balance|trade|fund|transfer|withdraw|storage|persist|database|schema|migrat|contract|protocol|api|deploy|release|install|config|build|infra|core|bootstrap|dependency|vendor|generated|license|legal|consent|approval|delete|confirm|\.github|\.git/|权限|支付|金额|账户|密钥|隐私|资金|结算|交易|退款|删除|授权|发布|数据库|提交审批)`)
	// A single digit or negation may reverse a claim. Even one-character
	// edits in promises, terms or measurements stay out of unattended delivery.
	materialText       = regexp.MustCompile(`(?i)\pN|\b(no|not|nor|never|none|without|free|allowed?|required?|must|shall|cannot|may|can|only|terms|warranty|returns?|days?|guarantee|risk|deadline|enable[ds]?|disable[ds]?|true|false|always|deny|denied|block|limit|until|before|after)\b|n['’]t\b|[零一二三四五六七八九十百千万亿〇不无非未别勿禁可须应否准拒限免承诺费钱年月天日时分秒元%％]`)
	activeText         = regexp.MustCompile("(?i)[<>\x60{}$~\\\\\\[\\]@|=]|[:!][-a-zA-Z/]|https?://|www\\.|(^|\\n)[ \\t]*(---|\\+\\+\\+|\\.{3}|#|[0-9]+\\.|[-+*] |:)|[\\x00-\\x08\\x0b-\\x1f]|(npm|sudo|git|curl|pip|make|docker) ")
	displayPath        = regexp.MustCompile(`^(web/|app/|src/|ui/|frontend/).+\.module\.css$`)
	displayDeclaration = regexp.MustCompile(`^\s*(min-width\s*:\s*0(px)?|max-width\s*:\s*100%|overflow-wrap\s*:\s*(anywhere|break-word)|white-space\s*:\s*normal|word-break\s*:\s*(normal|break-word)|flex-wrap\s*:\s*wrap)\s*;\s*$`)
	displayPrevious    = regexp.MustCompile(`^\s*(min-width|max-width|overflow-wrap|white-space|word-break|flex-wrap)\s*:\s*[a-z0-9%-]+\s*;\s*$`)
)

// Only one small contiguous section can change. Lines are a ceiling on
// cost and scope, never a substitute for classifying what changed.
func editBlock(before, after string) (string, string, string) {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	prefix := strings.Join(a[:start], "\n")
	a, b = a[start:], b[start:]
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	return prefix, strings.Join(a, "\n"), strings.Join(b, "\n")
}

// Permit one letter inserted, removed, replaced, or a transposed pair
// inside a word. Whitespace, punctuation and the surrounding copy stay fixed.
func singleTypo(before, after string) bool {
	a, b := []rune(before), []rune(after)
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	j := 0
	for j < len(a)-i && j < len(b)-i && a[len(a)-1-j] == b[len(b)-1-j] {
		j++
	}
	left, right := a[i:len(a)-j], b[i:len(b)-j]
	if len(left) > 1 || len(right) > 1 {
		if len(left) != 2 || len(right) != 2 || left[0] != right[1] || left[1] != right[0] {
			return false
		}
	}
	if i == 0 && j == 0 || len(left)+len(right) == 0 || i+j < 3 {
		return false
	}
	for _, r := range string(left) + string(right) {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return i > 0 && unicode.IsLetter(a[i-1]) || j > 0 && unicode.IsLetter(a[len(a)-j])
}

func classifiedEdit(name, before, after string) string {
	if before == after || before == "" || after == "" || protectedChange.MatchString(name) {
		return ""
	}
	prefix, removed, added := editBlock(before, after)
	both := removed + "\n" + added
	if len(both) > 4096 || protectedChange.MatchString(both) || strings.TrimSpace(added) == "" || strings.ContainsAny(both, "\r\x00") {
		return ""
	}
	switch {
	case name == "README.md" || strings.HasPrefix(name, "docs/") && path.Ext(name) == ".md":
		if strings.TrimSpace(removed) == "" || len(both) > 1200 || activeText.MatchString(both) ||
			materialText.MatchString(both) || !singleTypo(removed, added) ||
			strings.HasPrefix(before, "---") || strings.HasPrefix(before, "+++") || strings.Count(prefix, "\x60\x60\x60")%2 != 0 || strings.Contains(prefix, "~~~") || strings.Contains(prefix, "<") || strings.Contains(prefix, "{") ||
			strings.Contains(prefix, "<!--") || strings.Contains(both, "    ") || strings.Contains(both, "\t") {
			return ""
		}
		return task.ScopeDocumentation
	case displayPath.MatchString(name):
		if strings.Count(both, "\n") > 4 || strings.Contains(prefix, "/*") && strings.LastIndex(prefix, "/*") > strings.LastIndex(prefix, "*/") {
			return ""
		}
		start := strings.LastIndex(prefix, "{")
		if start < 0 || start < strings.LastIndex(prefix, "}") {
			return ""
		}
		selector := prefix[strings.LastIndex(prefix[:start], "}")+1 : start]
		if !strings.HasPrefix(strings.TrimSpace(selector), ".") || strings.ContainsAny(selector, ",#:@>~*") || protectedChange.MatchString(selector) {
			return ""
		}
		if removed != "" && (!displayPrevious.MatchString(removed) || property(removed) != property(added)) {
			return ""
		}
		for line := range strings.SplitSeq(added, "\n") {
			if !displayDeclaration.MatchString(line) {
				return ""
			}
		}
		return task.ScopePresentation
	case strings.HasSuffix(name, "_test.go"):
		if strings.HasPrefix(after, before) {
			return task.ScopeRegressionTest
		}
	case strings.HasSuffix(name, ".go") && strings.Contains("/"+name, "/ui/"):
		if safeDisplayFix(before, after) {
			return task.ScopeLocalFix
		}
	}
	return ""
}

func property(line string) string {
	key, _, _ := strings.Cut(line, ":")
	return strings.TrimSpace(key)
}
