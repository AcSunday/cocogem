package learningfs

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// rebuildIndexesLocked writes bounded (<= 200 lines) human-readable index files:
//   - habits/HABITS.md
//   - memories/MEMORY.md
//   - memories/projects/<ws-id>/MEMORY.md
func (s *Store) rebuildIndexesLocked() error {
	files, _, err := s.scanAllLocked()
	if err != nil {
		return err
	}
	var globalHabits []domlearn.Entry
	var globalMemories []domlearn.Entry
	projectMemories := map[string][]domlearn.Entry{}

	for _, f := range files {
		if f.Err != "" {
			continue
		}
		e := f.Entry
		if e.Status != domlearn.StatusActive && e.Status != domlearn.StatusNeedsReview {
			continue
		}
		if e.Type == domlearn.TypeHabit {
			if e.Scope == domlearn.ScopeGlobal || e.Scope == domlearn.ScopeSkill {
				globalHabits = append(globalHabits, e)
			}
			continue
		}
		if e.Scope == domlearn.ScopeProject {
			projectMemories[e.WorkspaceID] = append(projectMemories[e.WorkspaceID], e)
		} else {
			globalMemories = append(globalMemories, e)
		}
	}

	sortForIndex := func(items []domlearn.Entry) {
		slices.SortFunc(items, func(a, b domlearn.Entry) int {
			if a.Pinned != b.Pinned {
				if a.Pinned {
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
	}

	sortForIndex(globalHabits)
	sortForIndex(globalMemories)

	if err := writeBoundedIndex(
		filepath.Join(s.dataDir, "habits", "HABITS.md"),
		"# 个人习惯索引",
		globalHabits,
		func(e domlearn.Entry) string {
			scope := "通用"
			if e.Scope == domlearn.ScopeSkill {
				scope = "技能:" + e.SkillID
			}
			pin := ""
			if e.Pinned {
				pin = " [置顶]"
			}
			return fmt.Sprintf("- %s（%s）%s", oneLine(e.Title), scope, pin)
		},
	); err != nil {
		return err
	}

	if err := writeBoundedIndex(
		filepath.Join(s.dataDir, "memories", "MEMORY.md"),
		"# 全局记忆索引",
		globalMemories,
		func(e domlearn.Entry) string {
			return fmt.Sprintf("- %s", oneLine(e.Title))
		},
	); err != nil {
		return err
	}

	for wsID, entries := range projectMemories {
		sortForIndex(entries)
		dir := filepath.Join(s.dataDir, "memories", "projects", wsID)
		if err := ensureRealDir(dir); err != nil {
			return err
		}
		if err := writeBoundedIndex(
			filepath.Join(dir, "MEMORY.md"),
			"# 项目记忆索引",
			entries,
			func(e domlearn.Entry) string {
				return fmt.Sprintf("- %s", oneLine(e.Title))
			},
		); err != nil {
			return err
		}
	}

	// Also trim stale project MEMORY.md files for workspaces with zero active facts.
	projRoot := filepath.Join(s.dataDir, "memories", "projects")
	if entries, readErr := os.ReadDir(projRoot); readErr == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			wsID := entry.Name()
			if len(projectMemories[wsID]) == 0 {
				memPath := filepath.Join(projRoot, wsID, "MEMORY.md")
				_ = writeBoundedIndex(memPath, "# 项目记忆索引", nil, func(e domlearn.Entry) string { return "" })
			}
		}
	}
	return nil
}

func writeBoundedIndex(target, heading string, items []domlearn.Entry, format func(domlearn.Entry) string) error {
	lines := []string{heading, ""}
	if len(items) == 0 {
		lines = append(lines, "（暂无常驻条目）")
	} else {
		// Reserve 1 line for truncation notice if needed so total lines <= MaxIndexLines.
		maxItems := domlearn.MaxIndexLines - len(lines) - 1
		if len(items) <= domlearn.MaxIndexLines-len(lines) {
			maxItems = len(items)
		}
		for i := 0; i < maxItems; i++ {
			lines = append(lines, format(items[i]))
		}
		if len(items) > maxItems {
			lines = append(lines, fmt.Sprintf("… 其余 %d 条详见同目录 topics/ 或通过搜索查看", len(items)-maxItems))
		}
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := ensureRealDir(filepath.Dir(target)); err != nil {
		return err
	}
	return writeFileAtomic(target, []byte(content))
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
