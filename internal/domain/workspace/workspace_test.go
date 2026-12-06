package workspace

import (
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/id"
)

func TestAgentIdentityAndNames(t *testing.T) {
	a := Agent{ID: id.NewID(), DisplayName: "布偶猫", Handle: "ragdoll", Aliases: []string{"布布"}, Model: "test"}
	for _, tc := range []struct {
		name string
		edit func(*Agent)
		bad  bool
	}{
		{"valid", func(*Agent) {}, false},
		{"invalid handle", func(a *Agent) { a.Handle = "--bad" }, true},
		{"duplicate alias", func(a *Agent) { a.Aliases = []string{"布布", "布布"} }, true},
		{"unknown model", func(a *Agent) { a.Model = "unknown" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := a
			tc.edit(&copy)
			if err := ValidateAgent(copy, nil, []string{"test"}); (err != nil) != tc.bad {
				t.Fatalf("error=%v", err)
			}
		})
	}
	peer := a
	peer.ID = id.NewID()
	if err := ValidateAgent(a, []Agent{peer}, []string{"test"}); err == nil {
		t.Fatal("collision accepted")
	}
	a.DisplayName = "橘猫"
	if len(a.ID) != 36 {
		t.Fatal("identity changed")
	}
}

func TestAgentAvatarIsBuiltInOrValidDataURI(t *testing.T) {
	a := Agent{DisplayName: "成员", Handle: "member", Executor: "claude", Model: "default"}
	for _, value := range []string{"", "🐱", "🦊", "cat:ragdoll"} {
		a.Avatar = value
		if err := ValidateAgent(a, nil, nil); err != nil {
			t.Fatalf("built-in avatar %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"https://example.test/a.png", "<svg/>", "data:image/png;base64,AA==", "custom"} {
		a.Avatar = value
		if err := ValidateAgent(a, nil, nil); err == nil {
			t.Fatalf("invalid avatar accepted: %q", value)
		}
	}
}

func TestExecutionOptionsValidation(t *testing.T) {
	a := Agent{DisplayName: "成员", Handle: "member", Executor: "claude", Model: "default"}
	for _, tc := range []struct {
		name    string
		edit    func(*Agent)
		wantErr bool
	}{
		{"empty keeps defaults", func(*Agent) {}, false},
		{"claude high", func(a *Agent) { a.ThinkingLevel = "high" }, false},
		{"codex ultra", func(a *Agent) { a.Executor, a.ThinkingLevel = "codex", "ultra" }, false},
		{"context at minimum", func(a *Agent) { a.ContextSize = MinContextTokens }, false},
		{"context above old ceiling", func(a *Agent) { a.ContextSize = 500000 }, false},
		{"context below minimum", func(a *Agent) { a.ContextSize = MinContextTokens - 1 }, true},
		{"unsupported level for claude", func(a *Agent) { a.ThinkingLevel = "ultra" }, true},
		{"unsupported executor", func(a *Agent) { a.Executor = "gemini" }, true},
		{"agy xhigh default model", func(a *Agent) { a.Executor, a.ThinkingLevel = "agy", "xhigh" }, false},
		{"agy unsupported level", func(a *Agent) { a.Executor, a.ThinkingLevel = "agy", "ultra" }, true},
		{"opencode high", func(a *Agent) { a.Executor, a.ThinkingLevel = "opencode", "high" }, false},
		{"opencode custom variant", func(a *Agent) { a.Executor, a.ThinkingLevel = "opencode", "custom-effort" }, false},
		{"opencode invalid variant", func(a *Agent) { a.Executor, a.ThinkingLevel = "opencode", "high#low" }, true},
		{"thinking without executor", func(a *Agent) { a.Executor, a.ThinkingLevel = "", "high" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := a
			tc.edit(&copy)
			if err := ValidateAgent(copy, nil, []string{"default", "fixture-model"}); (err != nil) != tc.wantErr {
				t.Fatalf("error=%v, wantErr=%t", err, tc.wantErr)
			}
		})
	}
}

func TestRetentionDaysValidation(t *testing.T) {
	for _, days := range []int{DefaultRetentionDays, MinRetentionDays, MaxRetentionDays} {
		if err := ValidateRetentionDays(days); err != nil {
			t.Fatalf("retention %d rejected: %v", days, err)
		}
	}
	for _, days := range []int{0, MinRetentionDays - 1, MaxRetentionDays + 1} {
		if err := ValidateRetentionDays(days); err == nil {
			t.Fatalf("retention %d accepted", days)
		}
	}
	if EffectiveRetentionDays(0) != DefaultRetentionDays || EffectiveRetentionDays(7) != 7 {
		t.Fatal("retention default or explicit value changed")
	}
}

func TestSettingsValidateOnlyAnAvailableDefaultCoordinator(t *testing.T) {
	agents := []Agent{{ID: "a", DisplayName: "一", Handle: "one", Model: "default"}, {ID: "b", DisplayName: "二", Handle: "two", Model: "default"}, {ID: "off", DisplayName: "停用", Handle: "off", Model: "default", Disabled: true}}
	if err := ValidateSettings(Settings{Revision: 1, DefaultCoordinatorID: "a"}, agents); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}
	if err := ValidateSettings(Settings{Revision: 1}, agents); err != nil {
		t.Fatalf("an empty reset must stay valid: %v", err)
	}
	for name, value := range map[string]Settings{
		"unknown member":  {DefaultCoordinatorID: "missing"},
		"disabled member": {DefaultCoordinatorID: "off"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateSettings(value, agents); err == nil {
				t.Fatal("invalid settings accepted")
			}
		})
	}
}

func TestValidateRuntimePolicyBounds(t *testing.T) {
	p := DefaultRuntimePolicy()
	if err := ValidateRuntimePolicy(p); err != nil {
		t.Fatalf("default runtime policy rejected: %v", err)
	}
	if p.MaxParallelRuns != 8 || p.TransientRetryLimit != 5 {
		t.Fatalf("unexpected DefaultRuntimePolicy: %+v", p)
	}
	disabled := p
	disabled.TransientRetryLimit = 0
	disabled.FirstResponseTimeoutSeconds = 0
	disabled.StallTimeoutSeconds = 0
	disabled.RunTimeoutSeconds = 0
	disabled.StepTimeoutSeconds = 0
	disabled.StallAction = "stop"
	if err := ValidateRuntimePolicy(disabled); err != nil {
		t.Fatalf("disabled timeout/retry runtime policy rejected: %v", err)
	}
	for name, edit := range map[string]func(*RuntimePolicy){
		"parallel low":     func(r *RuntimePolicy) { r.MaxParallelRuns = 0 },
		"parallel high":    func(r *RuntimePolicy) { r.MaxParallelRuns = 33 },
		"retry high":       func(r *RuntimePolicy) { r.TransientRetryLimit = 21 },
		"first resp low":   func(r *RuntimePolicy) { r.FirstResponseTimeoutSeconds = 5 },
		"stall low":        func(r *RuntimePolicy) { r.StallTimeoutSeconds = 10 },
		"stall action bad": func(r *RuntimePolicy) { r.StallAction = "kill" },
		"run timeout low":  func(r *RuntimePolicy) { r.RunTimeoutSeconds = 30 },
		"step timeout low": func(r *RuntimePolicy) { r.StepTimeoutSeconds = 10 },
		"history msg high": func(r *RuntimePolicy) { r.HistoryMessages = 2001 },
		"history tok low":  func(r *RuntimePolicy) { r.HistoryTokens = 512 },
	} {
		t.Run(name, func(t *testing.T) {
			copy := p
			edit(&copy)
			if err := ValidateRuntimePolicy(copy); err == nil {
				t.Fatalf("invalid runtime policy accepted: %+v", copy)
			}
		})
	}
}

func TestNativeExecutorUsesItsOwnModelSelection(t *testing.T) {
	for _, executor := range []string{"claude", "codex", "agy", "pi", "opencode"} {
		t.Run(executor, func(t *testing.T) {
			a := Agent{DisplayName: "研究员", Handle: "research", Executor: executor, Model: "default"}
			if err := ValidateAgent(a, nil, nil); err != nil {
				t.Fatalf("default model: %v", err)
			}
			a.Model = "some-model-id"
			if err := ValidateAgent(a, nil, nil); err != nil {
				t.Fatal(err)
			}
			a.Model = "bad\nmodel"
			if err := ValidateAgent(a, nil, nil); err == nil {
				t.Fatal("multiline model accepted")
			}
		})
	}
}
