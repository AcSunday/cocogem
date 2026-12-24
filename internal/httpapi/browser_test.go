package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	domid "github.com/AcSunday/cocogem/internal/domain/id"

	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/evalsvc"
	"github.com/AcSunday/cocogem/internal/app/learningsvc"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	builtinassets "github.com/AcSunday/cocogem/skills"

	"github.com/AcSunday/cocogem/internal/worktree"
)

// TestBrowserServer is a test-binary fixture; it is never linked into the product server.
func TestBrowserServer(t *testing.T) {
	if os.Getenv("COCOGEM_E2E") != "1" {
		t.Skip("started only by browser test setup")
	}
	data := os.Getenv("COCOGEM_DATA_DIR")
	root := filepath.Join(data, "fixtures")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "项目 空间", "空目录"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Browser test fixture\n\nStable identity is separate from display names and model settings.\nWorkflows have finite dependencies and capture sources.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitDemo := filepath.Join(root, "git-demo")
	if err := os.MkdirAll(filepath.Join(gitDemo, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	origDemo := "package demo\n\nfunc Banner() string {\n\treturn \"before\"\n}\n\nfunc Footer() string {\n\treturn \"end\"\n}\n"
	if err := os.WriteFile(filepath.Join(gitDemo, "src", "demo.go"), []byte(origDemo), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "e2e@example.com"},
		{"config", "user.name", "E2E"},
		{"add", "src/demo.go"},
		{"commit", "-m", "init demo"},
	} {
		cmd := exec.Command("git", append([]string{"-C", gitDemo}, args...)...)
		if out, gitErr := cmd.CombinedOutput(); gitErr != nil {
			t.Fatalf("git %v: %v\n%s", args, gitErr, out)
		}
	}
	dirtyDemo := "package demo\n\nfunc Banner() string {\n\t// highlighted line 4\n\treturn \"after-dirty\"\n}\n\nfunc Footer() string {\n\treturn \"end\"\n}\n"
	if err := os.WriteFile(filepath.Join(gitDemo, "src", "demo.go"), []byte(dirtyDemo), 0600); err != nil {
		t.Fatal(err)
	}
	pngBytes, decErr := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if decErr != nil {
		t.Fatal(decErr)
	}
	if err := os.WriteFile(filepath.Join(gitDemo, "evidence.png"), pngBytes, 0600); err != nil {
		t.Fatal(err)
	}
	// A real file outside the bound fixture root. The permission E2E asks a member
	// to read it, so the browser must exercise a real host approval instead of a
	// mock: nothing happens until the user decides in the UI.
	permissionFile := filepath.Join(data, "permission-outside.txt")
	if err := os.WriteFile(permissionFile, []byte("PERMISSION_E2E_OUTSIDE_CONTENT"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Setenv("COCOGEM_E2E_PERMISSION_FILE", permissionFile); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(data, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	provider := browserModel{}
	skillsReg, err := skill.New(builtinassets.BuiltinFS, skill.WithDataDir(filepath.Join(data, "skills")))
	if err != nil {
		t.Fatal(err)
	}
	runners := map[string]contract.Runner{"claude": browserRunner{model: provider}}
	learnSvc, err := learningsvc.New(learningsvc.Config{
		DataDir:      data,
		StateDB:      db,
		Skills:       skillsReg,
		Model:        provider,
		Runners:      runners,
		Fallback:     runners["claude"],
		IdleCooldown: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := learnSvc.Bootstrap(ctx); err != nil {
		_ = learnSvc.Close()
		t.Fatal(err)
	}
	learnSvc.SetOnUpdated(func(cbCtx context.Context, runID, threadID string) {
		if runID == "" {
			return
		}
		_ = db.Write(context.WithoutCancel(cbCtx), func(tx *store.Tx) error {
			return tx.AppendEvent(runID, "", "", "learning_updated", map[string]any{"thread_id": threadID, "state": "updated"})
		})
	})
	taskSvc := tasksvc.New(db, nil)
	taskSvc.OnWorkspaceDeleted = learnSvc.OnWorkspaceDeleted
	taskSvc.OnAcceptanceFailed = func(cbCtx context.Context, wsID, thID, tkID, summary, note string) {
		_ = learnSvc.CaptureImplicitCorrection(cbCtx, wsID, thID, "", tkID, summary, note)
	}
	engine := &appengine.Engine{Store: db, Runners: runners, Skills: skillsReg, Tasks: taskSvc, Web: testutil.Web{}, AllowedModels: []string{"default"}, AllowedRoots: []string{root}}
	engine.Executions = worktree.New(db, filepath.Join(data, "executions"), "browser-fixture")
	engine.Memory = memorysvc.New(db)
	engine.Learning = learnSvc
	evalSvc := evalsvc.New(db, engine, data)
	evalRunCount := 0
	var evalMu sync.Mutex
	evalSvc.SetExecutor(func(_ context.Context, in evalsvc.ExecutionInput) (evalsvc.ExecutionOutput, error) {
		evalMu.Lock()
		evalRunCount++
		n := evalRunCount
		evalMu.Unlock()
		outText := "EVAL_PASS_UTF8_BOM"
		tokens := int64(180)
		rework := 0
		if strings.Contains(in.Goal, "FAIL_FIRST") && n <= 2 {
			outText = "EVAL_MISS"
			tokens = 320
			rework = 1
		}
		return evalsvc.ExecutionOutput{
			RunID:        domid.NewID(),
			TaskID:       domid.NewID(),
			ProjectDir:   in.ProjectDir,
			OutputText:   outText,
			Attempts:     1 + rework,
			ReworkCount:  rework,
			InputTokens:  tokens - 60,
			OutputTokens: 60,
			TotalTokens:  tokens,
			WallMS:       45,
			DeliveryHash: domid.ContentDigestString(outText),
		}, nil
	})
	listener, err := net.Listen("tcp", os.Getenv("COCOGEM_E2E_LISTEN"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	app, err := New(Config{Host: listener.Addr().String(), AuthFile: filepath.Join(data, "auth.json"), WebDir: os.Getenv("COCOGEM_E2E_WEB_DIR"), Models: []string{"default"}, Roots: []string{root}, ModelConfigured: true, Model: provider, Skills: skillsReg, Tasks: taskSvc, Executors: []ExecutorInfo{{ID: "claude", Installed: true, Supported: true, Version: "test-fixture"}}, Eval: evalSvc, Learning: learnSvc, OpenDir: func(string) error { return nil }}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	maintenanceDone := app.StartMaintenance(ctx)
	go learnSvc.Start(ctx)
	evalDone := make(chan struct{})
	go func() { defer close(evalDone); evalSvc.Start(ctx) }()
	defer func() {
		cancel()
		engine.Wait()
		maintenanceDone()
		learnSvc.Wait()
		_ = learnSvc.Close()
		<-evalDone
	}()
	server := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Printf("Cocogem: http://%s/\n", listener.Addr())
	select {
	case <-ctx.Done():
		if err := server.Close(); err != nil {
			t.Error(err)
		}
		<-done
	case err := <-done:
		t.Fatal(err)
	}
}

// The cancellation scenario waits for the UI instead of racing a short reply.
type browserModel struct{ testutil.Model }

// browserRunner keeps the ordinary bounded Go loop for existing scenarios and
// serves only the explicit long-task browser fixture with a test-only runner.
// The product loop limits are untouched.
type browserRunner struct{ model contract.Model }

var browserMemberRetryOnce sync.Map

func (r browserRunner) Run(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 && strings.Contains(request.Messages[0].Content[0].Text, "Original user task:\n额度恢复浏览器验收：") {
		line, _, _ := strings.Cut(strings.SplitN(request.Messages[0].Content[0].Text, "Original user task:\n", 2)[1], "\n")
		if _, retried := browserMemberRetryOnce.LoadOrStore(line, true); !retried {
			return contract.NativeFailure("insufficient_quota", "")
		}
		return observe("text", map[string]any{"text": "额度恢复后完成的交付。"})
	}
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 && strings.Contains(request.Messages[0].Content[0].Text, "成员重试浏览器验收：") {
		if strings.Contains(request.System, "@orange") {
			if _, retried := browserMemberRetryOnce.LoadOrStore("orange", true); !retried {
				if err := observe("text", map[string]any{"text": "橘猫的首次回复未完成。"}); err != nil {
					return err
				}
				return &adapter.Failure{Kind: adapter.FailureProtocol, Reason: "native CLI did not confirm success (result=result_error, category=incomplete_response)"}
			}
		}
		return observe("text", map[string]any{"text": "成员回复已完成（成员重试合成验证）。"})
	}
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 && slices.ContainsFunc(request.Tools, func(tool contract.Tool) bool { return tool.Name == "promote_to_task" }) {
		text := request.Messages[0].Content[0].Text
		for _, marker := range []string{"文件交付浏览器验收：", "任务触发浏览器验收：", "媒体产物浏览器验收："} {
			if strings.Contains(text, "Original user task:\n"+marker) {
				goal := strings.SplitN(strings.SplitN(text, "Original user task:\n", 2)[1], "\n", 2)[0]
				raw, _ := json.Marshal(map[string]string{"title": "浏览器合成任务", "goal": goal, "evidence_quote": goal})
				_, err := execute(ctx, "promote_to_task", raw)
				return err
			}
		}
	}
	if browserOriginalTaskHasPrefix(request, "Original user task:\n权限审批浏览器验收：") || browserOriginalTaskHasPrefix(request, "权限审批浏览器验收：") {
		return r.runPermissionFixture(ctx, request, execute, observe)
	}
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 && strings.Contains(request.Messages[0].Content[0].Text, "Original user task:\n媒体产物浏览器验收：") {
		if !request.TrustedExecution || request.WorkingDirectory == "" {
			return fmt.Errorf("media fixture requires authorized task execution")
		}
		pngBytes, decErr := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
		if decErr != nil {
			return decErr
		}
		mp4Bytes, decErr := base64.StdEncoding.DecodeString(browserTinyMP4Base64)
		if decErr != nil {
			return decErr
		}
		outDir := filepath.Join(request.WorkingDirectory, "outputs")
		if err := os.MkdirAll(outDir, 0700); err != nil {
			return err
		}
		for name, content := range map[string][]byte{
			"home.png":  pngBytes,
			"extra.png": pngBytes,
			"demo.mp4":  mp4Bytes,
			"notes.txt": []byte("media acceptance notes"),
		} {
			if err := os.WriteFile(filepath.Join(outDir, name), content, 0600); err != nil {
				return err
			}
		}
		raw, _ := json.Marshal(map[string]any{
			"paths": []string{"outputs/home.png", "outputs/demo.mp4", "outputs/extra.png", "outputs/notes.txt"},
			"title": "UI 媒体验收报告",
			"body":  "桌面端截图见 outputs/home.png，交互录屏见 `outputs/demo.mp4`。",
		})
		if _, err := execute(ctx, "publish_file", raw); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "已交付截图、录屏与验收说明。"})
	}
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 && strings.Contains(request.Messages[0].Content[0].Text, "Original user task:\n文件交付浏览器验收：") {
		if !request.TrustedExecution || request.WorkingDirectory == "" {
			return fmt.Errorf("file fixture requires authorized task execution")
		}
		files, err := filepath.Glob(filepath.Join(request.WorkingDirectory, "inputs", "*"))
		if err != nil || len(files) != 1 {
			return fmt.Errorf("expected one original attachment")
		}
		data, err := os.ReadFile(files[0])
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(request.WorkingDirectory, "result.custom"), append([]byte("processed:"), data...), 0600); err != nil {
			return err
		}
		raw, _ := json.Marshal(map[string]any{"paths": []string{"result.custom"}, "title": "文件处理完成", "body": "已读取附件原件并生成可下载文件。"})
		if _, err := execute(ctx, "publish_file", raw); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "已处理附件并交付成品。"})
	}
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 && strings.Contains(request.Messages[0].Content[0].Text, "Original user task:\n长任务浏览器验收：") {
		return browserLongTask(ctx, execute, observe)
	}
	if browserShouldApplyHabit(request) && browserHasHabitOverlay(request) {
		if slices.ContainsFunc(request.Tools, func(t contract.Tool) bool { return t.Name == "search_memory" }) &&
			slices.ContainsFunc(request.Tools, func(t contract.Tool) bool { return t.Name == "report_memory_use" }) {
			q := "结论"
			if strings.Contains(request.Messages[0].Content[0].Text, "CSV") {
				q = "CSV"
			}
			searchRaw, _ := json.Marshal(map[string]any{"query": q})
			if out, sErr := execute(ctx, "search_memory", searchRaw); sErr == nil {
				var res struct {
					Items []struct {
						Ref string `json:"ref"`
					} `json:"items"`
				}
				if json.Unmarshal([]byte(out), &res) == nil && len(res.Items) > 0 {
					useRaw, _ := json.Marshal(map[string]any{"ref": res.Items[0].Ref, "event": "applied", "reason": "answer"})
					_, _ = execute(ctx, "report_memory_use", useRaw)
				}
			}
		}
		return observe("text", map[string]any{"text": "已按你的个人习惯处理：先给 3 行结论，并在交付前检查 UTF-8 BOM。"})
	}
	return testutil.Loop{Model: r.model}.Run(ctx, request, execute, observe)
}

var browserEvidenceIDRe = regexp.MustCompile(`- id=([A-Za-z0-9_-]+)\s+type=habit\b`)

func browserHasHabitOverlay(request contract.Request) bool {
	haystack := request.StepTail
	for _, msg := range request.Messages {
		for _, blk := range msg.Content {
			if blk.Type == "text" {
				haystack += "\n" + blk.Text
			}
		}
	}
	return strings.Contains(haystack, "个人习惯") || strings.Contains(haystack, "交付 CSV") || strings.Contains(haystack, "3 行结论")
}

func browserShouldApplyHabit(request contract.Request) bool {
	if len(request.Messages) == 0 || len(request.Messages[0].Content) == 0 {
		return false
	}
	text := request.Messages[0].Content[0].Text
	for _, marker := range []string{"测试习惯复用", "导出 CSV", "汇报"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func browserLearningAnalysis(request contract.Request) (contract.Response, error) {
	evidence := ""
	if len(request.Messages) > 0 && len(request.Messages[0].Content) > 0 {
		evidence = request.Messages[0].Content[0].Text
	}
	triggerLine := evidence
	for _, line := range strings.Split(evidence, "\n") {
		if rest, ok := strings.CutPrefix(line, "触发内容:"); ok {
			triggerLine = strings.TrimSpace(rest)
			break
		}
	}
	items := []map[string]any{}
	switch {
	case strings.Contains(triggerLine, "这次先") || strings.Contains(triggerLine, "只改这一个"):
		items = append(items, map[string]any{
			"action":     "skip",
			"is_one_off": true,
			"type":       "habit",
			"scope":      "global",
			"title":      "一次性要求",
			"body":       "",
		})
	case (strings.Contains(triggerLine, "改用") || strings.Contains(triggerLine, "换成")) && browserEvidenceIDRe.MatchString(evidence):
		m := browserEvidenceIDRe.FindStringSubmatch(evidence)
		items = append(items, map[string]any{
			"action":    "supersede",
			"target_id": m[1],
			"type":      "habit",
			"scope":     "global",
			"title":     "汇报改用先给 3 行结论再展开",
			"body":      "先列出 3 行核心结论，再补充细节说明。",
			"hints":     []string{"汇报", "3行结论", "总结"},
		})
	case strings.Contains(triggerLine, "以后") || strings.Contains(triggerLine, "每次") || strings.Contains(triggerLine, "记住") || strings.Contains(triggerLine, "默认"):
		scope := "global"
		skillID := ""
		title := "先给 3 行结论再展开"
		body := "回答和汇报先输出 3 行核心结论，再展开细节。"
		hints := []string{"结论", "汇报", "总结"}
		if strings.Contains(triggerLine, "CSV") || strings.Contains(triggerLine, "BOM") || strings.Contains(triggerLine, "文件交付") {
			scope = "skill"
			skillID = "file-delivery"
			title = "交付 CSV 时检查 UTF-8 BOM"
			body = "导出或交付 CSV 文件前确认带 UTF-8 BOM，避免 Excel 打开中文乱码。"
			hints = []string{"csv", "bom", "乱码"}
		}
		items = append(items, map[string]any{
			"action":   "create",
			"type":     "habit",
			"scope":    scope,
			"skill_id": skillID,
			"title":    title,
			"body":     body,
			"hints":    hints,
		})
	}
	raw, _ := json.Marshal(map[string]any{"items": items})
	return contract.Response{
		StopReason:   "end_turn",
		Blocks:       []contract.Block{{Type: "text", Text: string(raw)}},
		UsageKnown:   true,
		InputTokens:  120,
		OutputTokens: 48,
	}, nil
}

const (
	browserLongStart     = "长任务正文起始标记：浏览器合成预览。"
	browserLongTail      = "末页反证：否定条件 3.25 USD/kg；日期 2026-10-27；冲突输入 4.10 USD/kg；证据不足。"
	browserTinyMP4Base64 = "AAAAIGZ0eXBpc29tAAACAGlzb21pc28yYXZjMW1wNDEAAAMybW9vdgAAAGxtdmhkAAAAAAAAAAAAAAAAAAAD6AAAAZAAAQAAAQAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAgAAAl10cmFrAAAAXHRraGQAAAADAAAAAAAAAAAAAAABAAAAAAAAAZAAAAAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAABAAAAAAAAAAAAAAAAAABAAAAAAEAAAABAAAAAAAAkZWR0cwAAABxlbHN0AAAAAAAAAAEAAAGQAAAAAAABAAAAAAHVbWRpYQAAACBtZGhkAAAAAAAAAAAAAAAAAAAoAAAAEABVxAAAAAAALWhkbHIAAAAAAAAAAHZpZGUAAAAAAAAAAAAAAABWaWRlb0hhbmRsZXIAAAABgG1pbmYAAAAUdm1oZAAAAAEAAAAAAAAAAAAAACRkaW5mAAAAHGRyZWYAAAAAAAAAAQAAAAx1cmwgAAAAAQAAAUBzdGJsAAAAuHN0c2QAAAAAAAAAAQAAAKhhdmMxAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAAEAAQABIAAAASAAAAAAAAAABFExhdmM2My4xLjEwMSBsaWJ4MjY0AAAAAAAAAAAAAAAAGP//AAAALmF2Y0MBQsAK/+EAFmdCwAraEJsBEAAAAwAQAAADAUDxImoBAAVozgJcgAAAABBwYXNwAAAAAQAAAAEAAAAUYnRydAAAAAAAADfcAAAAAAAAABhzdHRzAAAAAAAAAAEAAAAEAAAEAAAAABRzdHNzAAAAAAAAAAEAAAABAAAAHHN0c2MAAAAAAAAAAQAAAAEAAAAEAAAAAQAAACRzdHN6AAAAAAAAAAAAAAAEAAACegAAACMAAAAkAAAACgAAABRzdGNvAAAAAAAAAAEAAANiAAAAYXVkdGEAAABZbWV0YQAAAAAAAAAhaGRscgAAAAAAAAAAbWRpcmFwcGwAAAAAAAAAAAAAAAAsaWxzdAAAACSpdG9vAAAAHGRhdGEAAAABAAAAAExhdmY2My4xLjEwMQAAAAhmcmVlAAAC021kYXQAAAJUBgX//1DcRem95tlIt5Ys2CDZI+7veDI2NCAtIGNvcmUgMTY1IHIzMjIyIGIzNTYwNWEgLSBILjI2NC9NUEVHLTQgQVZDIGNvZGVjIC0gQ29weWxlZnQgMjAwMy0yMDI1IC0gaHR0cDovL3d3dy52aWRlb2xhbi5vcmcveDI2NC5odG1sIC0gb3B0aW9uczogY2FiYWM9MCByZWY9MSBkZWJsb2NrPTA6MDowIGFuYWx5c2U9MDowIG1lPWRpYSBzdWJtZT0wIHBzeT0xIHBzeV9yZD0xLjAwOjAuMDAgbWl4ZWRfcmVmPTAgbWVfcmFuZ2U9MTYgY2hyb21hX21lPTEgdHJlbGxpcz0wIDh4OGRjdD0wIGNxbT0wIGRlYWR6b25lPTIxLDExIGZhc3RfcHNraXA9MSBjaHJvbWFfcXBfb2Zmc2V0PTAgdGhyZWFkcz0yIGxvb2thaGVhZF90aHJlYWRzPTEgc2xpY2VkX3RocmVhZHM9MCBucj0wIGRlY2ltYXRlPTEgaW50ZXJsYWNlZD0wIGJsdXJheV9jb21wYXQ9MCBjb25zdHJhaW5lZF9pbnRyYT0wIGJmcmFtZXM9MCB3ZWlnaHRwPTAga2V5aW50PTI1MCBrZXlpbnRfbWluPTEwIHNjZW5lY3V0PTAgaW50cmFfcmVmcmVzaD0wIHJjPWNyZiBtYnRyZWU9MCBjcmY9MzUuMCBxY29tcD0wLjYwIHFwbWluPTAgcXBtYXg9NjkgcXBzdGVwPTQgaXBfcmF0aW89MS40MCBhcT0wAIAAAAAeZYiEOhGKAAIAccAAQEI4ABmTk5OuuuuuuuuuuuvAAAAAH0GaIBGvV/q/1f6v9X+r/V/q/1f6v9X+r/V/q/1f6vgAAAAgQZpAEq8Zd3d3d3d3d3eJ8T4nz+fz+fz+fz+fz+fz+fwAAAAGQZpgEqCM"
)

func browserLongBody() string {
	return browserLongStart + "\n" + strings.Repeat("浏览器合成长文证据。", 4000) + "\n" + browserLongTail
}

// browserLongTask emits more than 500 persisted events and a body larger than
// the 64 KiB preview, so the browser must page both within bounded windows.
func browserLongTask(ctx context.Context, execute contract.Execute, observe contract.Observe) error {
	calls := 0
	call := func(name string, input any) (string, error) {
		calls++
		raw, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		id := fmt.Sprintf("long-%d", calls)
		if err := observe("tool_started", map[string]any{"tool_call_id": id, "name": name, "input": raw}); err != nil {
			return "", err
		}
		started := time.Now()
		output, callErr := execute(ctx, name, raw)
		status := "ok"
		if callErr != nil {
			status, output = "error", "Tool error: "+callErr.Error()
		}
		if err := observe("tool_finished", map[string]any{"tool_call_id": id, "name": name, "status": status, "output": output, "duration_ms": time.Since(started).Milliseconds()}); err != nil {
			return "", err
		}
		return output, callErr
	}
	output, err := call("read_file", map[string]any{"path": "README.md"})
	if err != nil {
		return err
	}
	var captured struct {
		SourceID string `json:"source_id"`
		ID       string `json:"id"`
	}
	if err := json.Unmarshal([]byte(output), &captured); err != nil || captured.SourceID == "" {
		return errors.New("long-task browser fixture could not capture README.md")
	}
	// Repeated same-parameter reviews are legitimate host activity and must not
	// be blocked; they also give the browser more than 500 persisted events.
	for i := 0; i < 270; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := call("read_source", map[string]any{"source_id": captured.SourceID}); err != nil {
			return err
		}
	}
	runes := []rune(browserLongBody())
	const segments = 8
	for i := range segments {
		chunk := string(runes[i*len(runes)/segments : (i+1)*len(runes)/segments])
		if err := observe("text", map[string]any{"text": chunk}); err != nil {
			return err
		}
	}
	return nil
}

const (
	browserStreamMarker = "Original user task:\n流式界面验收："
	browserStreamFirst  = "流式第一段：可见的阶段性正文。"
	browserStreamSecond = "流式第二段：持续追加的正文。"
	// The browser fixture needs two visible updates while the run is still
	// processing; 400ms clears the requested 350ms minimum with scheduling slack.
	browserStreamGap = 400 * time.Millisecond
)

// browserStreaming emits two parts with ctx-aware pauses so browser tests can
// observe the first part before the second and both before the run finishes.
func browserStreaming(ctx context.Context, emit func(string) error) (contract.Response, error) {
	parts := []string{browserStreamFirst, browserStreamSecond}
	for _, part := range parts {
		if err := emit(part); err != nil {
			return contract.Response{}, err
		}
		if err := browserStreamWait(ctx, browserStreamGap); err != nil {
			return contract.Response{}, err
		}
	}
	return contract.Response{StopReason: "end_turn", Blocks: []contract.Block{{Type: "text", Text: strings.Join(parts, "")}}}, nil
}

func browserStreamWait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// browserOriginalTaskHasPrefix recognizes the explicit user-task field after
// the host's frozen context brief, without matching a source or member profile.
func browserOriginalTaskHasPrefix(request contract.Request, prefix string) bool {
	if len(request.Messages) == 0 || len(request.Messages[0].Content) == 0 {
		return false
	}
	input := request.Messages[0].Content[0].Text
	return strings.HasPrefix(input, prefix) || strings.Contains(input, "\n"+prefix)
}

func TestBrowserStreamingFixturePacesParts(t *testing.T) {
	request := contract.Request{Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "Frozen accepted task context:\n{\"task\":\"流式界面验收\"}\nOriginal user task:\n流式界面验收：给前端做确定性流式断言。"}}}}}
	parts := []string{}
	emittedAt := []time.Time{}
	response, err := browserModel{}.Complete(context.Background(), request, func(text string) error {
		parts = append(parts, text)
		emittedAt = append(emittedAt, time.Now())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[0] != browserStreamFirst || parts[1] != browserStreamSecond {
		t.Fatalf("streaming fixture parts=%q", parts)
	}
	if gap := emittedAt[1].Sub(emittedAt[0]); gap < 350*time.Millisecond {
		t.Fatalf("streaming fixture gap=%v, want at least 350ms between visible parts", gap)
	}
	if len(response.Blocks) != 1 || response.Blocks[0].Text != browserStreamFirst+browserStreamSecond {
		t.Fatalf("streaming fixture final response=%+v", response.Blocks)
	}
}

func (m browserModel) Complete(ctx context.Context, request contract.Request, emit func(string) error) (contract.Response, error) {
	if strings.Contains(request.System, "后台学习分析器") {
		return browserLearningAnalysis(request)
	}
	if browserOriginalTaskHasPrefix(request, browserStreamMarker) {
		return browserStreaming(ctx, emit)
	}
	if browserOriginalTaskHasPrefix(request, "Original user task:\n等待取消：") {
		<-ctx.Done()
		return contract.Response{}, ctx.Err()
	}
	if browserOriginalTaskHasPrefix(request, "Original user task:\n动态协作验收：") {
		return browserCollaboration(request, emit)
	}
	if resp, handled, err := browserP0Fixtures(request, emit); handled {
		return resp, err
	}
	return m.Model.Complete(ctx, request, emit)
}

func browserP0Fixtures(request contract.Request, emit func(string) error) (contract.Response, bool, error) {
	if len(request.Messages) == 0 || len(request.Messages[0].Content) == 0 {
		return contract.Response{}, false, nil
	}
	input := request.Messages[0].Content[0].Text
	used := map[string]bool{}
	var lastResult *contract.Block
	for _, msg := range request.Messages {
		for i := range msg.Content {
			block := msg.Content[i]
			if block.Type == "tool_use" {
				used[block.Name] = true
			}
			if block.Type == "tool_result" {
				lastResult = &block
			}
		}
	}
	hasTool := func(name string) bool {
		return slices.ContainsFunc(request.Tools, func(t contract.Tool) bool { return t.Name == name })
	}
	call := func(name string, payload any) (contract.Response, bool, error) {
		raw, err := json.Marshal(payload)
		return contract.Response{StopReason: "tool_use", Blocks: []contract.Block{{Type: "tool_use", ID: domid.NewID(), Name: name, Input: raw}}}, true, err
	}
	answer := func(text string) (contract.Response, bool, error) {
		if err := emit(text); err != nil {
			return contract.Response{}, true, err
		}
		return contract.Response{StopReason: "end_turn", Blocks: []contract.Block{{Type: "text", Text: text}}}, true, nil
	}

	switch {
	case strings.Contains(input, "COCOGEM_P0_FILE_IMAGE_E2E"):
		if !used["read_file"] {
			return call("read_file", map[string]any{"path": "src/demo.go", "start_line": 3, "end_line": 5})
		}
		if !used["view_image"] {
			return call("view_image", map[string]any{"path": "evidence.png"})
		}
		return answer("已核查 `src/demo.go:3-5` 与 [第4行](src/demo.go#L4)，请查看视觉验收截图：\n\n![验收截图](evidence.png)")
	case strings.Contains(input, "COCOGEM_P0_FULL_ACCESS_CMD"):
		if !hasTool("run_command") {
			return answer("ERROR: run_command missing in full_access ordinary chat")
		}
		if !used["run_command"] {
			return call("run_command", map[string]any{"argv": []string{"echo", "FULL_ACCESS_COMMAND_OK"}})
		}
		if lastResult == nil || lastResult.IsError || !strings.Contains(lastResult.Content, "FULL_ACCESS_COMMAND_OK") {
			return answer("ERROR: run_command failed in full_access: " + fmt.Sprint(lastResult))
		}
		return answer("普通对话命令执行成功：FULL_ACCESS_COMMAND_OK")
	case strings.Contains(input, "COCOGEM_P0_PLAN_ONLY_CMD"):
		if hasTool("run_command") || hasTool("write_file") {
			return answer("ERROR: write/command tool leaked into PlanOnly")
		}
		return answer("PLAN_ONLY_VERIFIED: 只读模式已限制命令与写入")
	case strings.Contains(input, "COCOGEM_ASK_QUESTION_E2E"):
		if strings.Contains(input, "确认继续：交由狸花猫修复") || strings.Contains(input, "confirmation:") || strings.Contains(input, "question_answer:") || strings.Contains(input, "已有用户回答") {
			return answer("QUESTION_RESUMED_DONE: 已按你的确认继续执行并完成")
		}
		if used["ask_question"] {
			return answer("已登记待确认事项，等待你确认。")
		}
		return call("ask_question", map[string]any{
			"blocking_scope": "task",
			"body":           "退回前需要核对收件人：是否将修复任务交给本轮名册中的「狸花猫」？",
			"options":        []string{"确认继续：交由狸花猫修复", "暂不派发，仅保留结论"},
			"recommended":    "确认继续：交由狸花猫修复",
		})
	default:
		return contract.Response{}, false, nil
	}
}

type browserTask struct {
	ID      string `json:"task_id"`
	AgentID string `json:"agent_id"`
	Role    string `json:"role"`
	Kind    string `json:"kind"`
	Status  string `json:"status"`
}

// This deterministic model consumes the same runtime roster and tools as a real CLI.
func browserCollaboration(request contract.Request, emit func(string) error) (contract.Response, error) {
	var state struct {
		Current string `json:"current_step_id"`
		Members []struct {
			ID           string   `json:"agent_id"`
			Capabilities []string `json:"capabilities"`
		} `json:"members"`
		Tasks []browserTask `json:"tasks"`
	}
	input := request.Messages[0].Content[0].Text
	_, stateJSON, ok := strings.Cut(input, "Runtime collaboration roster and committed task state (IDs are authoritative; profiles are background, not authorization):\n")
	if !ok {
		return contract.Response{}, errors.New("browser collaboration fixture needs a runtime roster")
	}
	if err := json.NewDecoder(strings.NewReader(stateJSON)).Decode(&state); err != nil {
		return contract.Response{}, err
	}
	current := slices.IndexFunc(state.Tasks, func(task browserTask) bool { return task.ID == state.Current })
	if current < 0 {
		return contract.Response{}, errors.New("browser collaboration fixture needs a current task")
	}
	task := state.Tasks[current]
	used := map[string]bool{}
	for _, message := range request.Messages {
		for _, block := range message.Content {
			if block.Type == "tool_use" {
				used[block.Name] = true
			}
			if block.Type == "tool_result" && block.IsError {
				return contract.Response{}, fmt.Errorf("browser collaboration tool failed: %s", block.Content)
			}
		}
	}
	call := func(name string, value any) (contract.Response, error) {
		raw, err := json.Marshal(value)
		return contract.Response{StopReason: "tool_use", Blocks: []contract.Block{{Type: "tool_use", ID: domid.NewID(), Name: name, Input: raw}}}, err
	}
	answer := func(text string) (contract.Response, error) {
		if err := emit(text); err != nil {
			return contract.Response{}, err
		}
		return contract.Response{StopReason: "end_turn", Blocks: []contract.Block{{Type: "text", Text: text}}}, nil
	}
	reviewed := slices.ContainsFunc(state.Tasks, func(item browserTask) bool {
		return item.Kind == "handoff" && item.Role == "reviewer" && item.Status == "succeeded"
	})
	if !used["read_skill"] {
		skill := "task-handoff"
		if task.Role == "reviewer" {
			skill = "independent-review"
		} else if task.Kind == "continuation" {
			skill = "task-orchestration"
			if reviewed {
				skill = "synthesize-results"
			}
		}
		return call("read_skill", map[string]any{"skill_id": skill})
	}
	if used["handoff_task"] {
		return answer("任务已提交，等待平台回传已保存的结果。")
	}
	if task.Kind == "handoff" {
		if task.Role == "researcher" {
			if !used["fetch_url"] {
				return call("fetch_url", map[string]any{"url": testutil.Sources[0]})
			}
			return answer("动态研究结果：已读取原文并引用资料；质量提升仍缺少量化证据。")
		}
		if !strings.Contains(input, "动态研究结果") {
			return contract.Response{}, errors.New("reviewer did not receive the committed research message")
		}
		return answer("动态复核结果：已核对研究消息与来源；保留质量收益证据不足这一异议。")
	}
	if task.Kind == "continuation" && reviewed {
		if !strings.Contains(input, "动态复核结果") {
			return contract.Response{}, errors.New("final coordinator did not receive review results")
		}
		if !used["publish_artifact"] {
			return call("publish_artifact", map[string]any{"type": "note", "title": "动态协作验收纪要", "body": "# 动态协作验收纪要\n\n研究成员读取了资料，独立复核成员核对了确切消息和产物版本。\n\n保留异议：资料不能证明质量提升，仍需真实任务验证。\n\n限制：仅验证浏览器、服务端调度和工具契约，未调用真实模型。", "source_ids": []string{}, "findings": []any{}, "limitations": []string{"合成模型，不代表真实 CLI 或供应商验证。"}})
		}
		return answer("动态协作最终汇总：研究与独立复核已完成，保留证据不足；最终纪要已保存。")
	}
	role, capability, instruction := "researcher", "fixture-research", "研究给定资料并发布研究笔记，保留证据限制。"
	refs := []string{}
	if task.Kind == "continuation" {
		role, capability, instruction = "reviewer", "fixture-review", "独立核对研究消息与来源的确切版本。"
		_, handoffJSON, found := strings.Cut(input, nativeHandoffHeader)
		var handoff appengine.Handoff
		if !found {
			return contract.Response{}, errors.New("coordinator has no committed handoff")
		}
		if err := json.NewDecoder(strings.NewReader(handoffJSON)).Decode(&handoff); err != nil {
			return contract.Response{}, err
		}
		for _, message := range handoff.Messages {
			if strings.Contains(message.Content, "动态研究结果") {
				refs = append(refs, message.ID)
			}
		}
		for _, artifact := range handoff.Artifacts {
			refs = append(refs, fmt.Sprintf("%s@%d", artifact.ID, artifact.Version))
		}
		refs = append(refs, handoff.SourceIDs...)
		if len(refs) < 2 {
			return contract.Response{}, errors.New("independent review needs exact message and source references")
		}
	}
	for _, member := range state.Members {
		if slices.Contains(member.Capabilities, capability) {
			return call("handoff_task", map[string]any{"request_id": "browser-" + role, "target_agent_id": member.ID, "task": instruction, "role": role, "context_refs": refs})
		}
	}
	return contract.Response{}, errors.New("browser collaboration fixture cannot find the required member capability")
}

// runPermissionFixture asks for one real host read outside the bound project root
// through the ordinary executeTool path. The step only continues after the UI
// decision; a denial returns the real error and publishes nothing.
func (r browserRunner) runPermissionFixture(ctx context.Context, request contract.Request, execute contract.Execute, observe contract.Observe) error {
	path := os.Getenv("COCOGEM_E2E_PERMISSION_FILE")
	if path == "" {
		return fmt.Errorf("permission fixture path is not configured")
	}
	// The fixture must use the same honest lifecycle as the real bridge: a stable
	// call identity, tool_started before the dispatch, and tool_finished only with
	// the actual result. Nothing is reported as succeeded before the host returns.
	const callID = "browser-permission-read"
	raw, _ := json.Marshal(map[string]string{"path": path})
	if err := observe("tool_started", map[string]any{"tool_call_id": callID, "name": "read_file", "origin": "host", "input": raw}); err != nil {
		return err
	}
	started := time.Now()
	output, err := execute(contract.WithToolCall(ctx, callID), "read_file", raw)
	status := "succeeded"
	if err != nil {
		status = "denied"
	}
	if obsErr := observe("tool_finished", map[string]any{"tool_call_id": callID, "name": "read_file", "origin": "host", "status": status, "output": output, "duration_ms": time.Since(started).Milliseconds()}); obsErr != nil {
		return obsErr
	}
	if err != nil {
		return observe("text", map[string]any{"text": "授权未通过：" + err.Error()})
	}
	content := "已读取"
	if strings.Contains(output, "PERMISSION_E2E_OUTSIDE_CONTENT") {
		content = "PERMISSION_E2E_OUTSIDE_CONTENT"
	}
	artifact, _ := json.Marshal(map[string]any{
		"type": "note", "title": "权限审批浏览器验收", "body": "审批后读取内容：" + content,
		"findings": []any{}, "source_ids": []string{}, "limitations": []string{"浏览器合成验证据此文件与临时目录。"},
	})
	const publishCallID = "browser-permission-publish"
	if err := observe("tool_started", map[string]any{"tool_call_id": publishCallID, "name": "publish_artifact", "origin": "host", "input": artifact}); err != nil {
		return err
	}
	publishStarted := time.Now()
	receipt, err := execute(contract.WithToolCall(ctx, publishCallID), "publish_artifact", artifact)
	publishStatus := "succeeded"
	if err != nil {
		publishStatus = "failed"
	}
	if obsErr := observe("tool_finished", map[string]any{"tool_call_id": publishCallID, "name": "publish_artifact", "origin": "host", "status": publishStatus, "output": receipt, "duration_ms": time.Since(publishStarted).Milliseconds()}); obsErr != nil {
		return obsErr
	}
	if err != nil {
		return err
	}
	return observe("text", map[string]any{"text": "权限审批浏览器验收完成。"})
}

// TestPermissionBrowserFixtureWaitsForDecision proves the browser fixture itself
// uses the ordinary host path: a denied execute produces no artifact, and an
// allowed one publishes the real bytes it read.
func TestPermissionBrowserFixtureWaitsForDecision(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "permission-outside.txt")
	if err := os.WriteFile(outside, []byte("PERMISSION_E2E_OUTSIDE_CONTENT"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COCOGEM_E2E_PERMISSION_FILE", outside)
	request := contract.Request{Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "Original user task:\n权限审批浏览器验收：读取项目外文件。"}}}}}
	var published map[string]any
	events := []string{}
	record := func(kind string, _ map[string]any) error { return nil }
	executeDeny := func(_ context.Context, name string, _ json.RawMessage) (string, error) {
		if name == "publish_artifact" {
			t.Fatal("denied fixture published an artifact")
		}
		return "", errors.New("permission_denied: the user denied this operation")
	}
	texts := []string{}
	observeDeny := func(kind string, data map[string]any) error {
		if kind == "tool_started" || kind == "tool_finished" {
			events = append(events, kind+":"+fmt.Sprint(data["tool_call_id"])+":"+fmt.Sprint(data["status"]))
		}
		if kind == "text" {
			if text, ok := data["text"].(string); ok {
				texts = append(texts, text)
			}
		}
		return nil
	}
	if err := (browserRunner{}).runPermissionFixture(context.Background(), request, executeDeny, observeDeny); err != nil {
		t.Fatalf("denied fixture returned an error: %v", err)
	}
	if len(texts) == 0 || !strings.Contains(texts[0], "授权未通过") {
		t.Fatalf("denial was not reported: %v", texts)
	}
	// Honest lifecycle: start before the dispatch, finish with the real denial.
	if len(events) != 2 || events[0] != "tool_started:browser-permission-read:<nil>" || events[1] != "tool_finished:browser-permission-read:denied" {
		t.Fatalf("denied fixture lifecycle = %v", events)
	}
	_ = record
	executeAllow := func(_ context.Context, name string, input json.RawMessage) (string, error) {
		switch name {
		case "read_file":
			return "1\tPERMISSION_E2E_OUTSIDE_CONTENT", nil
		case "publish_artifact":
			if err := json.Unmarshal(input, &published); err != nil {
				t.Fatal(err)
			}
			return `{"accepted":true}`, nil
		}
		return "", errors.New("unexpected tool")
	}
	texts = nil
	events = nil
	if err := (browserRunner{}).runPermissionFixture(context.Background(), request, executeAllow, observeDeny); err != nil {
		t.Fatalf("allowed fixture failed: %v", err)
	}
	if published == nil || !strings.Contains(fmt.Sprint(published["body"]), "PERMISSION_E2E_OUTSIDE_CONTENT") {
		t.Fatalf("allowed fixture did not publish the real content: %+v", published)
	}
	// The same call row moves pending -> succeeded only after the real read, then
	// the publish follows its own start/finish.
	want := []string{
		"tool_started:browser-permission-read:<nil>",
		"tool_finished:browser-permission-read:succeeded",
		"tool_started:browser-permission-publish:<nil>",
		"tool_finished:browser-permission-publish:succeeded",
	}
	if fmt.Sprint(events) != fmt.Sprint(want) {
		t.Fatalf("allowed fixture lifecycle = %v, want %v", events, want)
	}
}
