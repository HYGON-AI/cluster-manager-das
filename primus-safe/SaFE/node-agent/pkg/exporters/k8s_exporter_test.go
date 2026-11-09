// Modified by Hygon Information Technology Co., Ltd., 2026.

// Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.

package exporters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	statepkg "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/state"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/webhook"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/node"
	agenttypes "github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
)

func exporterFixture(t *testing.T, mode string) (*K8sExporter, *node.Node, *fake.Clientset, *statepkg.WAL, *agenttypes.GenerationBarrier) {
	t.Helper()
	const (
		nodeName = "node-1"
		nodeUID  = "node-uid"
		token    = "lock-token"
		cluster  = "cluster-uid"
	)
	annotations := map[string]string{
		agenttypes.AnchorModeAnnotation: mode, agenttypes.AnchorTokenAnnotation: token,
		agenttypes.AnchorClusterAnnotation: cluster, agenttypes.AnchorUIDAnnotation: nodeUID,
		agenttypes.FenceModeAnnotation: mode, agenttypes.FenceTokenAnnotation: token,
		agenttypes.FenceClusterAnnotation: cluster,
	}
	object := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name: nodeName, UID: k8stypes.UID(nodeUID), Annotations: annotations,
	}}
	client := fake.NewClientset(object)
	opts := &agenttypes.Options{
		NodeName: nodeName, DeploymentMode: mode, ExpectedClusterUID: cluster,
		ExpectedLockToken: token, ExpectedAnchorName: nodeName, ExpectedAnchorUID: nodeUID,
	}
	n, err := node.NewNodeWithClientSet(context.Background(), opts, client)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "state")
	store, err := statepkg.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := statepkg.NewWAL(dir)
	if err != nil {
		t.Fatal(err)
	}
	barrier := agenttypes.NewGenerationBarrier()
	if err := barrier.Switch("rev-1", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	exporter := NewK8sExporter(n, mode, token, wal, store, nil, false, barrier, nil)
	return exporter, n, client, wal, barrier
}

func TestStandaloneConditionTaintDriftAndExactRecovery(t *testing.T) {
	exporter, _, client, _, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	fault := &agenttypes.MonitorMessage{
		ID: "001", StatusCode: agenttypes.StatusError, Action: "taint",
		Generation: "rev-1", TransitionTime: time.Now().UTC(), Value: "hard fault",
	}
	if err := exporter.Handle(fault); err != nil {
		t.Fatal(err)
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 1 || current.Status.Conditions[0].Reason != agenttypes.ConditionReason {
		t.Fatalf("owned condition missing: %#v", current.Status.Conditions)
	}
	if len(current.Spec.Taints) != 1 || current.Spec.Taints[0].Value != agenttypes.TaintValue || current.Spec.Taints[0].Effect != corev1.TaintEffectNoSchedule {
		t.Fatalf("exact standalone taint missing: %#v", current.Spec.Taints)
	}

	// Repair a removed own taint without producing a second health transition.
	current.Spec.Taints = nil
	if _, err := client.CoreV1().Nodes().Update(context.Background(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	fault.TransitionTime = fault.TransitionTime.Add(time.Second)
	if err := exporter.Handle(fault); err != nil {
		t.Fatal(err)
	}
	current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	current.Spec.Taints = append(current.Spec.Taints, corev1.Taint{
		Key: agenttypes.ConditionType("001"), Value: "external-owner", Effect: corev1.TaintEffectPreferNoSchedule,
	})
	if _, err := client.CoreV1().Nodes().Update(context.Background(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	recovery := &agenttypes.MonitorMessage{
		ID: "001", StatusCode: agenttypes.StatusOK, Action: "",
		Generation: "rev-1", TransitionTime: time.Now().UTC().Add(2 * time.Second),
	}
	if err := exporter.Handle(recovery); err != nil {
		t.Fatal(err)
	}
	current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 0 {
		t.Fatalf("condition not recovered: %#v", current.Status.Conditions)
	}
	if len(current.Spec.Taints) != 1 || current.Spec.Taints[0].Value != "external-owner" {
		t.Fatalf("recovery did not precisely preserve foreign taint: %#v", current.Spec.Taints)
	}
}

func TestStaleGenerationDropsBeforeWAL(t *testing.T) {
	exporter, _, client, wal, barrier := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	message := &agenttypes.MonitorMessage{
		ID: "002", StatusCode: agenttypes.StatusError, Action: "taint",
		Generation: "rev-1", TransitionTime: time.Now().UTC(),
	}
	if err := barrier.Switch("rev-2", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := exporter.Handle(message); err != nil {
		t.Fatal(err)
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 0 || len(current.Spec.Taints) != 0 {
		t.Fatal("old generation result was replayed after activation")
	}
	incomplete, _ := wal.Incomplete()
	if len(incomplete) != 0 {
		t.Fatalf("stale generation entered WAL: %#v", incomplete)
	}
}

func TestIntegratedProducesConditionWithoutDirectTaint(t *testing.T) {
	exporter, _, client, _, _ := exporterFixture(t, agenttypes.DeploymentModeIntegrated)
	if err := exporter.Handle(&agenttypes.MonitorMessage{
		ID: "003", StatusCode: agenttypes.StatusError, Action: "taint",
		Generation: "rev-1", TransitionTime: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 1 || len(current.Spec.Taints) != 0 {
		t.Fatalf("integrated ownership mismatch: conditions=%#v taints=%#v", current.Status.Conditions, current.Spec.Taints)
	}
}

func TestStartupReconcilePreservesOrphanOwnedTaintUntilExplicitHealth(t *testing.T) {
	exporter, _, client, _, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	current.Spec.Taints = []corev1.Taint{{
		Key: agenttypes.ConditionType("005"), Value: agenttypes.TaintValue, Effect: corev1.TaintEffectNoSchedule,
	}}
	if _, err := client.CoreV1().Nodes().Update(context.Background(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := exporter.ReconcileCurrent(map[string]string{"005": "taint"}, "rev-1"); err != nil {
		t.Fatal(err)
	}
	current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Spec.Taints) != 1 || len(current.Status.Conditions) != 0 {
		t.Fatalf("startup inferred health from absent condition: %#v", current)
	}
	if err := exporter.Handle(&agenttypes.MonitorMessage{
		ID: "005", StatusCode: agenttypes.StatusOK, Action: "taint",
		Generation: "rev-1", TransitionTime: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Spec.Taints) != 0 {
		t.Fatalf("explicit health did not remove exact own taint: %#v", current.Spec.Taints)
	}
}

func TestReplayResolvesUnresolvedObservationAgainstLiveNode(t *testing.T) {
	t.Run("existing condition does not resend fault", func(t *testing.T) {
		exporter, n, _, wal, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
		outbox, err := webhook.NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
		if err != nil {
			t.Fatal(err)
		}
		exporter.outbox, exporter.webhookEnabled = outbox, true
		at := time.Now().UTC()
		if _, err := n.EnsureCondition("006", "already active", at); err != nil {
			t.Fatal(err)
		}
		transition := statepkg.NewTransition("node-1", "006", "rev-1", "lock-token", true, false, false, "new sample", at.Add(time.Second))
		transition.Resolved = false
		if err := wal.Append(transition); err != nil {
			t.Fatal(err)
		}
		if err := exporter.Replay(); err != nil {
			t.Fatal(err)
		}
		depth, err := outbox.Depth()
		if err != nil || depth != 0 {
			t.Fatalf("existing live fault was re-alerted: depth=%d err=%v", depth, err)
		}
	})

	t.Run("live condition removal creates new fault alert", func(t *testing.T) {
		exporter, n, client, wal, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
		outbox, err := webhook.NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
		if err != nil {
			t.Fatal(err)
		}
		exporter.outbox, exporter.webhookEnabled = outbox, true
		at := time.Now().UTC()
		if _, err := n.EnsureCondition("007", "old cached fault", at); err != nil {
			t.Fatal(err)
		}
		current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
		current.Status.Conditions = nil
		if _, err := client.CoreV1().Nodes().UpdateStatus(context.Background(), current, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		transition := statepkg.NewTransition("node-1", "007", "rev-1", "lock-token", true, false, false, "rediscovered", at.Add(time.Second))
		transition.Resolved = false
		if err := wal.Append(transition); err != nil {
			t.Fatal(err)
		}
		if err := exporter.Replay(); err != nil {
			t.Fatal(err)
		}
		depth, err := outbox.Depth()
		if err != nil || depth != 1 {
			t.Fatalf("rediscovered fault alert missing: depth=%d err=%v", depth, err)
		}
		current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
		if len(current.Status.Conditions) != 1 || current.Status.Conditions[0].Reason != agenttypes.ConditionReason {
			t.Fatalf("rediscovered condition was not restored: %#v", current.Status.Conditions)
		}
	})
}

func TestStartupReconcileRemovesOwnedNonActiveCondition(t *testing.T) {
	exporter, _, client, _, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	current.Status.Conditions = []corev1.NodeCondition{{
		Type: corev1.NodeConditionType(agenttypes.ConditionType("008")), Status: corev1.ConditionFalse,
		Reason: agenttypes.ConditionReason, Message: "legacy non-active state",
	}}
	if _, err := client.CoreV1().Nodes().UpdateStatus(context.Background(), current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := exporter.ReconcileCurrent(map[string]string{"008": ""}, "rev-1"); err != nil {
		t.Fatal(err)
	}
	current, _ = client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 0 {
		t.Fatalf("owned false condition was not normalized to absence: %#v", current.Status.Conditions)
	}
}

func TestDurableObservationSurvivesQueueCrashWindow(t *testing.T) {
	exporter, _, client, _, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	message := &agenttypes.MonitorMessage{
		ID: "009", StatusCode: agenttypes.StatusError, Generation: "rev-1",
		TransitionTime: time.Now().UTC(), Value: "threshold crossed",
	}
	stored, err := exporter.store.SaveObservationIntent(message)
	if err != nil || !stored {
		t.Fatalf("persist observation intent: stored=%t err=%v", stored, err)
	}
	// Simulate process death before the in-memory queue Add, then startup replay.
	intents, err := exporter.store.LoadObservationIntents()
	if err != nil || len(intents) != 1 {
		t.Fatalf("load startup intent: %#v %v", intents, err)
	}
	if err := exporter.Handle(intents[0]); err != nil {
		t.Fatal(err)
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 1 || string(current.Status.Conditions[0].Type) != agenttypes.ConditionType("009") {
		t.Fatalf("durable threshold crossing was lost: %#v", current.Status.Conditions)
	}
	intents, err = exporter.store.LoadObservationIntents()
	if err != nil || len(intents) != 0 {
		t.Fatalf("committed observation intent was not acknowledged: %#v %v", intents, err)
	}
}

func TestMultibyteMessageCrossingLegacyBoundaryIsProcessedOnce(t *testing.T) {
	exporter, _, client, wal, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	value := strings.Repeat("\u4e2d", 683)
	if len(value) != 2049 {
		t.Fatalf("test input no longer crosses the legacy byte boundary: %d", len(value))
	}
	if err := exporter.Handle(&agenttypes.MonitorMessage{
		ID: "124", StatusCode: agenttypes.StatusError, Generation: "rev-1",
		TransitionTime: time.Now().UTC(), Value: value,
	}); err != nil {
		t.Fatalf("first processing failed: %v", err)
	}
	current, err := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(current.Status.Conditions) != 1 || current.Status.Conditions[0].Message != value {
		t.Fatalf("4096-byte condition budget did not preserve the 2049-byte message: %#v", current.Status.Conditions)
	}
	if !utf8.ValidString(current.Status.Conditions[0].Message) {
		t.Fatal("condition message is not valid UTF-8")
	}
	incomplete, err := wal.Incomplete()
	if err != nil || len(incomplete) != 0 {
		t.Fatalf("first processing left a WAL transition pending: %#v %v", incomplete, err)
	}
}

func TestLegacyPreparedWALAndPendingObservationResumeAfterUTF8Upgrade(t *testing.T) {
	exporter, _, client, wal, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	value := strings.Repeat("\u4e2d", 683)
	at := time.Now().UTC()
	message := &agenttypes.MonitorMessage{
		ID: "124", StatusCode: agenttypes.StatusOK, Generation: "rev-1",
		TransitionTime: at, Value: value,
	}
	stored, err := exporter.store.SaveObservationIntent(message)
	if err != nil || !stored {
		t.Fatalf("persist legacy pending observation: stored=%t err=%v", stored, err)
	}

	// Reproduce the old value[:2048] behavior. The final two bytes are an
	// incomplete Chinese rune; the already-durable JSON record normalized them.
	legacyRaw := value[:2048] + "...[truncated]"
	if utf8.ValidString(legacyRaw) {
		t.Fatal("legacy fixture unexpectedly contains valid UTF-8")
	}
	encoded, err := json.Marshal(legacyRaw)
	if err != nil {
		t.Fatal(err)
	}
	var legacyNormalized string
	if err := json.Unmarshal(encoded, &legacyNormalized); err != nil {
		t.Fatal(err)
	}
	legacy := statepkg.NewTransition("node-1", "124", "rev-1", "lock-token",
		false, true, false, legacyNormalized, at)
	legacy.Resolved = false
	if err := wal.Append(legacy); err != nil {
		t.Fatal(err)
	}
	latest, err := wal.Latest()
	if err != nil {
		t.Fatal(err)
	}
	durable := latest[legacy.TransitionID]
	if !utf8.ValidString(durable.Message) || durable.Message == value {
		t.Fatalf("legacy WAL fixture was not JSON-normalized as expected: %q", durable.Message)
	}

	if err := exporter.Handle(message); err != nil {
		t.Fatalf("legacy prepared WAL did not resume: %v", err)
	}
	observations, err := exporter.store.LoadObservationIntents()
	if err != nil || len(observations) != 0 {
		t.Fatalf("legacy pending observation was not acknowledged: %#v %v", observations, err)
	}
	incomplete, err := wal.Incomplete()
	if err != nil || len(incomplete) != 0 {
		t.Fatalf("legacy prepared WAL was not made terminal: %#v %v", incomplete, err)
	}
	current, err := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if err != nil || len(current.Status.Conditions) != 0 {
		t.Fatalf("healthy legacy observation unexpectedly changed node state: %#v %v", current, err)
	}
}

func TestFSMFieldOwnershipAcrossExporterAndMonitorWrites(t *testing.T) {
	exporter, _, client, _, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	observedAt := time.Now().UTC()
	if err := exporter.store.SaveFSM(statepkg.FSM{
		MonitorID: "010", Generation: "rev-1", LockToken: "lock-token",
		Streak: 3, LastResult: "fault", LastResultAt: observedAt,
	}); err != nil {
		t.Fatal(err)
	}
	if err := exporter.Handle(&agenttypes.MonitorMessage{
		ID: "010", StatusCode: agenttypes.StatusError, Generation: "rev-1",
		TransitionTime: observedAt, Value: "fault",
	}); err != nil {
		t.Fatal(err)
	}
	value, err := exporter.store.LoadFSM("010")
	if err != nil {
		t.Fatal(err)
	}
	if !value.Active || value.Streak != 3 || value.LastResult != "fault" || !value.LastResultAt.Equal(observedAt) {
		t.Fatalf("exporter overwrote monitor-owned observation fields: %#v", value)
	}
	// A monitor may still hold the pre-commit Active value. SaveObservation
	// must merge the live exporter-owned fields instead of overwriting them.
	staleMonitor := value
	staleMonitor.Active = false
	staleMonitor.Streak = 4
	staleMonitor.LastResultAt = observedAt.Add(time.Minute)
	merged, err := exporter.store.SaveObservation(staleMonitor)
	if err != nil {
		t.Fatal(err)
	}
	if !merged.Active || merged.Streak != 4 {
		t.Fatalf("stale monitor snapshot overwrote committed Active: %#v", merged)
	}
	merged.Streak = 0
	merged.LastResult = "healthy"
	merged.LastResultAt = observedAt.Add(2 * time.Minute)
	if _, err := exporter.store.SaveObservation(merged); err != nil {
		t.Fatal(err)
	}
	if err := exporter.Handle(&agenttypes.MonitorMessage{
		ID: "010", StatusCode: agenttypes.StatusOK, Generation: "rev-1",
		TransitionTime: observedAt.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	value, err = exporter.store.LoadFSM("010")
	if err != nil {
		t.Fatal(err)
	}
	if value.Active || value.Streak != 0 || value.LastResult != "healthy" {
		t.Fatalf("healthy commit lost monitor/exporter state agreement: %#v", value)
	}
	current, _ := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if len(current.Status.Conditions) != 0 {
		t.Fatalf("FSM recovered while API condition remained: %#v", current.Status.Conditions)
	}
}

func TestAmbiguousConditionSuccessResumesMonotonicWALAndNotifies(t *testing.T) {
	exporter, _, client, wal, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	outbox, err := webhook.NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	exporter.outbox, exporter.webhookEnabled = outbox, true
	injected := false
	client.Fake.PrependReactor("update", "nodes", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if injected || action.GetSubresource() != "status" {
			return false, nil, nil
		}
		injected = true
		updated := action.(k8stesting.UpdateAction).GetObject().(*corev1.Node).DeepCopy()
		if err := client.Tracker().Update(corev1.SchemeGroupVersion.WithResource("nodes"), updated, ""); err != nil {
			return true, nil, err
		}
		return true, nil, errors.New("simulated lost success response")
	})
	message := &agenttypes.MonitorMessage{
		ID: "011", StatusCode: agenttypes.StatusError, Generation: "rev-1",
		TransitionTime: time.Now().UTC(), Value: "fault",
	}
	if err := exporter.Handle(message); err == nil {
		t.Fatal("ambiguous first update unexpectedly succeeded")
	}
	if err := exporter.Handle(message); err != nil {
		t.Fatalf("retry did not resume durable transition: %v", err)
	}
	depth, err := outbox.Depth()
	if err != nil || depth != 1 {
		t.Fatalf("fault notification was lost after ambiguous success: depth=%d err=%v", depth, err)
	}
	incomplete, err := wal.Incomplete()
	if err != nil || len(incomplete) != 0 {
		t.Fatalf("resumed WAL did not commit: %#v %v", incomplete, err)
	}
}

func TestRecoveryWebhookActionComesFromPolicyNotTaintCleanup(t *testing.T) {
	exporter, n, _, _, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	outbox, err := webhook.NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	exporter.outbox, exporter.webhookEnabled = outbox, true
	if _, err := n.EnsureCondition("012", "soft fault", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := exporter.Handle(&agenttypes.MonitorMessage{
		ID: "012", StatusCode: agenttypes.StatusOK, Action: "", Generation: "rev-1",
		TransitionTime: time.Now().UTC().Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	received := make(chan webhook.Event, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event webhook.Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Errorf("decode event: %v", err)
		}
		received <- event
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		outbox.Run(ctx, webhook.Config{URL: server.URL, Timeout: time.Second}, nil, nil)
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case event := <-received:
		if event.EventType != "recovery" || event.Action != "" {
			t.Fatalf("recovery reported cleanup as configured action: %#v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("recovery webhook was not delivered")
	}
}

func TestWebhookCapacityDeferralLeavesWALIntentWithoutRequeueingObservation(t *testing.T) {
	exporter, _, client, wal, _ := exporterFixture(t, agenttypes.DeploymentModeStandalone)
	// The constructor deliberately accepts a tiny test capacity. Production
	// configuration validation enforces its documented minimum.
	outbox, err := webhook.NewOutbox(filepath.Join(t.TempDir(), "outbox"), 1)
	if err != nil {
		t.Fatal(err)
	}
	exporter.outbox, exporter.webhookEnabled = outbox, true
	message := &agenttypes.MonitorMessage{
		ID: "013", StatusCode: agenttypes.StatusError, Generation: "rev-1",
		TransitionTime: time.Now().UTC(), Value: "fault",
	}
	queued, err := exporter.store.SaveObservationIntent(message)
	if err != nil || !queued {
		t.Fatalf("persist observation: queued=%t err=%v", queued, err)
	}
	if err := exporter.Handle(message); err != nil {
		t.Fatalf("deferred notification incorrectly requested stale observation retry: %v", err)
	}
	observations, err := exporter.store.LoadObservationIntents()
	if err != nil || len(observations) != 0 {
		t.Fatalf("committed observation was not acknowledged: %#v %v", observations, err)
	}
	incomplete, err := wal.Incomplete()
	if err != nil || len(incomplete) != 1 || incomplete[0].Phase != statepkg.PhaseCommitted ||
		!incomplete[0].NotificationRequired {
		t.Fatalf("notification intent was not retained in core WAL: %#v %v", incomplete, err)
	}
	current, err := client.CoreV1().Nodes().Get(context.Background(), "node-1", metav1.GetOptions{})
	if err != nil || len(current.Status.Conditions) != 1 {
		t.Fatalf("core condition was not committed before notification deferral: %#v %v", current, err)
	}
}
