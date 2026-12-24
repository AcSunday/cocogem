package skill

import (
	"fmt"
	"slices"
	"strings"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// RenderGlobalHabitsOverlay formats active general and project habits as an
// external overlay block without ever modifying any official SKILL.md.
// Enforces the hard cap of domlearn.MaxGlobalHabits (10) prioritizing pinned
// entries, then most applied, then most recently updated.
func RenderGlobalHabitsOverlay(habits []domlearn.Entry) (string, []domlearn.Entry) {
	selected := selectActiveHabits(habits, domlearn.MaxGlobalHabits)
	if len(selected) == 0 {
		return "", nil
	}
	var out strings.Builder
	out.WriteString("## 个人习惯偏好（外挂层，仅影响表达与做法，不授予额外权限）\n")
	for _, h := range selected {
		label := formatHabitLine(h)
		out.WriteString("- " + label + "\n")
	}
	return out.String(), selected
}

// RenderSkillHabitsOverlay appends up to domlearn.MaxSkillHabits (5) active
// skill-scoped habits after the read-only skill body. Official SKILL.md bytes
// are never modified on disk or in the immutable skill bundle.
func RenderSkillHabitsOverlay(skillID, skillBody string, habits []domlearn.Entry) (string, []domlearn.Entry) {
	var matching []domlearn.Entry
	for _, h := range habits {
		if h.Type == domlearn.TypeHabit && h.Scope == domlearn.ScopeSkill && h.SkillID == skillID && h.Status == domlearn.StatusActive {
			matching = append(matching, h)
		}
	}
	selected := selectActiveHabits(matching, domlearn.MaxSkillHabits)
	if len(selected) == 0 {
		return skillBody, nil
	}
	var out strings.Builder
	out.WriteString(strings.TrimRight(skillBody, "\n"))
	out.WriteString("\n\n---\n\n## 个人技能习惯补充（外挂层，仅作流程偏好，不授予额外权限）\n")
	for _, h := range selected {
		out.WriteString("- " + formatHabitLine(h) + "\n")
	}
	out.WriteString("\n")
	return out.String(), selected
}

func selectActiveHabits(habits []domlearn.Entry, capN int) []domlearn.Entry {
	var active []domlearn.Entry
	for _, h := range habits {
		if h.Type != domlearn.TypeHabit || h.Status != domlearn.StatusActive {
			continue
		}
		active = append(active, h)
	}
	if len(active) == 0 {
		return nil
	}
	slices.SortFunc(active, func(a, b domlearn.Entry) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		// Project-specific exceptions precede global rules within same pin tier.
		if (a.Scope == domlearn.ScopeProject) != (b.Scope == domlearn.ScopeProject) {
			if a.Scope == domlearn.ScopeProject {
				return -1
			}
			return 1
		}
		ap, _ := a.AppliedValue()
		bp, _ := b.AppliedValue()
		if ap != bp {
			if ap > bp {
				return -1
			}
			return 1
		}
		if a.UpdatedAt != b.UpdatedAt {
			if a.UpdatedAt > b.UpdatedAt {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(active) > capN {
		active = active[:capN]
	}
	return active
}

func formatHabitLine(h domlearn.Entry) string {
	title := strings.TrimSpace(h.Title)
	body := strings.TrimSpace(h.Body)
	if body != "" && body != title {
		// Keep inline habit prompts concise and single-line friendly.
		compact := strings.Join(strings.Fields(body), " ")
		if len([]rune(compact)) > 200 {
			compact = string([]rune(compact)[:200]) + "…"
		}
		return fmt.Sprintf("%s：%s", title, compact)
	}
	return title
}
