package skill

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
)

const (
	syncStateFile = ".cocogem-sync.json"
	backupDirName = ".backups"
)

type syncRecord struct {
	SyncedOfficialDigest  string `json:"synced_official_digest"`
	IgnoredOfficialDigest string `json:"ignored_official_digest,omitempty"`
	HasBackup             bool   `json:"has_backup,omitempty"`
	BackupAt              string `json:"backup_at,omitempty"`
	UpdatedAt             string `json:"updated_at"`
}

// GlobalSyncManager reconciles unpacked official built-in skills under
// dataDir/skills without touching state.sqlite schema or overwriting user edits.
// Sync metadata and backups live in dot-prefixed entries ignored by ValidID.
type GlobalSyncManager struct {
	mu     sync.Mutex
	skills *Registry
}

// NewGlobalSyncManager creates a manager bound to reg.
func NewGlobalSyncManager(reg *Registry) *GlobalSyncManager {
	return &GlobalSyncManager{skills: reg}
}

// DataDir returns the managed global skills directory path.
func (m *GlobalSyncManager) DataDir() string {
	if m == nil || m.skills == nil {
		return ""
	}
	return m.skills.DataDir()
}

// Sync performs three-way reconciliation between compiled official built-ins
// and dataDir/skills:
//  1. Missing locally & no sync row: unpack atomically.
//  2. Present locally & no sync row: adopt digest if identical, else flag update_available.
//  3. Unmodified locally & official changed: silently update atomically.
//  4. Modified locally & official unchanged: leave untouched (customized).
//  5. Modified locally & official changed: never overwrite; mark ignored or update_available.
//  6. Missing/invalid after prior sync: leave untouched and report error for explicit restore.
func (m *GlobalSyncManager) Sync() (domskill.GlobalSkillsOverview, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.syncLocked()
}

func (m *GlobalSyncManager) syncLocked() (domskill.GlobalSkillsOverview, error) {
	out := domskill.GlobalSkillsOverview{
		Skills:       []domskill.GlobalSkillItem{},
		CustomSkills: []domskill.CustomGlobalSkill{},
	}
	if m == nil || m.skills == nil {
		return out, nil
	}
	dataDir := m.skills.DataDir()
	out.DataDir = dataDir
	officialList := m.skills.officialInfos()
	if dataDir == "" {
		for _, info := range officialList {
			officialMD, _ := m.skills.ReadOfficial(info.ID)
			out.Skills = append(out.Skills, domskill.GlobalSkillItem{
				SkillID:      info.ID,
				Name:         info.Name,
				Description:  info.Description,
				Category:     info.Category,
				Version:      info.Version,
				SyncState:    "current",
				LocalContent: officialMD,
			})
		}
		return out, nil
	}
	if err := ensureRealDir(dataDir); err != nil {
		return out, err
	}
	syncRows, err := m.loadState(dataDir)
	if err != nil {
		return out, err
	}
	dirty := false
	builtinIDs := map[string]bool{}
	for _, info := range officialList {
		id := info.ID
		builtinIDs[id] = true
		officialRes, ok := m.skills.OfficialSkillResources(id)
		if !ok {
			continue
		}
		officialDigest := m.skills.OfficialSkillContentDigest(id)
		officialMD := strings.ReplaceAll(officialRes["SKILL.md"], "\r\n", "\n")
		row, hasRow := syncRows[id]
		local := InspectLocalSkill(dataDir, id)
		hasBackup := row.HasBackup && backupExists(dataDir, id)

		item := domskill.GlobalSkillItem{
			SkillID:     id,
			Name:        info.Name,
			Description: info.Description,
			Category:    info.Category,
			Version:     info.Version,
			HasBackup:   hasBackup,
			BackupAt:    row.BackupAt,
		}
		if !hasBackup {
			item.BackupAt = ""
		}

		switch {
		case !hasRow && !local.Exists:
			if err := UnpackOfficialSkill(dataDir, id, officialRes); err != nil {
				item.SyncState = "invalid"
				item.LocalError = err.Error()
			} else {
				syncRows[id] = syncRecord{
					SyncedOfficialDigest: officialDigest,
					UpdatedAt:            domid.Now(),
				}
				dirty = true
				item.SyncState = "current"
				item.LocalContent = officialMD
			}
		case !hasRow && local.Exists && !local.Valid:
			item.SyncState = "invalid"
			item.LocalError = local.Err
			item.LocalContent = local.RawSkillMD
		case !hasRow && local.Exists && local.Valid && local.Digest == officialDigest:
			syncRows[id] = syncRecord{
				SyncedOfficialDigest: officialDigest,
				UpdatedAt:            domid.Now(),
			}
			dirty = true
			item.SyncState = "current"
			item.LocalContent = local.RawSkillMD
		case !hasRow && local.Exists && local.Valid:
			syncRows[id] = syncRecord{
				SyncedOfficialDigest: "",
				UpdatedAt:            domid.Now(),
			}
			dirty = true
			item.SyncState = "update_available"
			item.ModifiedLocally = true
			item.UpdateAvailable = true
			item.LocalContent = local.RawSkillMD
			item.OfficialDiff = domskill.UnifiedDiff(id+" (local)", id+" (official)", local.RawSkillMD, officialMD)
			out.PendingUpdateCount++
		case hasRow && !local.Exists:
			item.SyncState = "missing"
			item.LocalError = "本地技能文件缺失，可点击「应用官方更新」重新恢复。"
		case hasRow && !local.Valid:
			item.SyncState = "invalid"
			item.LocalError = local.Err
			item.LocalContent = local.RawSkillMD
		case hasRow && local.Digest == row.SyncedOfficialDigest && officialDigest != row.SyncedOfficialDigest:
			if err := UnpackOfficialSkill(dataDir, id, officialRes); err != nil {
				item.SyncState = "invalid"
				item.LocalError = err.Error()
				item.LocalContent = local.RawSkillMD
			} else {
				row.SyncedOfficialDigest = officialDigest
				row.IgnoredOfficialDigest = ""
				row.UpdatedAt = domid.Now()
				syncRows[id] = row
				dirty = true
				item.SyncState = "current"
				item.LocalContent = officialMD
			}
		case hasRow && local.Digest == officialDigest:
			item.SyncState = "current"
			item.LocalContent = local.RawSkillMD
			if row.SyncedOfficialDigest != officialDigest || row.IgnoredOfficialDigest != "" {
				row.SyncedOfficialDigest = officialDigest
				row.IgnoredOfficialDigest = ""
				row.UpdatedAt = domid.Now()
				syncRows[id] = row
				dirty = true
			}
		case hasRow && row.SyncedOfficialDigest == officialDigest:
			item.SyncState = "customized"
			item.ModifiedLocally = true
			item.LocalContent = local.RawSkillMD
		default:
			item.ModifiedLocally = true
			item.UpdateAvailable = true
			item.LocalContent = local.RawSkillMD
			item.OfficialDiff = domskill.UnifiedDiff(id+" (local)", id+" (official)", local.RawSkillMD, officialMD)
			if row.IgnoredOfficialDigest == officialDigest {
				item.SyncState = "ignored"
				item.Ignored = true
			} else {
				item.SyncState = "update_available"
				out.PendingUpdateCount++
			}
		}

		if local.Valid {
			item.Name = local.Info.Name
			item.Description = local.Info.Description
			item.Category = local.Info.Category
		}
		out.Skills = append(out.Skills, item)
	}

	if dirty {
		if err := m.saveState(dataDir, syncRows); err != nil {
			return out, err
		}
	}

	for _, cs := range InspectCustomGlobalSkills(dataDir, builtinIDs) {
		out.CustomSkills = append(out.CustomSkills, domskill.CustomGlobalSkill{
			SkillID:     cs.SkillID,
			Name:        cs.Info.Name,
			Description: cs.Info.Description,
			Category:    cs.Info.Category,
			Version:     cs.Info.Version,
			Content:     cs.RawSkillMD,
			LocalError:  cs.Err,
		})
	}
	return out, nil
}

// SaveGlobalSkill validates and writes a built-in override or custom global skill.
func (m *GlobalSyncManager) SaveGlobalSkill(skillID, content string) (domskill.GlobalSkillsOverview, error) {
	dataDir := m.DataDir()
	if dataDir == "" {
		return domskill.GlobalSkillsOverview{}, errors.New("全局技能目录未启用")
	}
	skillID = strings.TrimSpace(skillID)
	if !validID(skillID) || skillID == SharedSkillID {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("无效的技能标识 %q（仅支持小写字母、数字和连字符）", skillID)
	}
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	if err := ValidateSkillBody(skillID, norm, false); err != nil {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("技能内容校验失败：%w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.skills.HasBuiltin(skillID) {
		local := InspectLocalSkill(dataDir, skillID)
		if local.Exists && local.RawSkillMD != "" && local.RawSkillMD != norm {
			if err := m.saveBackup(dataDir, skillID, local.RawSkillMD); err != nil {
				return domskill.GlobalSkillsOverview{}, err
			}
		}
	}
	if err := WriteLocalSkillFile(dataDir, skillID, norm); err != nil {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("写入全局技能失败：%w", err)
	}
	return m.syncLocked()
}

// ApplyOfficial backs up the current local skill (when it differs from official)
// and atomically unpacks the binary's official resources.
func (m *GlobalSyncManager) ApplyOfficial(skillID string) (domskill.GlobalSkillsOverview, error) {
	dataDir := m.DataDir()
	if dataDir == "" {
		return domskill.GlobalSkillsOverview{}, errors.New("全局技能目录未启用")
	}
	skillID = strings.TrimSpace(skillID)
	officialRes, ok := m.skills.OfficialSkillResources(skillID)
	if !ok {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("技能 %q 不是内置技能", skillID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	officialMD := strings.ReplaceAll(officialRes["SKILL.md"], "\r\n", "\n")
	local := InspectLocalSkill(dataDir, skillID)
	savedBackup := false
	if local.Exists && local.RawSkillMD != "" && local.RawSkillMD != officialMD {
		if err := m.saveBackup(dataDir, skillID, local.RawSkillMD); err != nil {
			return domskill.GlobalSkillsOverview{}, err
		}
		savedBackup = true
	}
	if err := UnpackOfficialSkill(dataDir, skillID, officialRes); err != nil {
		return domskill.GlobalSkillsOverview{}, err
	}
	syncRows, err := m.loadState(dataDir)
	if err != nil {
		return domskill.GlobalSkillsOverview{}, err
	}
	row := syncRows[skillID]
	row.SyncedOfficialDigest = m.skills.OfficialSkillContentDigest(skillID)
	row.IgnoredOfficialDigest = ""
	if savedBackup {
		row.HasBackup = true
		row.BackupAt = domid.Now()
	}
	row.UpdatedAt = domid.Now()
	syncRows[skillID] = row
	if err := m.saveState(dataDir, syncRows); err != nil {
		return domskill.GlobalSkillsOverview{}, err
	}
	return m.syncLocked()
}

// IgnoreUpdate suppresses upgrade notices until the official binary changes again.
func (m *GlobalSyncManager) IgnoreUpdate(skillID string) (domskill.GlobalSkillsOverview, error) {
	dataDir := m.DataDir()
	if dataDir == "" {
		return domskill.GlobalSkillsOverview{}, errors.New("全局技能目录未启用")
	}
	skillID = strings.TrimSpace(skillID)
	if !m.skills.HasBuiltin(skillID) {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("技能 %q 不是内置技能", skillID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	syncRows, err := m.loadState(dataDir)
	if err != nil {
		return domskill.GlobalSkillsOverview{}, err
	}
	row := syncRows[skillID]
	row.IgnoredOfficialDigest = m.skills.OfficialSkillContentDigest(skillID)
	row.UpdatedAt = domid.Now()
	syncRows[skillID] = row
	if err := m.saveState(dataDir, syncRows); err != nil {
		return domskill.GlobalSkillsOverview{}, err
	}
	return m.syncLocked()
}

// RestoreBackup swaps the saved backup back onto disk while backing up the
// replaced content so restore remains reversible.
func (m *GlobalSyncManager) RestoreBackup(skillID string) (domskill.GlobalSkillsOverview, error) {
	dataDir := m.DataDir()
	if dataDir == "" {
		return domskill.GlobalSkillsOverview{}, errors.New("全局技能目录未启用")
	}
	skillID = strings.TrimSpace(skillID)
	if !m.skills.HasBuiltin(skillID) {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("技能 %q 不是内置技能", skillID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	backupPath := filepath.Join(dataDir, backupDirName, skillID+".md")
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domskill.GlobalSkillsOverview{}, fmt.Errorf("技能 %q 没有可恢复的备份", skillID)
		}
		return domskill.GlobalSkillsOverview{}, err
	}
	backupContent := strings.ReplaceAll(string(raw), "\r\n", "\n")
	prev := InspectLocalSkill(dataDir, skillID)
	if err := WriteLocalSkillFile(dataDir, skillID, backupContent); err != nil {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("恢复备份失败：%w", err)
	}
	if prev.Exists && prev.RawSkillMD != "" && prev.RawSkillMD != backupContent {
		if err := m.saveBackup(dataDir, skillID, prev.RawSkillMD); err != nil {
			return domskill.GlobalSkillsOverview{}, err
		}
	}
	return m.syncLocked()
}

// DeleteCustomSkill removes a user-created global skill, refusing built-ins.
func (m *GlobalSyncManager) DeleteCustomSkill(skillID string) (domskill.GlobalSkillsOverview, error) {
	dataDir := m.DataDir()
	if dataDir == "" {
		return domskill.GlobalSkillsOverview{}, errors.New("全局技能目录未启用")
	}
	skillID = strings.TrimSpace(skillID)
	if m.skills.HasBuiltin(skillID) || skillID == SharedSkillID {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("不允许删除内置技能 %q", skillID)
	}
	if !validID(skillID) {
		return domskill.GlobalSkillsOverview{}, fmt.Errorf("无效的技能标识 %q", skillID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := DeleteCustomSkillDir(dataDir, skillID); err != nil {
		return domskill.GlobalSkillsOverview{}, err
	}
	return m.syncLocked()
}

func (m *GlobalSyncManager) loadState(dataDir string) (map[string]syncRecord, error) {
	out := map[string]syncRecord{}
	raw, err := os.ReadFile(filepath.Join(dataDir, syncStateFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		// Corrupted sync metadata is isolated; re-adopt safely without overwriting files.
		return map[string]syncRecord{}, nil
	}
	return out, nil
}

func (m *GlobalSyncManager) saveState(dataDir string, rows map[string]syncRecord) error {
	if err := ensureRealDir(dataDir); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dataDir, syncStateFile), append(raw, '\n'))
}

func (m *GlobalSyncManager) saveBackup(dataDir, skillID, content string) error {
	backupDir := filepath.Join(dataDir, backupDirName)
	if err := ensureRealDir(backupDir); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(backupDir, skillID+".md"), []byte(content)); err != nil {
		return err
	}
	rows, err := m.loadState(dataDir)
	if err != nil {
		return err
	}
	row := rows[skillID]
	row.HasBackup = true
	row.BackupAt = domid.Now()
	row.UpdatedAt = domid.Now()
	rows[skillID] = row
	return m.saveState(dataDir, rows)
}

func backupExists(dataDir, skillID string) bool {
	info, err := os.Lstat(filepath.Join(dataDir, backupDirName, skillID+".md"))
	return err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular()
}
