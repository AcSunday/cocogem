package memorysvc

import (
	"database/sql"
	"errors"
	"slices"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func binding(tx *sqlite.Tx, w string) (string, error) {
	ws, err := tx.Workspace(w)
	if err != nil {
		return "", err
	}
	return id.ContentDigestJSON([]string{"memory-binding-v1", w, ws.Root, ws.RepoURL, ws.BaseBranch}), nil
}

func activeMember(tx *sqlite.Tx, w, a string) error {
	m, err := tx.WorkspaceAgent(w, a)
	if err != nil {
		return err
	}
	if m.Disabled {
		return sqlite.ErrNotFound
	}
	return nil
}

// The user's explicit statement stands on its own. An excerpt remains
// dependent on the exact source bytes and the producer's live disclosure.
func sourceDigest(tx *sqlite.Tx, e memory.Entry) (string, error) {
	if e.SourceMessageID == "" && e.SourceThreadID == "" {
		return "", nil
	}
	if e.SourceMessageID == "" || e.SourceThreadID == "" || e.Scope == "user" {
		return "", sqlite.ErrNotFound
	}
	forgotten, err := tx.ForgottenMemorySource(e.SourceThreadID, e.SourceMessageID)
	if err != nil {
		return "", err
	}
	if forgotten {
		return "", sqlite.ErrNotFound
	}
	th, err := tx.Thread(e.SourceThreadID)
	if err != nil {
		return "", err
	}
	if th.Internal || th.WorkspaceID != e.WorkspaceID {
		return "", sqlite.ErrNotFound
	}
	m, err := tx.MessageMeta(e.SourceMessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", sqlite.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if m.ThreadID != th.ID || m.ID != e.SourceMessageID || m.ContentBytes == 0 ||
		m.Status != "completed" ||
		(m.Audience != "" && m.Audience != conversation.AudiencePublic) || m.BlindBatchID != "" || len(m.VisibleTo) > 0 {
		return "", sqlite.ErrNotFound
	}
	run, err := tx.Run(m.RunID)
	if err != nil {
		return "", err
	}
	if run.ThreadID != th.ID || run.WorkspaceID != e.WorkspaceID {
		return "", sqlite.ErrNotFound
	}
	var exposure string
	switch m.Role {
	case "user":
		if m.AgentID != "" || m.AttemptID != "" {
			return "", sqlite.ErrNotFound
		}
	case "assistant":
		exposure, err = replyProof(tx, run, m)
		if err != nil {
			return "", err
		}
	default:
		return "", sqlite.ErrNotFound
	}
	digest, _, _, err := tx.MessageDigest(m.ID)
	if err != nil {
		return "", err
	}
	return id.ContentDigestJSON([]string{"message-v1", m.ThreadID, m.ID, m.RunID, m.StepID, m.AttemptID, m.Role, digest, exposure}), nil
}

func validSource(tx *sqlite.Tx, m sqlite.MemoryRecord) error {
	digest, err := sourceDigest(tx, m.Entry)
	if err != nil {
		return err
	}
	if digest != m.SourceDigest {
		return sqlite.ErrNotFound
	}
	return nil
}

func authorizedBindings(tx *sqlite.Tx, m sqlite.MemoryRecord) error {
	for w, b := range m.Bindings {
		current, err := binding(tx, w)
		if err != nil {
			return err
		}
		if b != current {
			return sqlite.ErrNotFound
		}
		for _, a := range m.RecipientIDs {
			if err := activeMember(tx, w, a); err != nil {
				return err
			}
			ok, err := tx.MemoryRecipient(m.ID, m.Revision, w, a)
			if err != nil {
				return err
			}
			if !ok {
				return sqlite.ErrNotFound
			}
		}
	}
	return validSource(tx, m)
}

func captureBindings(tx *sqlite.Tx, w string, p *memory.Proposal) (map[string]string, error) {
	workspaces := []string{w}
	switch p.Scope {
	case "user":
		if w != "" || len(p.WorkspaceIDs) == 0 || len(p.RecipientIDs) == 0 || p.MemberID != "" || p.SourceMessageID != "" || p.SourceThreadID != "" {
			return nil, errors.New("用户记忆需单独撰写并明确选择接收项目和成员")
		}
		workspaces = p.WorkspaceIDs
	case "workspace":
		if w == "" || len(p.WorkspaceIDs) != 0 || p.MemberID != "" {
			return nil, errors.New("项目记忆只能指定当前项目成员")
		}
		if len(p.RecipientIDs) == 0 {
			members, err := tx.Agents(w)
			if err != nil {
				return nil, err
			}
			for _, a := range members {
				if !a.Disabled {
					p.RecipientIDs = append(p.RecipientIDs, a.ID)
				}
			}
		}
	case "member":
		if w == "" || len(p.WorkspaceIDs) != 0 || p.MemberID == "" || len(p.RecipientIDs) != 0 {
			return nil, errors.New("成员记忆只能指定一名当前项目成员")
		}
		p.RecipientIDs = []string{p.MemberID}
	default:
		return nil, errors.New("请选择记忆的可见范围")
	}
	if len(p.RecipientIDs) == 0 {
		return nil, errors.New("没有可用的接收成员")
	}
	slices.Sort(p.RecipientIDs)
	p.RecipientIDs = slices.Compact(p.RecipientIDs)
	out := map[string]string{}
	for _, ws := range workspaces {
		b, err := binding(tx, ws)
		if err != nil {
			return nil, err
		}
		out[ws] = b
		for _, a := range p.RecipientIDs {
			if err := activeMember(tx, ws, a); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}
