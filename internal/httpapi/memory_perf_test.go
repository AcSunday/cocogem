package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type memoryDispatch struct {
	at  time.Time
	req contract.Request
}

type memoryReplayRunner chan memoryDispatch

func (r memoryReplayRunner) Run(ctx context.Context, req contract.Request, _ contract.Execute, observe contract.Observe) error {
	select {
	case r <- memoryDispatch{time.Now(), req}:
	case <-ctx.Done():
		return ctx.Err()
	}
	return observe("text", map[string]any{"text": "synthetic response"})
}

func seedMemoryReplay(t *testing.T, svc *memorysvc.Service, w, other, a, b string) string {
	t.Helper()
	var early string
	for i := range 10000 {
		target := w
		p := memory.Proposal{RequestID: id.NewID(), Scope: "workspace", Kind: "knowledge", Topic: fmt.Sprintf("report-%05d", i), Body: "table_export allowed sample."}
		switch i % 4 {
		case 1:
			target = other
			p.Topic = "hidden-ws-" + p.Topic
			p.Body = "blue_export table_export hidden-ws-body"
		case 2:
			p.Scope, p.MemberID = "member", a
		case 3:
			p.Scope, p.MemberID = "member", b
			p.Topic = "hidden-peer-" + p.Topic
			p.Body = "blue_export table_export hidden-peer-body"
		}
		if i == 0 {
			p.Topic, p.Body = "blue_export", "historical-csv-marker"
		}
		row, err := svc.Propose(t.Context(), target, p)
		if err != nil {
			t.Fatalf("propose row %d: %v", i, err)
		}
		row, err = svc.Decide(t.Context(), row.ID, row.Generation, memory.Decision{RequestID: id.NewID(), Action: "approve", Digest: row.Digest, Revision: row.Revision})
		if err != nil || row.Status != "active" {
			t.Fatalf("approve row %d: %s %v", i, row.Status, err)
		}
		if i == 0 {
			early = row.ID
		}
	}
	return early
}

type memoryReplaySample struct {
	selection, dispatch, total time.Duration
	tokens                     int
}

func replayMemoryQuestion(t *testing.T, api *deliveryAPI, db *sqlite.Store, runner memoryReplayRunner, w, member, query, early string, enabled bool) memoryReplaySample {
	t.Helper()
	var th conversation.Thread
	api.call("POST", "/api/v1/workspaces/"+w+"/threads", conversation.Thread{Title: "Replay", AgentIDs: []string{member}, CoordinatorID: member}, nil, 200, &th)
	var run execution.Run
	start := time.Now()
	api.call("POST", "/api/v1/threads/"+th.ID+"/runs", execution.RunInput{Message: query, ResearchScope: "auto"}, map[string]string{"Idempotency-Key": id.NewID()}, 202, &run)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for !execution.Terminal(run.Status) {
		changed := db.Changed()
		if err := db.Read(ctx, func(tx *sqlite.Tx) error {
			var err error
			run, err = tx.Run(run.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if execution.Terminal(run.Status) {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	var view RunView
	api.call("GET", "/api/v1/runs/"+run.ID, nil, nil, 200, &view)
	sample := memoryReplaySample{total: time.Since(start)}
	if view.Run.Status != "succeeded" || view.Run.TaskID != "" || len(runner) != 1 {
		t.Fatalf("status=%s task=%q calls=%d reason=%s", view.Run.Status, view.Run.TaskID, len(runner), view.Run.Error)
	}
	delivered := <-runner
	sample.dispatch = delivered.at.Sub(start)
	raw, err := json.Marshal(delivered.req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "hidden-peer-") || strings.Contains(string(raw), "hidden-ws-") {
		t.Fatal("unapproved record present in dispatch")
	}
	if err := db.Read(ctx, func(tx *sqlite.Tx) error {
		attempts, err := tx.Attempts(run.ID)
		if err != nil {
			return err
		}
		inputs, err := tx.AttemptInputs(run.ID)
		if err != nil {
			return err
		}
		if len(attempts) != 1 || len(inputs) != 1 || len(inputs[0].Dispatches) != 1 || inputs[0].Dispatches[0].State != "submitted" {
			return fmt.Errorf("unexpected attempts or dispatches for %s", run.ID)
		}
		rows, err := tx.MemoryQueries(attempts[0].StepID)
		if err != nil {
			return err
		}
		if !enabled {
			if len(rows) != 0 || strings.Contains(string(raw), "historical-csv-marker") || strings.Contains(string(raw), "allowed sample") {
				return fmt.Errorf("memory active in disabled group")
			}
			return nil
		}
		if len(rows) != 1 || rows[0].Mode != "auto" || rows[0].Stop != "" {
			return fmt.Errorf("expected one automatic receipt: %+v", rows)
		}
		q := rows[0]
		sample.selection = time.Duration(q.ElapsedMS) * time.Millisecond
		sample.tokens = q.Tokens
		if q.Tokens > 600 || len(q.Hits) > 3 {
			return fmt.Errorf("memory budget exceeded: %+v", q)
		}
		if err := checkMemoryDispatch(tx, delivered.req, q); err != nil {
			return err
		}
		if strings.Contains(query, "blue_export") {
			if !slices.Contains(q.Hits, early+"@1") || !strings.Contains(string(raw), "historical-csv-marker") {
				return fmt.Errorf("old exact topic absent from dispatch: %+v", q)
			}
		} else if len(q.Hits) == 0 || !strings.Contains(string(raw), "allowed sample") {
			return fmt.Errorf("broad search failed: %+v", q)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return sample
}

func checkMemoryDispatch(tx *sqlite.Tx, req contract.Request, q memory.QueryReceipt) error {
	actual := 0
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if strings.Contains(block.Text, "historical-csv-marker") || strings.Contains(block.Text, "allowed sample") {
				actual += id.EstimateTokens(block.Text)
			}
		}
	}
	if actual != q.Tokens {
		return fmt.Errorf("delivered memory tokens=%d, receipt=%d", actual, q.Tokens)
	}
	uses, err := tx.AttemptMemoryUses(q.AttemptID)
	if err != nil {
		return err
	}
	var presented []string
	for _, u := range uses {
		if u.Event == "presented" {
			presented = append(presented, fmt.Sprintf("%s@%d", u.MemoryID, u.Revision))
		}
	}
	if !slices.Equal(presented, q.Hits) {
		return fmt.Errorf("presented=%v, selected=%v", presented, q.Hits)
	}
	raw, err := json.Marshal(req.Messages)
	if err != nil {
		return err
	}
	for _, ref := range q.Hits {
		if strings.Count(string(raw), ref) != 1 {
			return fmt.Errorf("revision %q not delivered exactly once", ref)
		}
	}
	return nil
}

// TestMemoryWebReplayTenThousand runs under one authenticated Web session.
// Each request gets an empty thread to prevent previous trials from leaking.
// The opt-in latency gate uses the real SQLite store and a deterministic runner.
func TestMemoryWebReplayTenThousand(t *testing.T) {
	if os.Getenv("COCOGEM_MEMORY_PERF") != "1" {
		t.Skip("set COCOGEM_MEMORY_PERF=1 on a quiet host")
	}
	root := t.TempDir()
	db, err := sqlite.Open(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := memorysvc.New(db)
	runner := make(memoryReplayRunner, 20)
	eng := &engine.Engine{Store: db, Memory: svc, Fallback: runner, AllowedModels: []string{"default"}}
	api := newDeliveryAPI(t, root, db, eng)
	var w, other workspace.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "Replay"}, nil, 200, &w)
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "Foreign"}, nil, 200, &other)
	var agents Page[workspace.Agent]
	api.call("GET", "/api/v1/workspaces/"+w.ID+"/agents", nil, nil, 200, &agents)
	if len(agents.Items) < 2 {
		t.Fatal("need two members")
	}
	member := agents.Items[0].ID
	started := time.Now()
	if err := db.Write(t.Context(), func(tx *sqlite.Tx) error {
		return tx.SetWorkspaceMemoryEnabled(w.ID, true)
	}); err != nil {
		t.Fatal(err)
	}
	early := seedMemoryReplay(t, svc, w.ID, other.ID, member, agents.Items[1].ID)
	t.Logf("host=%s/%s go=%s procs=%d fixture=10000 seed=%v", runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.GOMAXPROCS(0), time.Since(started))
	for _, query := range []string{"上次 blue_export 报表怎么导出？", "之前的 table_export 怎么处理？"} {
		t.Run(query, func(t *testing.T) {
			local := *api
			local.t = t
			var samples [2][]memoryReplaySample
			// Change the trial switch only between fully stopped workers.
			for block := range 4 {
				arm := []int{0, 1, 1, 0}[block]
				enabled := arm == 1
				eng.Memory = nil
				if enabled {
					eng.Memory = svc
				}
				func() {
					ctx, stop := context.WithCancel(t.Context())
					if err := eng.Start(ctx); err != nil {
						stop()
						t.Fatal(err)
					}
					defer func() { stop(); eng.Wait() }()
					for i := range 28 {
						s := replayMemoryQuestion(t, &local, db, runner, w.ID, member, query, early, enabled)
						if i == 0 {
							t.Logf("block=%d enabled=%v first selection=%s dispatch=%s total=%s", block, enabled, s.selection, s.dispatch, s.total)
						}
						if i >= 3 {
							samples[arm] = append(samples[arm], s)
						}
					}
				}()
			}
			for i, group := range samples {
				var selection, dispatch, total []time.Duration
				maxTokens := 0
				for _, s := range group {
					selection = append(selection, s.selection)
					dispatch = append(dispatch, s.dispatch)
					total = append(total, s.total)
					maxTokens = max(maxTokens, s.tokens)
				}
				slices.Sort(selection)
				slices.Sort(dispatch)
				slices.Sort(total)
				t.Logf("enabled=%t n=%d selection p50=%s p95=%s HTTP-to-runner p50=%s p95=%s HTTP-to-result p50=%s p95=%s maxTokens=%d dispatches=%d", i == 1, len(group), selection[24], selection[47], dispatch[24], dispatch[47], total[24], total[47], maxTokens, len(group))
				if selection[47] > 100*time.Millisecond {
					t.Errorf("selection p95 %s exceeded 100ms", selection[47])
				}
			}
		})
	}
}
