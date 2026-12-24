package learningsvc

import (
	"context"
	"fmt"
	"strings"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// BuildEvidencePack constructs a deterministic, secret-redacted evidence packet
// strictly capped at domlearn.MaxEvidenceChars (30,000 chars) so the learner
// never scans the whole repository or blows through context budgets.
func (s *Service) BuildEvidencePack(ctx context.Context, sig domlearn.Signal) (string, []domlearn.Entry, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "触发类型: %s\n", sig.Kind)
	if sig.Summary != "" {
		fmt.Fprintf(&b, "触发内容: %s\n", sig.Summary)
	}
	if sig.Note != "" {
		fmt.Fprintf(&b, "补充说明: %s\n", sig.Note)
	}
	if sig.FailureKind != "" {
		fmt.Fprintf(&b, "失败分类: %s\n", sig.FailureKind)
	}
	if len(sig.RootTaskIDs) > 0 {
		fmt.Fprintf(&b, "关联任务数: %d\n", len(sig.RootTaskIDs))
	}

	if s.skills != nil {
		var ids []string
		for _, info := range s.skills.List() {
			ids = append(ids, info.ID)
		}
		if len(ids) > 0 {
			fmt.Fprintf(&b, "可用内置技能ID: %s\n", strings.Join(ids, ", "))
		}
	}

	// Include recent public, non-blind thread messages for grounding.
	if s.stateDB != nil && sig.ThreadID != "" {
		var msgText strings.Builder
		_ = s.stateDB.Read(ctx, func(tx *store.Tx) error {
			msgs, err := tx.ThreadRecentPublicMessages(sig.ThreadID, 8)
			if err != nil {
				return err
			}
			for _, m := range msgs {
				role := "用户"
				if m.Role == "assistant" {
					role = m.AgentName
					if role == "" {
						role = "助手"
					}
				}
				content := compactString(m.Content, 1500)
				fmt.Fprintf(&msgText, "[%s] %s\n", role, content)
			}
			return nil
		})
		if msgText.Len() > 0 {
			b.WriteString("\n近期公开对话片段:\n")
			b.WriteString(msgText.String())
		}
	}

	// Include relevant existing habits/memories so the model can detect conflicts,
	// promotions (observing -> active), or recurrences instead of duplicating.
	existing, _ := s.db.ListEntries(ctx, learningdb.ListFilter{
		WorkspaceID:           sig.WorkspaceID,
		IncludeGlobalAndSkill: true,
		Statuses: []domlearn.Status{
			domlearn.StatusActive,
			domlearn.StatusObserving,
			domlearn.StatusPullOnly,
			domlearn.StatusNeedsReview,
		},
	})
	if len(existing) > 25 {
		existing = existing[:25]
	}
	if len(existing) > 0 {
		b.WriteString("\n已有相关习惯与记忆（如冲突请输出 action=supersede 和 target_id；如再次复发请输出 action=recurrence 和 target_id；如与观察中习惯同类请输出 action=reinforce 和 target_id）:\n")
		for _, e := range existing {
			fmt.Fprintf(&b, "- id=%s type=%s scope=%s skill=%s status=%s title=%q\n", e.ID, e.Type, e.Scope, e.SkillID, e.Status, e.Title)
		}
	}

	dormant, _ := s.db.ListEntries(ctx, learningdb.ListFilter{
		WorkspaceID:           sig.WorkspaceID,
		IncludeGlobalAndSkill: true,
		Statuses:              []domlearn.Status{domlearn.StatusDormant},
	})
	if len(dormant) > 15 {
		dormant = dormant[:15]
	}
	if len(dormant) > 0 {
		b.WriteString("\n已撤销/禁止复学的规则（禁止再次创建相似规则）:\n")
		for _, e := range dormant {
			fmt.Fprintf(&b, "- type=%s scope=%s title=%q\n", e.Type, e.Scope, e.Title)
		}
	}

	redacted, _ := domlearn.RedactSecrets(b.String())
	runes := []rune(redacted)
	if len(runes) > domlearn.MaxEvidenceChars {
		redacted = string(runes[:domlearn.MaxEvidenceChars]) + "\n…（证据包已按上限裁剪）"
	}
	return redacted, existing, nil
}

func compactString(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func firstLineRunes(s string, maxRunes int) string {
	line := strings.TrimSpace(strings.SplitN(s, "\n", 2)[0])
	r := []rune(line)
	if len(r) <= maxRunes {
		return line
	}
	return string(r[:maxRunes]) + "…"
}
