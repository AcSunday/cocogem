package sqlite

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

// GlobalAgents lists reusable profiles without workspace grants.
func (t *Tx) GlobalAgents() ([]workspace.Agent, error) {
	return list[workspace.Agent](t, "SELECT body FROM global_agents ORDER BY rowid")
}

// Agent reads a global profile; use WorkspaceAgent before an actual dispatch.
func (t *Tx) Agent(id string) (workspace.Agent, error) {
	return get[workspace.Agent](t, "SELECT body FROM global_agents WHERE id=?", id)
}

// Agents lists the workspace's members with current membership and enablement.
func (t *Tx) Agents(workspaceID string) ([]workspace.Agent, error) {
	members, err := list[workspace.WorkspaceMember](t, "SELECT body FROM workspace_members WHERE workspace_id=? ORDER BY rowid", workspaceID)
	if err != nil {
		return nil, err
	}
	agents := make([]workspace.Agent, 0, len(members))
	for _, member := range members {
		agent, err := t.Agent(member.AgentID)
		if err != nil {
			return nil, err
		}
		agents = append(agents, effectiveAgent(agent, member))
	}
	return agents, nil
}

// WorkspaceAgent reads current membership and disability together.
func (t *Tx) WorkspaceAgent(workspaceID, agentID string) (workspace.Agent, error) {
	member, err := t.Member(workspaceID, agentID)
	if err != nil {
		return workspace.Agent{}, err
	}
	agent, err := t.Agent(agentID)
	if err != nil {
		return workspace.Agent{}, err
	}
	return effectiveAgent(agent, member), nil
}

func effectiveAgent(agent workspace.Agent, member workspace.WorkspaceMember) workspace.Agent {
	agent.WorkspaceID, agent.Membership = member.WorkspaceID, &member
	agent.Disabled = agent.Disabled || !member.Enabled
	return agent
}

// SaveAgent saves a profile and, for old callers, creates its initial workspace link.
func (t *Tx) SaveAgent(agent workspace.Agent) error {
	if agent.Disabled {
		if err := t.withdrawMemoryRecipient("", agent.ID); err != nil {
			return err
		}
	}
	workspaceID := agent.WorkspaceID
	agent.WorkspaceID, agent.Membership = "", nil
	members, err := t.Memberships(agent.ID)
	if err != nil {
		return err
	}
	for _, member := range members {
		if err := t.validateMemberNames(member.WorkspaceID, agent); err != nil {
			return err
		}
	}
	if err := t.exec("INSERT INTO global_agents(id,display_name,revision,body) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name,revision=excluded.revision,body=excluded.body", agent.ID, agent.DisplayName, agent.Revision, body(agent)); err != nil {
		return err
	}
	if workspaceID != "" {
		if _, err := t.Member(workspaceID, agent.ID); errors.Is(err, ErrNotFound) {
			return t.SaveMember(workspace.WorkspaceMember{WorkspaceID: workspaceID, AgentID: agent.ID, Enabled: true, Revision: 1})
		} else if err != nil {
			return err
		}
	}
	return nil
}

// Member reads a workspace's link for one global member.
func (t *Tx) Member(workspaceID, agentID string) (workspace.WorkspaceMember, error) {
	return get[workspace.WorkspaceMember](t, "SELECT body FROM workspace_members WHERE workspace_id=? AND agent_id=?", workspaceID, agentID)
}

// Memberships lists the workspaces using a profile, for conflict checks on edits.
func (t *Tx) Memberships(agentID string) ([]workspace.WorkspaceMember, error) {
	return list[workspace.WorkspaceMember](t, "SELECT body FROM workspace_members WHERE agent_id=? ORDER BY rowid", agentID)
}

func (t *Tx) validateMemberNames(workspaceID string, agent workspace.Agent) error {
	peers, err := t.Agents(workspaceID)
	if err != nil {
		return err
	}
	names := append([]string{agent.Handle}, agent.Aliases...)
	for _, peer := range peers {
		if peer.ID == agent.ID {
			continue
		}
		for _, name := range names {
			for _, other := range append([]string{peer.Handle}, peer.Aliases...) {
				if strings.EqualFold(name, other) {
					return fmt.Errorf("handle or alias is already assigned in workspace: %s", name)
				}
			}
		}
	}
	return nil
}

// SaveMember stores a workspace link.
func (t *Tx) SaveMember(member workspace.WorkspaceMember) error {
	if !member.Enabled {
		if err := t.withdrawMemoryRecipient(member.WorkspaceID, member.AgentID); err != nil {
			return err
		}
	}
	if _, err := t.Workspace(member.WorkspaceID); err != nil {
		return err
	}
	agent, err := t.Agent(member.AgentID)
	if err != nil {
		return err
	}
	if err := t.validateMemberNames(member.WorkspaceID, agent); err != nil {
		return err
	}
	return t.exec("INSERT INTO workspace_members(workspace_id,agent_id,revision,body) VALUES(?,?,?,?) ON CONFLICT(workspace_id,agent_id) DO UPDATE SET revision=excluded.revision,body=excluded.body", member.WorkspaceID, member.AgentID, member.Revision, body(member))
}

// DeleteMember revokes workspace access without deleting global or historical data.
func (t *Tx) DeleteMember(workspaceID, agentID string) error {
	if err := t.withdrawMemoryRecipient(workspaceID, agentID); err != nil {
		return err
	}
	if _, err := t.Member(workspaceID, agentID); err != nil {
		return err
	}
	return t.exec("DELETE FROM workspace_members WHERE workspace_id=? AND agent_id=?", workspaceID, agentID)
}

// DeleteAgentProfile removes a reusable member and every workspace link.
func (t *Tx) DeleteAgentProfile(agentID string) error {
	if err := t.withdrawMemoryRecipient("", agentID); err != nil {
		return err
	}
	if _, err := t.Agent(agentID); err != nil {
		return err
	}
	if err := t.exec("DELETE FROM workspace_members WHERE agent_id=?", agentID); err != nil {
		return err
	}
	threads, err := list[conversation.Thread](t, "SELECT body FROM threads")
	if err != nil {
		return err
	}
	for _, thread := range threads {
		next := slices.DeleteFunc(slices.Clone(thread.AgentIDs), func(id string) bool { return id == agentID })
		coordinator := thread.CoordinatorID
		if coordinator == agentID {
			coordinator = ""
			if len(next) > 0 {
				coordinator = next[0]
			}
		}
		if len(next) == len(thread.AgentIDs) && coordinator == thread.CoordinatorID {
			continue
		}
		thread.AgentIDs, thread.CoordinatorID = next, coordinator
		thread.Revision++
		if err := t.SaveThread(thread); err != nil {
			return err
		}
	}
	settings, err := t.Settings()
	if err != nil {
		return err
	}
	if settings.DefaultCoordinatorID == agentID {
		settings.DefaultCoordinatorID = ""
		settings.Revision++
		if err := t.SaveSettings(settings); err != nil {
			return err
		}
	}
	return t.exec("DELETE FROM global_agents WHERE id=?", agentID)
}

// AllAgents lists every global member profile in one query.
func (t *Tx) AllAgents() ([]workspace.Agent, error) {
	return list[workspace.Agent](t, "SELECT body FROM global_agents ORDER BY rowid")
}
