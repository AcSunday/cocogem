package learningsvc

import (
	"context"

	domskill "github.com/AcSunday/cocogem/internal/domain/skill"
)

// GetGlobalSkills reconciles and returns the global unpacked built-in skills overview.
func (s *Service) GetGlobalSkills(_ context.Context) (domskill.GlobalSkillsOverview, error) {
	return s.skillSync.Sync()
}

// SaveGlobalSkill validates and writes a built-in override or custom global skill.
func (s *Service) SaveGlobalSkill(_ context.Context, skillID, content string) (domskill.GlobalSkillsOverview, error) {
	return s.skillSync.SaveGlobalSkill(skillID, content)
}

// ApplyOfficialGlobalSkill backs up local changes and applies the official binary version.
func (s *Service) ApplyOfficialGlobalSkill(_ context.Context, skillID string) (domskill.GlobalSkillsOverview, error) {
	return s.skillSync.ApplyOfficial(skillID)
}

// IgnoreOfficialGlobalSkillUpdate suppresses upgrade prompts until the official binary changes again.
func (s *Service) IgnoreOfficialGlobalSkillUpdate(_ context.Context, skillID string) (domskill.GlobalSkillsOverview, error) {
	return s.skillSync.IgnoreUpdate(skillID)
}

// RestoreGlobalSkillBackup restores the previously backed-up skill version.
func (s *Service) RestoreGlobalSkillBackup(_ context.Context, skillID string) (domskill.GlobalSkillsOverview, error) {
	return s.skillSync.RestoreBackup(skillID)
}

// DeleteCustomGlobalSkill deletes a user-created global skill (refusing built-ins).
func (s *Service) DeleteCustomGlobalSkill(_ context.Context, skillID string) (domskill.GlobalSkillsOverview, error) {
	return s.skillSync.DeleteCustomSkill(skillID)
}

// GlobalSkillsDir returns the path to $COCOGEM_DATA_DIR/skills.
func (s *Service) GlobalSkillsDir() string {
	return s.skillSync.DataDir()
}
