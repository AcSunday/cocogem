package learningfs

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

const settingsFilename = "learning-settings.json"

type persistedSettings struct {
	AutoLearningDisabled  bool   `json:"auto_learning_disabled,omitempty"`
	LearnerAgentID        string `json:"learner_agent_id,omitempty"`
	DailyTokenLimit       int    `json:"daily_token_limit"`
	CustomDailyTokenLimit int    `json:"custom_daily_token_limit,omitempty"` // legacy read compatibility
	EmbeddingEnabled      bool   `json:"embedding_enabled,omitempty"`
	EmbeddingEndpoint     string `json:"embedding_endpoint,omitempty"`
	EmbeddingModel        string `json:"embedding_model,omitempty"`
	EmbeddingAPIKey       string `json:"embedding_api_key,omitempty"`
}

// LoadSettings reads device-wide learning preferences outside learning.sqlite
// so deleting the SQLite index never loses user settings.
func (s *Store) LoadSettings() (domlearn.LearningSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(s.dataDir, settingsFilename))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domlearn.DefaultSettings(), nil
		}
		return domlearn.DefaultSettings(), err
	}
	var p persistedSettings
	if err := json.Unmarshal(raw, &p); err != nil {
		return domlearn.DefaultSettings(), nil
	}
	limit := p.DailyTokenLimit
	if limit <= 0 && p.CustomDailyTokenLimit > 0 {
		limit = p.CustomDailyTokenLimit
	}
	return domlearn.LearningSettings{
		AutoLearningDisabled: p.AutoLearningDisabled,
		LearnerAgentID:       p.LearnerAgentID,
		DailyTokenLimit:      max(0, limit),
		Embedding: domlearn.EmbeddingConfig{
			Enabled:   p.EmbeddingEnabled,
			Endpoint:  p.EmbeddingEndpoint,
			Model:     p.EmbeddingModel,
			APIKey:    p.EmbeddingAPIKey,
			HasAPIKey: p.EmbeddingAPIKey != "",
		},
	}, nil
}

// SaveSettings atomically persists device-wide learning preferences with 0600 mode.
func (s *Store) SaveSettings(settings domlearn.LearningSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := persistedSettings{
		AutoLearningDisabled: settings.AutoLearningDisabled,
		LearnerAgentID:       settings.LearnerAgentID,
		DailyTokenLimit:      max(0, settings.DailyTokenLimit),
		EmbeddingEnabled:     settings.Embedding.Enabled,
		EmbeddingEndpoint:    settings.Embedding.Endpoint,
		EmbeddingModel:       settings.Embedding.Model,
		EmbeddingAPIKey:      settings.Embedding.APIKey,
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dataDir, settingsFilename), append(raw, '\n'))
}
