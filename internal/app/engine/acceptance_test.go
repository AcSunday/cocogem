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
