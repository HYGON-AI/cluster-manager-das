package controller

import (
	"context"
	"testing"
	"time"

	"training-analysis/internal/config"
	"training-analysis/internal/kube"
	"training-analysis/internal/logsource"
	"training-analysis/internal/model"
)

type submitterTestStore struct {
	KubeStore
	identity   model.WorkloadIdentity
	state      kube.SessionState
	slots      map[string]kube.SlotRecord
	findCalls  int
	submitters []model.PodIdentity
}

func (s *submitterTestStore) GarbageCollect(context.Context, time.Time) error { return nil }
func (s *submitterTestStore) Discover(context.Context) ([]model.WorkloadIdentity, error) {
	return []model.WorkloadIdentity{s.identity}, nil
}
func (s *submitterTestStore) ListOpenSessions(context.Context) ([]kube.OpenSession, error) {
	return nil, nil
}
func (s *submitterTestStore) LoadOrCreateSession(context.Context, model.WorkloadIdentity) (kube.OpenSession, error) {
	s.state.EnsureMaps()
	return kube.OpenSession{Name: "ta-test", UID: "session-uid", Identity: s.identity, State: s.state}, nil
}
func (s *submitterTestStore) FindRaySubmitters(context.Context, model.WorkloadIdentity) ([]model.PodIdentity, error) {
	s.findCalls++
	return append([]model.PodIdentity(nil), s.submitters...), nil
}
func (s *submitterTestStore) EnsurePodShards(_ context.Context, identity model.WorkloadIdentity, _, _ string, _ int64, _ int) (map[string]kube.SlotRecord, bool, error) {
	changed := false
	for _, pod := range identity.Pods {
		if pod.Role == "submitter" && pod.UID != "" && pod.ContainerName != "" && pod.ContainerID != "" {
			if _, found := s.slots[pod.UID]; !found {
				s.slots[pod.UID] = kube.SlotRecord{Identity: pod}
				changed = true
			}
		}
	}
	return s.slots, changed, nil
}
func (s *submitterTestStore) RefreshSnapshot(_ context.Context, _, _ string, state kube.SessionState) (kube.SessionState, error) {
	return state, nil
}
func (s *submitterTestStore) SaveSession(_ context.Context, _, _ string, state kube.SessionState) error {
	s.state = state
	return nil
}
func (s *submitterTestStore) LoadParserState(context.Context, string, string, int64) (model.ParserState, error) {
	return model.ParserState{}, nil
}
func (s *submitterTestStore) CanWrite(context.Context, model.WorkloadIdentity) error { return nil }
func (s *submitterTestStore) CommitPage(_ context.Context, req kube.CommitRequest) (kube.SessionState, error) {
	return req.ProposedState, nil
}

type submitterTestSource struct{ LogSource }

func (submitterTestSource) Consume(context.Context, model.WorkloadIdentity, map[string]model.PartitionCursor, logsource.PageSink) (model.SourceSummary, error) {
	return model.SourceSummary{Capabilities: model.SourceCapabilities{MultilineOrder: true}, AllPartitionsEmpty: true}, nil
}

type submitterTestParser struct{ Parser }

func (submitterTestParser) Resize(context.Context, int) error { return nil }

func TestSubmitterDiscoveryContinuesEveryPollUntilRayJobTerminal(t *testing.T) {
	podA := model.PodIdentity{Name: "submitter-a", UID: "pod-a", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "containerd://a", CreatedAt: time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC), PodPhase: "Running", BatchJobBackoffLimit: 6}
	podB := model.PodIdentity{Name: "submitter-b", UID: "pod-b", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "containerd://b", CreatedAt: podA.CreatedAt.Add(time.Minute), PodPhase: "Running", BatchJobBackoffLimit: 6}
	store := &submitterTestStore{
		identity: model.WorkloadIdentity{Namespace: "ns", JobName: "ray-job", JobKind: "RayJob", SubmissionMode: "K8sJobMode", WorkloadID: "workload", WorkloadUID: "workload-uid", Dispatch: "1", PyTorchJobUID: "ray-job-uid", RayJobBackoffLimit: 2},
		state:    kube.SessionState{Phase: "Running"}, slots: map[string]kube.SlotRecord{},
	}
	controller := New(config.Config{MaxPodIncarnations: 20000, MaxSubmitterAttempts: 50, MaxWorkers: 1, ReconcileTimeout: time.Second, DrainSilence: time.Minute}, store, submitterTestSource{}, submitterTestParser{}, "test")
	now := time.Date(2026, 9, 30, 10, 0, 0, 0, time.UTC)
	controller.now = func() time.Time { return now }
	ctx := context.Background()
	if err := controller.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if store.findCalls != 1 || len(store.slots) != 0 {
		t.Fatalf("first poll should discover nothing: calls=%d slots=%d", store.findCalls, len(store.slots))
	}

	store.submitters = []model.PodIdentity{podA}
	now = now.Add(10 * time.Second)
	if err := controller.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if store.findCalls != 2 || len(store.slots) != 1 || store.state.CurrentSubmitterAttemptUID != podA.UID || len(store.state.SubmitterAttempts) != 1 {
		t.Fatalf("first complete attempt not captured: calls=%d slots=%d current=%q attempts=%d", store.findCalls, len(store.slots), store.state.CurrentSubmitterAttemptUID, len(store.state.SubmitterAttempts))
	}

	// A complete Pod-A must not disable discovery on later reconciles.
	now = now.Add(10 * time.Second)
	if err := controller.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if store.findCalls != 3 || len(store.state.SubmitterAttempts) != 1 {
		t.Fatalf("same UID should be a no-op but still queried: calls=%d attempts=%d", store.findCalls, len(store.state.SubmitterAttempts))
	}

	store.submitters = []model.PodIdentity{podA, podB}
	now = now.Add(10 * time.Second)
	if err := controller.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if store.findCalls != 4 || len(store.slots) != 2 || store.state.CurrentSubmitterAttemptUID != podB.UID || len(store.state.SubmitterAttempts) != 2 {
		t.Fatalf("replacement attempt was not captured: calls=%d slots=%d current=%q attempts=%d", store.findCalls, len(store.slots), store.state.CurrentSubmitterAttemptUID, len(store.state.SubmitterAttempts))
	}
	if store.state.SubmitterAttempts[0].Pod.UID != podA.UID || store.state.SubmitterAttempts[1].Pod.UID != podB.UID {
		t.Fatalf("attempt history order/identity incorrect: %+v", store.state.SubmitterAttempts)
	}

	store.identity.Terminal = true
	now = now.Add(10 * time.Second)
	if err := controller.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if store.findCalls != 4 {
		t.Fatalf("RayJob terminal must stop discovery: calls=%d", store.findCalls)
	}
}

type isolationTestStore struct {
	KubeStore
	identities      []model.WorkloadIdentity
	stateByName     map[string]kube.SessionState
	slotsByName     map[string]map[string]kube.SlotRecord
	findCalls       map[string]int
	submittersByUID map[string][]model.PodIdentity
}

func (s *isolationTestStore) GarbageCollect(context.Context, time.Time) error { return nil }
func (s *isolationTestStore) Discover(context.Context) ([]model.WorkloadIdentity, error) {
	return s.identities, nil
}
func (s *isolationTestStore) ListOpenSessions(context.Context) ([]kube.OpenSession, error) {
	return nil, nil
}
func (s *isolationTestStore) LoadOrCreateSession(_ context.Context, identity model.WorkloadIdentity) (kube.OpenSession, error) {
	name := "ta-" + identity.WorkloadUID
	state := s.stateByName[name]
	state.EnsureMaps()
	s.stateByName[name] = state
	return kube.OpenSession{Name: name, UID: "session-" + identity.WorkloadUID, Identity: identity, State: state}, nil
}
func (s *isolationTestStore) FindRaySubmitters(_ context.Context, identity model.WorkloadIdentity) ([]model.PodIdentity, error) {
	s.findCalls[identity.WorkloadUID]++
	return s.submittersByUID[identity.WorkloadUID], nil
}
func (s *isolationTestStore) EnsurePodShards(_ context.Context, identity model.WorkloadIdentity, sessionName, _ string, _ int64, _ int) (map[string]kube.SlotRecord, bool, error) {
	slots := s.slotsByName[sessionName]
	if slots == nil {
		slots = map[string]kube.SlotRecord{}
		s.slotsByName[sessionName] = slots
	}
	changed := false
	for _, pod := range identity.Pods {
		if pod.UID != "" && pod.ContainerID != "" && pod.ContainerName != "" {
			if _, ok := slots[pod.UID]; !ok {
				slots[pod.UID] = kube.SlotRecord{Identity: pod}
				changed = true
			}
		}
	}
	return slots, changed, nil
}
func (s *isolationTestStore) RefreshSnapshot(_ context.Context, _, _ string, state kube.SessionState) (kube.SessionState, error) {
	return state, nil
}
func (s *isolationTestStore) SaveSession(_ context.Context, _, name string, state kube.SessionState) error {
	s.stateByName[name] = state
	return nil
}
func (s *isolationTestStore) LoadParserState(context.Context, string, string, int64) (model.ParserState, error) {
	return model.ParserState{}, nil
}
func (s *isolationTestStore) CanWrite(context.Context, model.WorkloadIdentity) error { return nil }
func (s *isolationTestStore) CommitPage(_ context.Context, req kube.CommitRequest) (kube.SessionState, error) {
	return req.ProposedState, nil
}

func TestConcurrentTrainingAndRayJobKeepSubmitterDiscoverySessionScoped(t *testing.T) {
	rayUID := "ray-workload-uid"
	trainingUID := "training-workload-uid"
	ray := model.WorkloadIdentity{Namespace: "ns", JobName: "ray", JobKind: "RayJob", SubmissionMode: "K8sJobMode", WorkloadID: "same-label", WorkloadUID: rayUID, Dispatch: "1", PyTorchJobUID: "ray-owner"}
	training := model.WorkloadIdentity{Namespace: "ns", JobName: "training", JobKind: "PyTorchJob", WorkloadID: "same-label", WorkloadUID: trainingUID, Dispatch: "1", PyTorchJobUID: "training-owner"}
	pod := model.PodIdentity{Name: "ray-submitter", UID: "ray-pod-uid", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "containerd://ray"}
	store := &isolationTestStore{
		identities: []model.WorkloadIdentity{training, ray}, stateByName: map[string]kube.SessionState{}, slotsByName: map[string]map[string]kube.SlotRecord{},
		findCalls: map[string]int{}, submittersByUID: map[string][]model.PodIdentity{rayUID: {pod}},
	}
	controller := New(config.Config{MaxPodIncarnations: 20000, MaxSubmitterAttempts: 50, MaxWorkers: 1, ReconcileTimeout: time.Second, DrainSilence: time.Minute}, store, submitterTestSource{}, submitterTestParser{}, "test")
	if err := controller.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.findCalls[rayUID] != 1 || store.findCalls[trainingUID] != 0 {
		t.Fatalf("submitter discovery crossed workload types: calls=%v", store.findCalls)
	}
	if state := store.stateByName["ta-"+trainingUID]; state.CurrentSubmitterAttemptUID != "" || len(state.SubmitterAttempts) != 0 {
		t.Fatalf("RayJob submitter state leaked into Training Session: %+v", state)
	}
	if state := store.stateByName["ta-"+rayUID]; state.CurrentSubmitterAttemptUID != pod.UID || len(state.SubmitterAttempts) != 1 {
		t.Fatalf("RayJob attempt missing from its own Session: %+v", state)
	}
}
