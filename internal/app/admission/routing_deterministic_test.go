package admission

import (
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"slices"
	"testing"
)

func routingAgents() []domws.Agent {
	return []domws.Agent{
		{ID: "a", DisplayName: "布偶猫", Handle: "ragdoll", Aliases: []string{"布布"}},
		{ID: "b", DisplayName: "缅因猫", Handle: "maine"},
		{ID: "c", DisplayName: "橘猫", Handle: "orange"},
	}
}

// TestExplicitMentionsAddressExactlyThoseMembers is the A05 regression for
// deterministic dispatch: a named @member is the recipient, and several names
// fan out to several independent members without any model call.
func TestExplicitMentionsAddressExactlyThoseMembers(t *testing.T) {
	agents := routingAgents()
	thread := domconv.Thread{AgentIDs: []string{"a", "b", "c"}, CoordinatorID: "c"}
	cases := []struct {
		message string
		targets []string
	}{
		{"@ragdoll 看一下这个报错", []string{"a"}},
		{"@maine @orange 各自评估一下", []string{"b", "c"}},
		{"@布布 请确认", []string{"a"}},
		{"@布偶猫 请解释 @某个成员的方式去做", []string{"a"}},
		{"请@maine确认一下", []string{"b"}},
		{"@MAINE、@布布，检查 @scope/pkg", []string{"b", "a"}},
	}
	for _, tc := range cases {
		t.Run(tc.message, func(t *testing.T) {
			route, err := ResolveRouting(domexec.RunInput{Message: tc.message}, thread, agents)
			if err != nil {
				t.Fatal(err)
			}
			if route.Decision != "assign" || !slices.Equal(route.Targets, tc.targets) {
				t.Fatalf("route = %+v, want assign %v", route, tc.targets)
			}
		})
	}
}

func TestLiteralAtSignsStayWithCoordinator(t *testing.T) {
	agents := routingAgents()
	thread := domconv.Thread{CoordinatorID: "c"}
	for _, message := range []string{
		"@",
		"@某个成员的方式去做",
		"没有@选中某个成员，只是输入了 @",
		"这里用 @ 指代 @成员",
		"@布偶猫的方式去做",
		"联系 user@maine.com 或 用户@maine.example",
		"打开 https://example.org/@maine 和 /tmp/@ragdoll",
		"安装 @maine/tools 和 @scope/pkg",
		"@@maine 和 \\@ragdoll",
		"版本 @123，变量 @foo_bar",
	} {
		t.Run(message, func(t *testing.T) {
			route, err := ResolveRouting(domexec.RunInput{Message: message}, thread, agents)
			if err != nil || route.Decision != "discuss" || !slices.Equal(route.Targets, []string{"c"}) {
				t.Fatalf("literal @ routed as %+v, err = %v", route, err)
			}
		})
	}
}

// TestUnaddressedMessageGoesToTheCoordinator proves the single kernel has no
// semantic pre-routing round trip: no mention means the coordinator, instantly.
func TestUnaddressedMessageGoesToTheCoordinator(t *testing.T) {
	agents := routingAgents()
	thread := domconv.Thread{AgentIDs: []string{"a", "b", "c"}, CoordinatorID: "c"}
	route, err := ResolveRouting(domexec.RunInput{Message: "帮我看看这段代码为什么慢"}, thread, agents)
	if err != nil {
		t.Fatal(err)
	}
	if route.Decision != "discuss" || !slices.Equal(route.Targets, []string{"c"}) {
		t.Fatalf("route = %+v", route)
	}
	// A member merely named in prose is not an assignment target.
	named, err := ResolveRouting(domexec.RunInput{Message: "缅因猫上次说的不对"}, thread, agents)
	if err != nil {
		t.Fatal(err)
	}
	if named.Decision != "discuss" || !slices.Equal(named.Targets, []string{"c"}) {
		t.Fatalf("a prose mention dispatched work: %+v", named)
	}
}

// TestSelectedRecipientsAreAuthoritative covers the Composer selection path.
func TestSelectedRecipientsAreAuthoritative(t *testing.T) {
	agents := routingAgents()
	thread := domconv.Thread{AgentIDs: []string{"a", "b", "c"}, CoordinatorID: "c"}
	route, err := ResolveRouting(domexec.RunInput{Message: "解释 @某个成员的方式去做", Targets: []string{"b"}}, thread, agents)
	if err != nil {
		t.Fatal(err)
	}
	if route.Decision != "assign" || !slices.Equal(route.Targets, []string{"b"}) {
		t.Fatalf("route = %+v", route)
	}
	// Explicit mentions that contradict the selected members are rejected
	// instead of silently dispatching to an unintended member.
	if _, err := ResolveRouting(domexec.RunInput{Message: "@maine 跑一下", Targets: []string{"a"}}, thread, agents); err == nil {
		t.Fatal("conflicting mention and selection accepted")
	}
}

// TestRoutingRejectsUnusableRequests keeps the boundary checks deterministic.
func TestRoutingRejectsUnusableRequests(t *testing.T) {
	agents := append(routingAgents(), domws.Agent{ID: "d", Handle: "off", DisplayName: "停用成员", Disabled: true})
	for name, tc := range map[string]struct {
		in     domexec.RunInput
		thread domconv.Thread
	}{
		"unknown mention":     {domexec.RunInput{Message: "@nobody 看一下"}, domconv.Thread{CoordinatorID: "c"}},
		"disabled name":       {domexec.RunInput{Message: "@停用成员 看一下"}, domconv.Thread{CoordinatorID: "c"}},
		"mixed recipients":    {domexec.RunInput{Message: "@maine @missing 帮忙"}, domconv.Thread{CoordinatorID: "c"}},
		"unknown selection":   {domexec.RunInput{Message: "x", Targets: []string{"missing"}}, domconv.Thread{CoordinatorID: "c"}},
		"duplicate selection": {domexec.RunInput{Message: "x", Targets: []string{"a", "a"}}, domconv.Thread{CoordinatorID: "c"}},
		"no coordinator":      {domexec.RunInput{Message: "x"}, domconv.Thread{}},
		"too many":            {domexec.RunInput{Message: "x", Targets: []string{"a", "b", "c", "a"}}, domconv.Thread{CoordinatorID: "c"}},
	} {
		t.Run(name, func(t *testing.T) {
			route, err := ResolveRouting(tc.in, tc.thread, agents)
			if err == nil && route.Decision != "clarify" {
				t.Fatalf("unusable request was accepted: %+v", route)
			}
		})
	}
	// A negated named member needs clarification rather than a silent dispatch.
	route, err := ResolveRouting(domexec.RunInput{Message: "不要让 @maine 做这个"}, domconv.Thread{CoordinatorID: "c"}, agents)
	if err != nil {
		t.Fatal(err)
	}
	if route.Decision != "clarify" {
		t.Fatalf("a negated mention must clarify: %+v", route)
	}
	// A negative instruction addressed TO an explicitly mentioned member must
	// dispatch normally rather than being misread as negating the recipient.
	for _, msg := range []string{
		"@布偶猫 不要改 schema.ts",
		"@布偶猫 沙箱修好了：直接执行 go（不要设置 GOTOOLCHAIN=local）并跑通测试",
	} {
		addressed, err := ResolveRouting(domexec.RunInput{Message: msg}, domconv.Thread{CoordinatorID: "c"}, agents)
		if err != nil {
			t.Fatal(err)
		}
		if addressed.Decision != "assign" || !slices.Equal(addressed.Targets, []string{"a"}) {
			t.Fatalf("negative task instruction %q misrouted as %+v", msg, addressed)
		}
	}
}

// TestQuotedMentionsDoNotDispatch keeps fenced/quote text from creating work.
func TestQuotedMentionsDoNotDispatch(t *testing.T) {
	agents := routingAgents()
	thread := domconv.Thread{AgentIDs: []string{"a", "b", "c"}, CoordinatorID: "c"}
	message := "这个报错日志说 `@maine is unavailable`，请帮我排查。"
	route, err := ResolveRouting(domexec.RunInput{Message: message}, thread, agents)
	if err != nil {
		t.Fatal(err)
	}
	if route.Decision != "discuss" || !slices.Equal(route.Targets, []string{"c"}) {
		t.Fatalf("quoted mention dispatched work: %+v", route)
	}
}
