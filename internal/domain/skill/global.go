package skill

// GlobalSkillItem describes one built-in skill unpacked into the runtime data
// directory alongside its three-way binary upgrade synchronization status.
type GlobalSkillItem struct {
	SkillID         string `json:"skill_id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Category        string `json:"category,omitempty"`
	Version         string `json:"version"`
	SyncState       string `json:"sync_state"` // current | customized | update_available | ignored | invalid | missing
	ModifiedLocally bool   `json:"modified_locally"`
	UpdateAvailable bool   `json:"update_available"`
	Ignored         bool   `json:"ignored"`
	LocalError      string `json:"local_error,omitempty"`
	HasBackup       bool   `json:"has_backup"`
	BackupAt        string `json:"backup_at,omitempty"`
	LocalContent    string `json:"local_content,omitempty"`
	OfficialDiff    string `json:"official_diff,omitempty"`
}

// CustomGlobalSkill describes one user-created global skill stored under the
// runtime data directory whose ID does not shadow a built-in skill.
type CustomGlobalSkill struct {
	SkillID     string `json:"skill_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category,omitempty"`
	Version     string `json:"version,omitempty"`
	Content     string `json:"content,omitempty"`
	LocalError  string `json:"local_error,omitempty"`
}

// GlobalSkillsOverview is the Settings -> Skills -> Advanced view over the
// global data directory layer and three-way official upgrade notifications.
type GlobalSkillsOverview struct {
	DataDir            string              `json:"data_dir"`
	PendingUpdateCount int                 `json:"pending_update_count"`
	Skills             []GlobalSkillItem   `json:"skills"`
	CustomSkills       []CustomGlobalSkill `json:"custom_skills"`
}
