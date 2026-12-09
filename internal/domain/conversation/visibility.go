package conversation

import (
	"slices"
	"strings"
)

// Audience controls which thread members may observe one message, step, source
// or artifact. Empty string is legacy/default public visibility.
const (
	AudiencePublic  = "public"
	AudiencePrivate = "private"
	AudienceBlind   = "blind"
)

// AudienceMeta captures the server-enforced member visibility boundary of a
// single timeline record. Human users always observe the full thread timeline.
type AudienceMeta struct {
	Audience     string   `json:"audience,omitempty"`
	VisibleTo    []string `json:"visible_to,omitempty"`
	BlindBatchID string   `json:"blind_batch_id,omitempty"`
	UnsealedAt   string   `json:"unsealed_at,omitempty"`
}

// ValidAudience reports whether value is an accepted audience value (empty maps
// to public for backward compatibility).
func ValidAudience(value string) bool {
	return value == "" || value == AudiencePublic || value == AudiencePrivate || value == AudienceBlind
}

// NormalizeVisibleTo trims, deduplicates and deterministically sorts member IDs.
func NormalizeVisibleTo(ids ...string) []string {
	cleaned := make([]string, 0, len(ids))
	for _, id := range ids {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	slices.Sort(cleaned)
	return slices.Compact(cleaned)
}

// NormalizedAudience returns the effective audience, treating empty as public.
func (a AudienceMeta) NormalizedAudience() string {
	if a.Audience == "" {
		return AudiencePublic
	}
	return a.Audience
}

// IsUnsealed reports whether a blind record has been unsealed for thread-wide
// visibility.
func (a AudienceMeta) IsUnsealed() bool {
	return a.NormalizedAudience() == AudienceBlind && strings.TrimSpace(a.UnsealedAt) != ""
}

// IsRestricted reports whether this record is currently restricted to a subset
// of members (private or still-sealed blind).
func (a AudienceMeta) IsRestricted() bool {
	switch a.NormalizedAudience() {
	case AudiencePublic:
		return false
	case AudienceBlind:
		return !a.IsUnsealed()
	default:
		return true
	}
}

// VisibleToMember enforces hard server-side member projection. Unknown
// audiences fail closed.
func (a AudienceMeta) VisibleToMember(memberID string) bool {
	switch a.NormalizedAudience() {
	case AudiencePublic:
		return true
	case AudienceBlind:
		if a.IsUnsealed() {
			return true
		}
		return memberID != "" && slices.Contains(a.VisibleTo, memberID)
	case AudiencePrivate:
		return memberID != "" && slices.Contains(a.VisibleTo, memberID)
	default:
		return false
	}
}

// CanFlowTo reports whether content with audience a may be forwarded into a
// downstream step or message with audience target without widening visibility
// or converting a permanently private record into an auto-unsealing blind one.
func (a AudienceMeta) CanFlowTo(target AudienceMeta) bool {
	if !a.IsRestricted() {
		return true
	}
	if !target.IsRestricted() {
		return false
	}
	if len(target.VisibleTo) == 0 {
		return false
	}
	switch a.NormalizedAudience() {
	case AudiencePrivate:
		// Permanently private content must never flow into an auto-unsealing blind step.
		if target.NormalizedAudience() != AudiencePrivate {
			return false
		}
	case AudienceBlind:
		// Sealed blind content may flow only into a private target or a still-sealed
		// blind step within the exact same blind batch.
		if target.NormalizedAudience() == AudienceBlind {
			if a.BlindBatchID == "" || target.BlindBatchID != a.BlindBatchID {
				return false
			}
		} else if target.NormalizedAudience() != AudiencePrivate {
			return false
		}
	default:
		return false
	}
	for _, id := range target.VisibleTo {
		if !slices.Contains(a.VisibleTo, id) {
			return false
		}
	}
	return true
}
