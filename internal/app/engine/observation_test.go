package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestQuestionDispatchEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := seedRun(t, db)
	calls := 0
	eng := Engine{Store: db, Web: testutil.Web{}, AllowedModels: []string{"test"}, Runners: map[string]contract.Runner{
		"": nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
			calls++
			return observe("text", map[string]any{"text": "private answer sentinel"})
		}),
	}}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
	result := awaitRun(t, db, run.ID)
	stop()
	eng.Wait()
	if result.Status != "succeeded" || result.TaskID != "" || calls != 1 {
		t.Fatalf("unexpected run: %s %s calls=%d: %s", result.Status, result.TaskID, calls, result.Error)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var body string
	if err := raw.QueryRow("SELECT i.body FROM attempt_inputs i JOIN attempts a ON a.id=i.attempt_id WHERE a.run_id=?", run.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, run.Input.Message) || strings.Contains(body, "private answer sentinel") {
		t.Fatal("observation copied the conversation")
	}
	var input struct {
		Build      string `json:"build_ref"`
		TaskID     string `json:"task_id"`
		Dispatches []struct {
			State  string   `json:"state"`
			Digest string   `json:"request_digest"`
			Tools  []string `json:"tools"`
		} `json:"dispatches"`
	}
	if err := json.Unmarshal([]byte(body), &input); err != nil {
		t.Fatal(err)
	}
	if input.Build == "" || input.TaskID != "" || len(input.Dispatches) != 1 || input.Dispatches[0].State != "submitted" || len(input.Dispatches[0].Digest) != 64 || len(input.Dispatches[0].Tools) == 0 {
		t.Errorf("missing dispatch proof: %+v", input)
	}
}
