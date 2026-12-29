package permissionsvc

import (
	"strings"
	"testing"

	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestPermissionNotificationTargetsOneRequestAndRetiresOnDecision(t *testing.T) {
	db, svc, req := seedPendingPermissionFixture(t)
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		items, unread, err := tx.ListNotifications(10)
		if err != nil || len(items) != 1 || unread != 1 {
			t.Fatalf("missing request: %+v %d %v", items, unread, err)
		}
		n := items[0]
		if n.Target == nil || n.Target.Type != "permission" || n.Target.PermissionID != req.ID || n.ThreadID != req.ThreadID || strings.Contains(n.Detail, "out.txt") {
			t.Fatalf("wrong or unsafe request: %+v", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DecidePermissionRequest(t.Context(), req.ID, req.Revision, DecisionInput{Decision: domperm.DecisionDeny, RequestID: "deny-notification-test"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		items, unread, err := tx.ListNotifications(10)
		if err != nil || len(items) != 0 || unread != 0 {
			t.Fatalf("stale request: %+v %d %v", items, unread, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPermissionDecisionDurationCannotBeRewrittenOnReplay(t *testing.T) {
	_, svc, req := seedPendingPermissionFixture(t)
	for _, ms := range []int64{1234, 5000} {
		got, err := svc.DecidePermissionRequest(t.Context(), req.ID, req.Revision, DecisionInput{Decision: domperm.DecisionDeny, RequestID: "decision-sample-replay", DecisionActiveMS: ms})
		if err != nil || got.DecisionActiveMS != 1234 || got.Status != domperm.PermissionDenied {
			t.Fatalf("decision=%+v err=%v", got, err)
		}
	}
}
