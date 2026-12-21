package memorysvc

import (
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

var ErrRestrictedHistory = errors.New("无法向该成员提供此前的受限上下文，请另开会话或检查权限")

// History, summaries and relays may carry a fact without explicitly citing it.
// Until the host can reconstruct a clean context, fail closed for that thread.
func (s *Service) CheckThread(tx *sqlite.Tx, workspaceID, threadID, memberID string) error {
	refs, err := tx.ThreadMemoryRefs(threadID)
	if err != nil {
		return err
	}
	now := id.Now()
	for _, r := range refs {
		if s == nil {
			return errors.New("此对话含记忆材料，需开启记忆服务复核后继续")
		}
		if _, err := s.Read(tx, workspaceID, memberID, now, r.MemoryID, r.Revision); err != nil {
			if errors.Is(err, sqlite.ErrNotFound) {
				return ErrRestrictedHistory
			}
			return err
		}
	}
	return nil
}
