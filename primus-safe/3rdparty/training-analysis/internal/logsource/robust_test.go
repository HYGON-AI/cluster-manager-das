package logsource

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"training-analysis/internal/model"
)

func TestEffectiveLogPrefersProcessedAndUnwrapsCRI(t *testing.T) {
	doc := sourceDocument{Log: `{"log":"hello\n","stream":"stdout"}`}
	message, stream := effectiveLog(doc)
	if message != "hello\n" || stream != "stdout" {
		t.Fatalf("got %q %q", message, stream)
	}
	doc.LogProcessed.Log = "processed"
	doc.LogProcessed.Stream = "stderr"
	message, stream = effectiveLog(doc)
	if message != "processed" || stream != "stderr" {
		t.Fatalf("got %q %q", message, stream)
	}
}

func TestEmptySearchDoesNotAdvanceCursorToGlobalHead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeRawEnvelope(t, w, json.RawMessage(`{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[]}}`))
	}))
	defer server.Close()
	s := NewRobust(server.URL, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	head := partitionHead{Identity: model.PartitionIdentity{Index: "node-2026.09.01", IndexUUID: "uuid", PrimaryShard: 0}, Term: 1, Head: 100, RefreshGen: 7}
	called := 0
	pages, records, _, backlog, err := s.readPartition(context.Background(), model.WorkloadIdentity{WorkloadID: "w", Dispatch: "1"}, head, 50, true, func(_ context.Context, page model.SourcePage) error {
		called++
		return nil
	})
	if err != nil || pages != 0 || records != 0 || called != 0 || backlog {
		t.Fatalf("empty search advanced state: pages=%d records=%d called=%d backlog=%t err=%v", pages, records, called, backlog, err)
	}
}

func TestSearchAdvancesOnlyToMaximumReturnedSeqNo(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var request rawRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.URI == "/_search/scroll" {
			writeRawEnvelope(t, w, json.RawMessage(`{"timed_out":false,"_shards":{"failed":0},"_scroll_id":"scroll-1","hits":{"hits":[]}}`))
			return
		}
		source := json.RawMessage(`{"@timestamp":"2026-09-01T00:00:01Z","message":"iteration 1/10","kubernetes":{"pod_name":"job-master-0","pod_id":"pod-uid","docker_id":"aaaaaaaaaaaa","container_name":"pytorch","host":"node-a","labels":{"training_kubeflow_org/replica-type":"master","primus-safe_workload_dispatch_count":"1"}}}`)
		response, _ := json.Marshal(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "_scroll_id": "scroll-1", "hits": map[string]any{"hits": []hit{{Index: "node-2026.09.01", ID: "98", SeqNo: 98, PrimaryTerm: 1, Source: source}, {Index: "node-2026.09.01", ID: "100", SeqNo: 100, PrimaryTerm: 1, Source: source}}}})
		writeRawEnvelope(t, w, response)
	}))
	defer server.Close()
	s := NewRobust(server.URL, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	head := partitionHead{Identity: model.PartitionIdentity{Index: "node-2026.09.01", IndexUUID: "uuid", PrimaryShard: 0}, Term: 1, Head: 101, RefreshGen: 7}
	identity := model.WorkloadIdentity{WorkloadID: "w", WorkloadUID: "wu", PyTorchJobUID: "ju", Dispatch: "1", DispatchStart: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), Pods: []model.PodIdentity{{Name: "job-master-0", UID: "pod-uid", Role: "master", ContainerName: "pytorch", ContainerID: "aaaaaaaaaaaa"}}}
	next := int64(-1)
	pages, records, _, backlog, err := s.readPartition(context.Background(), identity, head, 50, true, func(_ context.Context, page model.SourcePage) error {
		next = page.NextCursor
		return nil
	})
	if err != nil || pages != 1 || records != 2 || next != 100 || backlog || requests < 2 {
		t.Fatalf("pages=%d records=%d next=%d backlog=%t requests=%d err=%v", pages, records, next, backlog, requests, err)
	}
}

func TestMultilineCapabilityUsesSinglePrimaryShardSeqNo(t *testing.T) {
	for _, tc := range []struct {
		name, shards string
		want         bool
	}{{"single", "1", true}, {"multiple", "2", false}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request rawRequest
				_ = json.NewDecoder(r.Body).Decode(&request)
				if request.URI != "" && request.URI[len(request.URI)-8:] == "_mapping" {
					writeRawEnvelope(t, w, json.RawMessage(`{"node-x":{"mappings":{"properties":{"primus-safe_workload_id":{},"primus-safe_workload_dispatch_count":{},"training_kubeflow_org/replica-type":{}}}}}`))
					return
				}
				body, _ := json.Marshal(map[string]any{"node-x": map[string]any{"settings": map[string]string{"index.uuid": "uuid", "index.number_of_shards": tc.shards}}})
				writeRawEnvelope(t, w, body)
			}))
			defer server.Close()
			s := NewRobust(server.URL, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
			_, capabilities, err := s.discover(context.Background(), model.WorkloadIdentity{}, time.Now().Add(-time.Hour), time.Now())
			if err != nil || capabilities.MultilineOrder != tc.want {
				t.Fatalf("capabilities=%#v err=%v", capabilities, err)
			}
		})
	}
}

func TestRoleFiltersSupportRayJobAndPyTorchJob(t *testing.T) {
	rays := model.WorkloadIdentity{JobKind: "RayJob"}
	if !matchesRole(rays, "master", map[string]string{"ray_io/node-type": "head"}) {
		t.Fatal("RayJob head was not mapped to master")
	}
	if !matchesRole(rays, "worker", map[string]string{"ray_io/node-type": "worker"}) {
		t.Fatal("RayJob worker was not mapped to worker")
	}
	if matchesRole(rays, "worker", map[string]string{"ray_io/node-type": "head"}) {
		t.Fatal("RayJob head was accepted as worker")
	}
	if !matchesRole(rays, "submitter", map[string]string{}) {
		t.Fatal("verified submitter was rejected without a Ray node-type label")
	}

	pytorch := model.WorkloadIdentity{}
	if !matchesRole(pytorch, "master", map[string]string{"training_kubeflow_org/replica-type": "master"}) {
		t.Fatal("PyTorchJob master was not accepted")
	}
	if !matchesRole(pytorch, "worker", map[string]string{"training_kubeflow_org/replica-type": "worker"}) {
		t.Fatal("PyTorchJob worker was not accepted")
	}
	if got := requiredIndexFields(rays); len(got) != 2 {
		t.Fatalf("RayJob index fields=%v", got)
	}
	if got := requiredIndexFields(pytorch); len(got) != 3 || got[2] != "training_kubeflow_org/replica-type" {
		t.Fatalf("PyTorchJob index fields=%v", got)
	}
}

func TestRayQueryDoesNotRequireNodeTypeButPyTorchStillRequiresReplicaType(t *testing.T) {
	s := NewRobust("http://unused", "node-", 10, 1024, 1024*1024, time.Minute)
	rayBody, err := s.initialBody(model.WorkloadIdentity{JobKind: "RayJob", WorkloadID: "w", Dispatch: "1"}, -1, 20)
	if err != nil || strings.Contains(string(rayBody), "ray_io/node-type") {
		t.Fatalf("RayJob query unexpectedly requires node type: %s err=%v", rayBody, err)
	}
	if !strings.Contains(string(rayBody), "primus-safe_workload_id") || !strings.Contains(string(rayBody), "primus-safe_workload_dispatch_count") {
		t.Fatalf("RayJob identity filters missing: %s", rayBody)
	}
	pytorchBody, err := s.initialBody(model.WorkloadIdentity{WorkloadID: "w", Dispatch: "1"}, -1, 20)
	if err != nil || !strings.Contains(string(pytorchBody), "training_kubeflow_org/replica-type") {
		t.Fatalf("PyTorchJob role filter changed: %s err=%v", pytorchBody, err)
	}
}

func TestRayMetricsTargetSubmitterWhilePyTorchTargetsStayUnchanged(t *testing.T) {
	pods := []model.PodIdentity{
		{Name: "head", Role: "master", ReplicaIndex: 0},
		{Name: "worker", Role: "worker", ReplicaIndex: 0},
		{Name: "submitter", Role: "submitter", ReplicaIndex: 0},
	}
	ray := model.WorkloadIdentity{JobKind: "RayJob", SubmissionMode: "K8sJobMode", Pods: pods}
	if targets := ray.MetricTargets(); len(targets) != 1 {
		t.Fatalf("RayJob metric targets=%v", targets)
	} else if _, ok := targets["submitter"]; !ok {
		t.Fatalf("RayJob submitter missing from metric targets=%v", targets)
	}
	directRay := model.WorkloadIdentity{JobKind: "RayJob", SubmissionMode: "DirectMode", Pods: pods}
	if targets := directRay.MetricTargets(); len(targets) != 2 {
		t.Fatalf("DirectMode RayJob metric targets changed=%v", targets)
	}
	pytorch := model.WorkloadIdentity{Pods: pods}
	if targets := pytorch.MetricTargets(); len(targets) != 2 {
		t.Fatalf("PyTorchJob metric targets=%v", targets)
	}
}

func TestSubmitterRecordRequiresStoredUIDNameContainerAndDispatch(t *testing.T) {
	s := NewRobust("http://unused", "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	identity := model.WorkloadIdentity{
		JobKind: "RayJob", WorkloadUID: "workload-uid", PyTorchJobUID: "rayjob-uid", Dispatch: "1",
		DispatchStart: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		Pods:          []model.PodIdentity{{Name: "job-submitter-abc", UID: "submitter-pod-uid", Role: "submitter", ReplicaIndex: 0, ContainerName: "ray-job-submitter", ContainerID: "docker://aaaaaaaaaaaa"}},
	}
	partition := model.PartitionIdentity{Index: "node-2026.09.01", IndexUUID: "uuid", PrimaryShard: 0}
	document := func(podName, podUID, containerID, dispatch string) hit {
		source, _ := json.Marshal(map[string]any{
			"@timestamp": "2026-09-01T00:00:01Z", "message": "step 0: {'train/loss': 1.0}",
			"kubernetes": map[string]any{
				"pod_name": podName, "pod_id": podUID, "docker_id": containerID, "container_name": "ray-job-submitter",
				"labels": map[string]string{"primus-safe_workload_dispatch_count": dispatch},
			},
		})
		return hit{Index: partition.Index, ID: "1", SeqNo: 1, PrimaryTerm: 1, Source: source}
	}
	if _, got := s.toRecord(document("job-submitter-abc", "submitter-pod-uid", "aaaaaaaaaaaa", "1"), identity, partition); got != "accepted" {
		t.Fatalf("submitter log rejected: %s", got)
	}
	for _, tc := range []struct{ name, podName, podUID, containerID, dispatch, want string }{
		{"foreign Pod", "job-submitter-abc", "other-pod-uid", "aaaaaaaaaaaa", "1", "foreign"},
		{"wrong name", "other-name", "submitter-pod-uid", "aaaaaaaaaaaa", "1", "identity-contradiction"},
		{"wrong container", "job-submitter-abc", "submitter-pod-uid", "bbbbbbbbbbbb", "1", "container-epoch-mismatch"},
		{"old dispatch", "job-submitter-abc", "submitter-pod-uid", "aaaaaaaaaaaa", "2", "dispatch-mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := s.toRecord(document(tc.podName, tc.podUID, tc.containerID, tc.dispatch), identity, partition); got != tc.want {
				t.Fatalf("decision=%s, want %s", got, tc.want)
			}
		})
	}
}

func TestConsumePodBackfillWaitsForPrimaryCheckpoint(t *testing.T) {
	searches := 0
	refreshes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request rawRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(request.URI, "_search") {
			searches++
		}
		if strings.Contains(request.URI, "_refresh") && !strings.Contains(request.URI, "_stats") {
			refreshes++
		}
		switch {
		case strings.Contains(request.URI, "_stats/refresh"):
			writeRawEnvelope(t, w, json.RawMessage(`{"indices":{"node-2026.09.01":{"uuid":"uuid","shards":{"0":[{"routing":{"primary":true},"refresh":{"total":7},"seq_no":{"max_seq_no":100,"local_checkpoint":70},"retention_leases":{"primary_term":1}}]}}}}`))
		case strings.Contains(request.URI, "_mapping"):
			writeRawEnvelope(t, w, json.RawMessage(`{"node-2026.09.01":{"mappings":{"properties":{"kubernetes":{"properties":{"pod_id":{"type":"text","fields":{"keyword":{"type":"keyword"}}}}}}}}}`))
		default:
			writeRawEnvelope(t, w, json.RawMessage(`{"timed_out":false,"_shards":{"failed":0},"hits":{"hits":[]}}`))
		}
	}))
	defer server.Close()
	s := NewRobust(server.URL, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	identity := model.WorkloadIdentity{JobKind: "RayJob", Pods: []model.PodIdentity{{UID: "pod-uid", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "aaaaaaaaaaaa"}}}
	partition := model.PartitionIdentity{Index: "node-2026.09.01", IndexUUID: "uuid", PrimaryShard: 0}
	done, err := s.ConsumePodBackfill(context.Background(), identity, partition, "pod-uid", -1, 90, func(context.Context, model.SourcePage) error {
		t.Fatal("sink called before primary checkpoint reached upper bound")
		return nil
	})
	if err != nil || done || searches != 0 || refreshes != 0 {
		t.Fatalf("done=%v searches=%d refreshes=%d err=%v", done, searches, refreshes, err)
	}
}

func TestConsumePodBackfillQueriesOnlySubmitterAndAdvancesObservedSeqNo(t *testing.T) {
	searchBody := ""
	refreshes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request rawRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		switch {
		case strings.Contains(request.URI, "_stats/refresh"):
			writeRawEnvelope(t, w, json.RawMessage(`{"indices":{"node-2026.09.01":{"uuid":"uuid","shards":{"0":[{"routing":{"primary":true},"refresh":{"total":8},"seq_no":{"max_seq_no":100,"local_checkpoint":100},"retention_leases":{"primary_term":1}}]}}}}`))
		case strings.HasSuffix(request.URI, "/_refresh"):
			refreshes++
			writeRawEnvelope(t, w, json.RawMessage(`{"_shards":{"total":1,"successful":1,"failed":0}}`))
		case strings.Contains(request.URI, "_mapping"):
			writeRawEnvelope(t, w, json.RawMessage(`{"node-2026.09.01":{"mappings":{"properties":{"kubernetes":{"properties":{"pod_id":{"type":"text","fields":{"keyword":{"type":"keyword"}}}}}}}}}`))
		case strings.Contains(request.URI, "_search") && request.URI != "/_search/scroll":
			searchBody = string(request.Body)
			source := json.RawMessage(`{"@timestamp":"2026-09-01T00:00:01Z","message":"step 0: {'train/loss': 1.0}","kubernetes":{"pod_name":"job-submitter-abc","pod_id":"pod-uid","docker_id":"aaaaaaaaaaaa","container_name":"ray-job-submitter","labels":{"primus-safe_workload_dispatch_count":"1"}}}`)
			body, _ := json.Marshal(map[string]any{"timed_out": false, "_shards": map[string]any{"failed": 0}, "_scroll_id": "scroll-1", "hits": map[string]any{"hits": []hit{{Index: "node-2026.09.01", ID: "80", SeqNo: 80, PrimaryTerm: 1, Source: source}}}})
			writeRawEnvelope(t, w, body)
		case request.URI == "/_search/scroll":
			writeRawEnvelope(t, w, json.RawMessage(`{"timed_out":false,"_shards":{"failed":0},"_scroll_id":"scroll-1","hits":{"hits":[]}}`))
		default:
			writeRawEnvelope(t, w, json.RawMessage(`{}`))
		}
	}))
	defer server.Close()
	s := NewRobust(server.URL, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	identity := model.WorkloadIdentity{JobKind: "RayJob", WorkloadID: "w", WorkloadUID: "wu", PyTorchJobUID: "ju", Dispatch: "1", DispatchStart: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), Pods: []model.PodIdentity{{Name: "job-submitter-abc", UID: "pod-uid", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "aaaaaaaaaaaa"}}}
	partition := model.PartitionIdentity{Index: "node-2026.09.01", IndexUUID: "uuid", PrimaryShard: 0}
	pages := 0
	done, err := s.ConsumePodBackfill(context.Background(), identity, partition, "pod-uid", -1, 90, func(_ context.Context, page model.SourcePage) error {
		pages++
		if page.NextCursor != 80 || len(page.Records) != 1 || page.Records[0].PodUID != "pod-uid" {
			t.Errorf("unexpected page: %+v", page)
		}
		return nil
	})
	if err != nil || !done || pages != 1 || refreshes != 1 || !strings.Contains(searchBody, "kubernetes.pod_id.keyword") || !strings.Contains(searchBody, "pod-uid") {
		t.Fatalf("done=%v pages=%d refreshes=%d search=%s err=%v", done, pages, refreshes, searchBody, err)
	}
}

func TestConsumePodBackfillRejectsFailedRefresh(t *testing.T) {
	searches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request rawRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		switch {
		case strings.Contains(request.URI, "_stats/refresh"):
			writeRawEnvelope(t, w, json.RawMessage(`{"indices":{"node-2026.09.01":{"uuid":"uuid","shards":{"0":[{"routing":{"primary":true},"refresh":{"total":8},"seq_no":{"max_seq_no":100,"local_checkpoint":100},"retention_leases":{"primary_term":1}}]}}}}`))
		case strings.HasSuffix(request.URI, "/_refresh"):
			writeRawEnvelope(t, w, json.RawMessage(`{"_shards":{"total":1,"successful":0,"failed":1}}`))
		default:
			searches++
			writeRawEnvelope(t, w, json.RawMessage(`{}`))
		}
	}))
	defer server.Close()
	s := NewRobust(server.URL, "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	identity := model.WorkloadIdentity{JobKind: "RayJob", Pods: []model.PodIdentity{{UID: "pod-uid", Role: "submitter", ContainerName: "ray-job-submitter", ContainerID: "aaaaaaaaaaaa"}}}
	partition := model.PartitionIdentity{Index: "node-2026.09.01", IndexUUID: "uuid", PrimaryShard: 0}
	done, err := s.ConsumePodBackfill(context.Background(), identity, partition, "pod-uid", -1, 90, func(context.Context, model.SourcePage) error { return nil })
	if err == nil || done || searches != 0 {
		t.Fatalf("failed refresh was accepted: done=%v searches=%d err=%v", done, searches, err)
	}
}

func writeRawEnvelope(t *testing.T, w http.ResponseWriter, body json.RawMessage) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{"meta": map[string]any{"code": 0}, "data": map[string]any{"status_code": 200, "body": body}}); err != nil {
		t.Fatal(err)
	}
}

func TestToRecordFiltersMainContainer(t *testing.T) {
	s := NewRobust("http://unused", "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	identity := model.WorkloadIdentity{Dispatch: "1", DispatchStart: time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC), Pods: []model.PodIdentity{{Name: "job-worker-0", UID: "pod-uid", Role: "worker", ReplicaIndex: 0, ContainerName: "pytorch", ContainerID: "containerd://0123456789abcdef"}}}
	source := map[string]any{
		"@timestamp":    "2026-08-27T02:05:35Z",
		"log_processed": map[string]any{"log": "iteration 1/10", "stream": "stdout"},
		"kubernetes": map[string]any{
			"pod_name": "job-worker-0", "pod_id": "pod-uid", "docker_id": "bbbbbbbbbbbbbbbb", "container_name": "sidecar", "host": "node-a",
			"labels": map[string]string{"training_kubeflow_org/replica-type": "worker", "primus-safe_workload_dispatch_count": "1"},
		},
	}
	raw, _ := json.Marshal(source)
	_, decision := s.toRecord(hit{Index: "node-2026.08.27", ID: "1", Source: raw}, identity, model.PartitionIdentity{Index: "node-2026.08.27", IndexUUID: "uuid", PrimaryShard: 0})
	if decision != "non-main-container" {
		t.Fatalf("sidecar should be filtered: decision=%s", decision)
	}
}

func TestToRecordStrictDispatchPodAndContainerIdentity(t *testing.T) {
	s := NewRobust("http://unused", "node-", 10, 1024*1024, 16*1024*1024, time.Minute)
	identity := model.WorkloadIdentity{Dispatch: "2", DispatchStart: time.Date(2026, 8, 27, 0, 0, 0, 0, time.UTC), Pods: []model.PodIdentity{{Name: "job-master-0", UID: "new-pod", Role: "master", ContainerName: "pytorch", ContainerID: "containerd://aaaaaaaaaaaa"}}}
	document := func(podUID, containerID, dispatch string) hit {
		source := map[string]any{"@timestamp": "2026-08-27T02:05:35Z", "message": "iteration 1/10", "kubernetes": map[string]any{
			"pod_name": "job-master-0", "pod_id": podUID, "docker_id": containerID, "container_name": "pytorch",
			"labels": map[string]string{"training_kubeflow_org/replica-type": "master", "primus-safe_workload_dispatch_count": dispatch},
		}}
		raw, _ := json.Marshal(source)
		return hit{Index: "node-2026.08.27", ID: podUID + containerID, SeqNo: 1, PrimaryTerm: 1, Source: raw}
	}
	partition := model.PartitionIdentity{Index: "node-2026.08.27", IndexUUID: "uuid", PrimaryShard: 0}
	if _, got := s.toRecord(document("new-pod", "aaaaaaaaaaaa", "2"), identity, partition); got != "accepted" {
		t.Fatalf("matching identity: %s", got)
	}
	if _, got := s.toRecord(document("old-pod", "bbbbbbbbbbbb", "1"), identity, partition); got != "dispatch-mismatch" {
		t.Fatalf("wrong dispatch: %s", got)
	}
	if _, got := s.toRecord(document("old-pod", "bbbbbbbbbbbb", "2"), identity, partition); got != "foreign" {
		t.Fatalf("self-consistent foreign identity: %s", got)
	}
	if _, got := s.toRecord(document("new-pod", "bbbbbbbbbbbb", "2"), identity, partition); got != "container-epoch-mismatch" {
		t.Fatalf("same Pod restart: %s", got)
	}
}

func TestIndicesAreDateScoped(t *testing.T) {
	s := NewRobust("http://unused", "node-", 10, 1024, 16*1024*1024, time.Minute)
	got := s.indices(time.Date(2026, 8, 26, 23, 0, 0, 0, time.UTC), time.Date(2026, 8, 28, 1, 0, 0, 0, time.UTC))
	want := "node-2026.08.26,node-2026.08.27,node-2026.08.28"
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
