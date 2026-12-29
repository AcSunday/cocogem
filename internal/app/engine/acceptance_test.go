package engine

import (
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"slices"
	"strings"
	"testing"
)

func TestDeliveryOrdersDependenciesAndStopsOnStaleOrCyclicInput(t *testing.T) {
	tasks := []domtask.Task{{ID: "orders"}, {ID: "inventory"}, {ID: "products"}}
	deps := []domtask.TaskDependency{{ProducerTaskID: "inventory", ConsumerTaskID: "orders", Valid: true}, {ProducerTaskID: "products", ConsumerTaskID: "inventory", Valid: true}}
	order, err := deliveryOrder(tasks, deps)
	if err != nil || len(order) != 3 || order[0].ID != "products" || order[1].ID != "inventory" || order[2].ID != "orders" {
		t.Fatalf("out of order: %v %v", order, err)
	}
	cyclic := append(slices.Clone(deps), domtask.TaskDependency{ProducerTaskID: "orders", ConsumerTaskID: "products", Valid: true})
	if _, err := deliveryOrder(tasks, cyclic); err == nil {
		t.Fatal("started cyclic delivery")
	}
	deps[0].Valid = false
	if _, err := deliveryOrder(tasks, deps); err == nil {
		t.Fatal("started stale dependent delivery")
	}
}

func TestAcceptanceOrderKeepsTestedSequenceUnlessDependenciesChanged(t *testing.T) {
	a := &domtask.DeliveryAutomation{Category: domtask.ScopeCombination, Order: []string{"inventory", "orders"}}
	items := []domtask.Task{{ID: "root", Automation: a}, {ID: "orders", CreatedAt: "1"}, {ID: "inventory", CreatedAt: "2"}}
	order, err := acceptanceOrder(items, nil, true)
	if err != nil || order[1].ID != "inventory" || order[2].ID != "orders" {
		t.Fatalf("lost tested order: %v %v", order, err)
	}
	deps := []domtask.TaskDependency{{ProducerTaskID: "orders", ConsumerTaskID: "inventory", Valid: true}}
	if _, err := acceptanceOrder(items, deps, true); err == nil {
		t.Fatal("resumed with a newly conflicting dependency")
	}
	for _, bad := range [][]string{{"orders", "orders"}, {"orders", "other"}, {"inventory"}} {
		a.Order = bad
		if _, err := acceptanceOrder(items, nil, true); err == nil {
			t.Fatalf("accepted changed targets %v", bad)
		}
	}
}

func TestDeliverySummaryDoesNotReportPartialMergeAsComplete(t *testing.T) {
	d := &domtask.CompletionDelivery{Targets: []domtask.DeliveryTarget{
		{Action: domws.PROnAcceptMergePR, PRNumber: 47, PRMerged: true, WorktreeClean: true, Status: domtask.DeliveryConfirmed},
		{Action: domws.PROnAcceptMergePR, PRNumber: 128, Error: "checks failed", Status: domtask.DeliveryFailed},
		{Action: domws.PROnAcceptMergePR, PRNumber: 129, Status: domtask.DeliveryHeld},
	}}
	summarizeDelivery(d)
	if !d.Incomplete() || d.PRMerged || d.WorktreeClean || !strings.Contains(d.PRMergeError, "1/3") || !d.Targets[0].PRMerged {
		t.Fatalf("partial merge reported as done: %+v", d)
	}
}
