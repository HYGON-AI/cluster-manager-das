package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"training-analysis/internal/config"
	"training-analysis/internal/kube"
	"training-analysis/internal/logsource"
	"training-analysis/internal/model"
)

type terminalDiscoveryStore struct {
	*submitterTestStore
	client *kube.Client
}

func (s *terminalDiscoveryStore) Discover(ctx context.Context) ([]model.WorkloadIdentity, error) {
	ids, err := s.client.Discover(ctx)
	if err == nil && len(ids) == 1 {
		s.identity = ids[0]
	}
	return ids, err
}

type retryLogSource struct {
	LogSource
	records []model.LogRecord
}

func (s *retryLogSource) Consume(ctx context.Context, _ model.WorkloadIdentity, _ map[string]model.PartitionCursor, sink logsource.PageSink) (model.SourceSummary, error) {
	summary := model.SourceSummary{Capabilities: model.SourceCapabilities{MultilineOrder: true}, AllPartitionsEmpty: len(s.records) == 0}
	if len(s.records) > 0 {
		page := model.SourcePage{Records: append([]model.LogRecord(nil), s.records...), Completeness: model.SearchCompleteness{Complete: true}, MultilineReady: true, Done: true}
		if err := sink(ctx, page); err != nil {
			return summary, err
		}
		summary.Records = len(s.records)
		s.records = nil
	}
	return summary, nil
}
func (*retryLogSource) ConsumePodBackfill(context.Context, model.WorkloadIdentity, model.PartitionIdentity, string, int64, int64, logsource.PageSink) (bool, error) {
	return true, nil
}

type retryRecordingParser struct {
	submitterTestParser
	messages []string
}

func (p *retryRecordingParser) Analyze(_ context.Context, _ string, state model.ParserState, records []model.LogRecord, _ bool) (model.ParserResult, error) {
	for _, record := range records {
		p.messages = append(p.messages, record.Message)
	}
	return model.ParserResult{NextState: state}, nil
}

// Uses the real Kubernetes discovery/terminal function and real controller Tick.
// Kubernetes HTTP responses and time are controlled; no shared controller or
// cluster is stopped, and the 20-minute retry window needs no wall-clock sleep.
func TestRayLongNativeRetryKeepsSessionAndParsesReplacementLogs(t *testing.T) {
	var mu sync.Mutex
	deployment, application := "Running", "RUNNING"
	setStatus := func(d, j string) { mu.Lock(); defer mu.Unlock(); deployment, application = d, j }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/apis/kubeflow.org/v1/pytorchjobs":
			_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "kubeflow.org/v1", "kind": "PyTorchJobList", "items": []any{}})
		case "/apis/ray.io/v1/rayjobs":
			mu.Lock()
			d, j := deployment, application
			mu.Unlock()
			status := map[string]any{"jobDeploymentStatus": d, "jobStatus": j}
			if d == "Complete" {
				status["endTime"] = "2026-10-30T01:21:00Z"
			}
			obj := map[string]any{"apiVersion": "ray.io/v1", "kind": "RayJob", "metadata": map[string]any{"namespace": "ns", "name": "ray", "uid": "ray-uid", "creationTimestamp": "2026-10-30T01:00:00Z", "labels": map[string]string{"primus-safe.workload.id": "workload", "primus-safe.workload.uid": "workload-uid", "primus-safe.workload.dispatch.count": "1"}}, "spec": map[string]any{"submissionMode": "K8sJobMode", "backoffLimit": 3}, "status": status}
			_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "ray.io/v1", "kind": "RayJobList", "items": []any{obj}})
		default:
			t.Errorf("unexpected Kubernetes request %s", req.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	discovery, err := kube.NewFromConfig(&rest.Config{Host: server.URL}, 200, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 30, 1, 0, 0, 0, time.UTC)
	podA := model.PodIdentity{Name: "submitter-a", UID: "pod-a", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "containerd://a", CreatedAt: now, PodPhase: "Running"}
	base := &submitterTestStore{state: kube.SessionState{Phase: "Running"}, slots: map[string]kube.SlotRecord{}, submitters: []model.PodIdentity{podA}}
	store := &terminalDiscoveryStore{submitterTestStore: base, client: discovery}
	source := &retryLogSource{}
	parser := &retryRecordingParser{}
	c := New(config.Config{MaxPodIncarnations: 20000, MaxSubmitterAttempts: 50, MaxWorkers: 1, ReconcileTimeout: time.Second, DrainSilence: 2 * time.Minute}, store, source, parser, "test")
	c.now = func() time.Time { return now }
	ctx := context.Background()
	if err = c.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	base.submitters = nil
	slot := base.slots[podA.UID]
	slot.Identity.PodPhase = "Failed"
	terminated := now
	slot.Identity.TerminatedAt = &terminated
	base.slots[podA.UID] = slot
	// All these phases may still contain the failed application status. Keep
	// recovering beyond both the drain silence and submitter hard-grace windows.
	for _, phase := range []string{"Running", "Retrying", "Initializing", "Retrying"} {
		now = now.Add(5 * time.Minute)
		setStatus(phase, "FAILED")
		if err = c.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if base.state.Phase == "Sealed" || base.state.DrainQuietSince != nil || base.findCalls != 5 {
		t.Fatalf("retry prematurely drained: phase=%s quiet=%v discoveryCalls=%d", base.state.Phase, base.state.DrainQuietSince, base.findCalls)
	}
	now = now.Add(time.Minute)
	setStatus("Running", "RUNNING")
	podB := podA
	podB.Name = "submitter-b"
	podB.UID = "pod-b"
	podB.ContainerID = "containerd://b"
	podB.CreatedAt = now
	base.submitters = []model.PodIdentity{podB}
	source.records = []model.LogRecord{{Pod: podB.Name, PodUID: podB.UID, Role: "submitter", Message: "step 0: {'train/loss': 1.25}"}}
	if err = c.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if base.state.Phase != "Running" || base.state.CurrentSubmitterAttemptUID != podB.UID || len(parser.messages) != 1 {
		t.Fatalf("replacement logs not parsed: phase=%s current=%s parsed=%v", base.state.Phase, base.state.CurrentSubmitterAttemptUID, parser.messages)
	}
	calls := base.findCalls
	setStatus("Complete", "SUCCEEDED")
	for i := 0; i < 6 && base.state.Phase != "Sealed"; i++ {
		now = now.Add(5 * time.Minute)
		if err = c.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if base.state.Phase != "Sealed" || base.findCalls != calls {
		t.Fatalf("actual RayJob completion did not seal: phase=%s calls=%d", base.state.Phase, base.findCalls)
	}
}

func TestPyTorchRunningAndTerminalDrainWithoutRayState(t *testing.T) {
	for _, outcome := range []string{"Succeeded", "Failed"} {
		t.Run(outcome, func(t *testing.T) {
			now := time.Date(2026, 10, 30, 1, 0, 0, 0, time.UTC)
			pod := model.PodIdentity{Name: "master-0", UID: "torch-pod", Role: "master", ContainerName: "pytorch", ContainerID: "containerd://torch", Ready: true, ReadySince: now}
			id := model.WorkloadIdentity{Namespace: "ns", JobName: "torch", JobKind: "PyTorchJob", WorkloadID: "torch", WorkloadUID: "torch-workload-uid", PyTorchJobUID: "torch-job-uid", Dispatch: "1", DispatchStart: now, Pods: []model.PodIdentity{pod}}
			store := &isolationTestStore{identities: []model.WorkloadIdentity{id}, stateByName: map[string]kube.SessionState{}, slotsByName: map[string]map[string]kube.SlotRecord{}, findCalls: map[string]int{}, submittersByUID: map[string][]model.PodIdentity{}}
			source := &retryLogSource{records: []model.LogRecord{{Pod: pod.Name, PodUID: pod.UID, Role: "master", Message: "iteration 1/10 loss=1.0"}}}
			parser := &retryRecordingParser{}
			c := New(config.Config{MaxPodIncarnations: 20000, MaxWorkers: 1, ReconcileTimeout: time.Second, DrainSilence: 2 * time.Minute, HangThreshold: time.Hour}, store, source, parser, "test")
			c.now = func() time.Time { return now }
			if err := c.Tick(context.Background()); err != nil {
				t.Fatal(err)
			}
			key := "ta-" + id.WorkloadUID
			if store.stateByName[key].Phase != "Running" || len(parser.messages) != 1 {
				t.Fatal("PyTorch running logs stopped")
			}
			store.identities[0].Terminal = true
			store.identities[0].TerminalAt = &now
			for i := 0; i < 3; i++ {
				now = now.Add(2 * time.Minute)
				if err := c.Tick(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			state := store.stateByName[key]
			if state.Phase != "Sealed" || len(state.SubmitterAttempts) != 0 || store.findCalls[id.WorkloadUID] != 0 {
				t.Fatalf("PyTorch %s drain changed or got Ray state: %+v", outcome, state)
			}
		})
	}
}
