package monitors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/util/workqueue"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	statepkg "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/state"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/node"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

type failThenSucceedExecutionWriter struct{ calls int }

func (w *failThenSucceedExecutionWriter) Write(utils.ExecutionErrorRecord) error {
	w.calls++
	if w.calls == 1 {
		return errors.New("injected write failure")
	}
	return nil
}

func TestObservationFSMUnknownSemantics(t *testing.T) {
	now := time.Now()
	value := statepkg.FSM{MonitorID: "001"}
	value, _ = applyObservation(value, types.StatusError, now)
	if value.Streak != 1 {
		t.Fatal("fault did not increment pre-threshold streak")
	}
	unknownAt := now.Add(time.Second)
	value, _ = applyObservation(value, types.StatusUnknown, unknownAt)
	if value.Streak != 0 || value.Active || value.LastResult != "unknown" || !value.LastResultAt.Equal(unknownAt) {
		t.Fatalf("unknown did not break and persist the pre-threshold sequence: %#v", value)
	}
	value, _ = applyObservation(value, types.StatusError, now.Add(2*time.Second))
	if value.Streak != 1 {
		t.Fatalf("fault after unknown was incorrectly counted as consecutive: %#v", value)
	}
	value.Active = true
	value.Streak = 3
	value.LastResult = "fault"
	unknownAt = now.Add(3 * time.Second)
	value, _ = applyObservation(value, types.StatusUnknown, unknownAt)
	if !value.Active || value.Streak != 3 || value.LastResult != "unknown" || !value.LastResultAt.Equal(unknownAt) {
		t.Fatalf("unknown cleared an established fault: %#v", value)
	}
	value, _ = applyObservation(value, types.StatusOK, now)
	if value.Streak != 0 || !value.Active {
		t.Fatalf("monitor observation must not own active transition: %#v", value)
	}
}

func TestCorruptFSMMakesOnlyThatMonitorFailClosed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	store, err := statepkg.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fsm", "001.json"), []byte("not-json\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}})
	n, err := node.NewNodeWithClientSet(context.Background(), &types.Options{NodeName: "node-1"}, client)
	if err != nil {
		t.Fatal(err)
	}
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[*types.MonitorMessage]())
	defer queue.ShutDown()
	var monitorQueue types.MonitorQueue = queue
	registry := health.New([]string{"001"})
	for _, component := range []string{"configuration", "fencing", "node_api", "state"} {
		registry.SetReady(component, true)
	}
	monitor, err := NewMonitor(context.Background(), MonitorConfig{
		ID: "001", Script: "would-run_001.sh", Toggle: "on", Cronjob: "@every 1s",
		TimeoutSecond: 1, ConsecutiveCount: 1,
	}, Policy{ID: "001", Toggle: "on"}, &monitorQueue, n, t.TempDir(), "rev-1", "token", store, nil, registry)
	if err != nil {
		t.Fatal(err)
	}
	monitor.Start()
	monitor.Run()
	if !monitor.IsExited() || queue.Len() != 0 {
		t.Fatalf("corrupt FSM monitor executed or enqueued: exited=%t depth=%d", monitor.IsExited(), queue.Len())
	}
	if ready, missing := registry.Ready(); ready || len(missing) != 1 || missing[0] != "state:fsm_001" {
		t.Fatalf("corrupt FSM did not hold readiness failed: ready=%t missing=%v", ready, missing)
	}
}

func TestGenerationGuardRunsOnlyAfterOldMonitorsAreStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	old := &Monitor{ctx: ctx, cancel: cancel, started: true}
	manager := &MonitorManager{monitors: map[string]*Monitor{"001": old}}
	guardCalled := false
	manager.preSwitchGuard = func(generation string) error {
		guardCalled = true
		if generation != "old" {
			t.Fatalf("unexpected generation %q", generation)
		}
		if !old.IsExited() || ctx.Err() == nil {
			t.Fatal("durable drain guard ran before the old monitor was quiesced")
		}
		return nil
	}
	if err := manager.quiesceAndCheckGeneration("old"); err != nil {
		t.Fatal(err)
	}
	if !guardCalled {
		t.Fatal("durable drain guard was not called")
	}
}

func TestTransientGenerationDrainEventuallyActivatesNewRevision(t *testing.T) {
	configDir := t.TempDir()
	oldRevision := writeDisabledTestBundle(t, configDir, "@every 300s")
	scriptDir, err := filepath.Abs("scripts")
	if err != nil {
		t.Fatal(err)
	}
	store, err := statepkg.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	execLog, err := utils.NewExecutionLogger(filepath.Join(t.TempDir(), "execution-errors.jsonl"), 1024*1024, 2)
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}})
	n, err := node.NewNodeWithClientSet(context.Background(), &types.Options{NodeName: "node-1"}, client)
	if err != nil {
		t.Fatal(err)
	}
	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[*types.MonitorMessage]())
	defer queue.ShutDown()
	var monitorQueue types.MonitorQueue = queue
	manager := NewMonitorManager(context.Background(), &monitorQueue, &types.Options{
		ConfigMapPath:   configDir,
		FaultPolicyPath: filepath.Join(configDir, types.FaultPolicy),
		ScriptPath:      scriptDir,
	}, n, store, execLog, health.New(nil))
	if err := manager.Prepare(); err != nil {
		t.Fatal(err)
	}
	if manager.Generation() != oldRevision {
		t.Fatalf("unexpected initial revision %q", manager.Generation())
	}
	newRevision := writeDisabledTestBundle(t, configDir, "@every 301s")
	guardCalls := 0
	manager.SetPreSwitchGuard(func(string) error {
		guardCalls++
		if guardCalls < 3 {
			return errors.New("injected pending transition")
		}
		return nil
	})
	retries := 0
	if err := retryGenerationReload(context.Background(), manager.Reload, time.Millisecond, 2*time.Millisecond, func(error) {
		retries++
	}); err != nil {
		t.Fatal(err)
	}
	if retries != 2 || guardCalls != 3 {
		t.Fatalf("unexpected retry sequence: retries=%d guardCalls=%d", retries, guardCalls)
	}
	if manager.Generation() != newRevision || manager.Generation() == oldRevision {
		t.Fatalf("transient drain did not activate new revision: old=%s new=%s active=%s",
			oldRevision, newRevision, manager.Generation())
	}
}

func TestExecutionLogDegradedClearsAfterSuccessfulWrite(t *testing.T) {
	store, err := statepkg.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}})
	n, err := node.NewNodeWithClientSet(context.Background(), &types.Options{NodeName: "node-1"}, client)
	if err != nil {
		t.Fatal(err)
	}
	registry := health.New([]string{"001"})
	writer := &failThenSucceedExecutionWriter{}
	monitor := &Monitor{
		config: MonitorConfig{ID: "001", TimeoutSecond: 10}, node: n, scriptPath: "/checks/gpu_hy_smi_001.sh",
		store: store, execLog: writer, health: registry, fsm: statepkg.FSM{MonitorID: "001"},
	}
	result := utils.ExecutionResult{Code: types.StatusUnknown, ExitCode: 2, Failure: "tool unavailable"}
	monitor.handleUnknown(result, nil)
	if metrics := healthMetrics(t, registry); !strings.Contains(metrics, "primus_node_agent_degraded 1") {
		t.Fatalf("failed execution-log write did not degrade health:\n%s", metrics)
	}
	monitor.handleUnknown(result, nil)
	if metrics := healthMetrics(t, registry); !strings.Contains(metrics, "primus_node_agent_degraded 0") {
		t.Fatalf("successful execution-log write did not clear degradation:\n%s", metrics)
	}
}

func TestUnknownNotificationFiresOnceWithoutExporterMutation(t *testing.T) {
	store, err := statepkg.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	client := fake.NewClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-1"}})
	n, err := node.NewNodeWithClientSet(context.Background(), &types.Options{NodeName: "node-1"}, client)
	if err != nil {
		t.Fatal(err)
	}
	notifications := 0
	monitor := &Monitor{
		config: MonitorConfig{ID: "301", TimeoutSecond: 10}, node: n, scriptPath: "/checks/test.sh",
		store: store, execLog: &failThenSucceedExecutionWriter{}, fsm: statepkg.FSM{MonitorID: "301"},
		notifyExecutionError: func(record utils.ExecutionErrorRecord) error { notifications++; return nil },
	}
	result := utils.ExecutionResult{Code: types.StatusUnknown, ExitCode: 2, Failure: "tool unavailable"}
	monitor.handleUnknown(result, nil)
	monitor.handleUnknown(result, nil)
	if notifications != 1 {
		t.Fatalf("execution-error test notification count=%d", notifications)
	}
	if condition, err := n.GetOwnCondition("301"); err != nil || condition != nil {
		t.Fatalf("execution error created a Condition: %#v %v", condition, err)
	}
}

func healthMetrics(t *testing.T, registry *health.Registry) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	registry.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	return recorder.Body.String()
}

func writeDisabledTestBundle(t *testing.T, destination, cron string) string {
	t.Helper()
	configRoot := filepath.Join("..", "..", "config")
	monitorData, err := os.ReadFile(filepath.Join(configRoot, types.MonitorConfig))
	if err != nil {
		t.Fatal(err)
	}
	policyData, err := os.ReadFile(filepath.Join(configRoot, types.FaultPolicy))
	if err != nil {
		t.Fatal(err)
	}
	var monitorsDoc, policiesDoc map[string]interface{}
	if err := json.Unmarshal(monitorData, &monitorsDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(policyData, &policiesDoc); err != nil {
		t.Fatal(err)
	}
	monitors := monitorsDoc["monitors"].(map[string]interface{})
	policies := policiesDoc["policies"].(map[string]interface{})
	for _, raw := range monitors {
		raw.(map[string]interface{})["toggle"] = "off"
	}
	for _, raw := range policies {
		raw.(map[string]interface{})["toggle"] = "off"
	}
	monitors["gpu_hy_smi_001"].(map[string]interface{})["cronjob"] = cron
	policyDigest, err := canonicalDigest(policies)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := canonicalDigest(map[string]interface{}{"monitors": monitors, "policies": policies})
	if err != nil {
		t.Fatal(err)
	}
	for _, document := range []map[string]interface{}{monitorsDoc, policiesDoc} {
		document["revision"] = revision
		document["scriptPolicyDigest"] = policyDigest
	}
	writeJSON := func(path string, value interface{}) {
		data, marshalErr := json.MarshalIndent(value, "", "  ")
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		if writeErr := os.WriteFile(path, append(data, '\n'), 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	writeJSON(filepath.Join(destination, types.MonitorConfig), monitorsDoc)
	writeJSON(filepath.Join(destination, types.FaultPolicy), policiesDoc)
	return revision
}
