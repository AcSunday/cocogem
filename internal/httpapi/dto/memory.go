package dto

import "github.com/AcSunday/cocogem/internal/domain/memory"

type MemoryEntry memory.Entry
type MemoryProposal memory.Proposal
type MemoryDecision memory.Decision
type MemoryCorrection memory.Correction
type MemoryLearningSettings memory.LearningSettings
type MemoryPage memory.Page
type MemoryUse memory.Use

type MemoryUses struct {
	Items []memory.Use `json:"items"`
}
