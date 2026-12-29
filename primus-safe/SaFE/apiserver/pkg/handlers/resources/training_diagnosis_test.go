/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"context"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	dbclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client"
	mockclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client/mock"
)

func TestListTrainingAnalysisObjectsFiltersWorkload(t *testing.T) {
	session := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "analysis.primus-safe.io/v1alpha1",
		"kind":       "TrainingAnalysisSession",
		"metadata": map[string]interface{}{
			"name": "ta-current", "namespace": "ws-1", "uid": "session-uid",
		},
		"spec": map[string]interface{}{
			"workloadID": "training-a", "workloadUID": "safe-uid-a", "dispatch": "2", "pytorchJobName": "training-a",
			"pytorchJobUID": "job-uid-2", "dispatchStart": "2026-08-28T06:00:00Z",
		},
		"status": map[string]interface{}{"state": map[string]interface{}{
			"phase": "Running", "committedEpoch": int64(2), "snapshotRevision": int64(3),
			"expectedPods": int64(2), "observedPods": int64(1),
			"metrics": map[string]interface{}{
				"master-0": map[string]interface{}{"role": "master", "eventTime": "2026-08-28T06:01:02Z", "values": map[string]interface{}{"iteration": float64(67), "loss": 7.9}},
				"worker-0": map[string]interface{}{"role": "worker", "eventTime": "2026-08-28T06:01:03Z", "values": map[string]interface{}{"iteration": float64(68), "totalIterations": float64(50000), "consumedSamples": float64(2176), "loss": 7.78, "grad": 1.762, "tflops": 97.9, "stepTimeMs": 1007.8}},
			},
		}},
	}}
	shard := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisShard",
		"metadata": map[string]interface{}{"name": "shard-1", "namespace": "ws-1", "uid": "shard-uid"},
		"spec":     map[string]interface{}{"sessionRef": "ta-current", "mappingUID": "mapping-1"},
		"status": map[string]interface{}{"versions": map[string]interface{}{"currentCommitted": map[string]interface{}{
			"epoch": int64(2), "mappingUid": "mapping-1", "mappingGeneration": int64(1),
			"slots": []interface{}{map[string]interface{}{"name": "training-a-worker-0", "uid": "pod-uid", "node": "node-1", "role": "worker", "replicaIndex": int64(0)}},
		}}},
	}}
	event := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "analysis.primus-safe.io/v1alpha1",
		"kind":       "TrainingAnalysisEvent",
		"metadata": map[string]interface{}{
			"name": "event-current", "namespace": "ws-1",
		},
		"spec": map[string]interface{}{
			"workloadID": "training-a", "workloadUID": "safe-uid-a", "sessionRef": "ta-current", "dispatch": "2",
			"pytorchJobName": "training-a", "pytorchJobUID": "job-uid-2",
			"rule": "nccl-timeout",
		},
		"status": map[string]interface{}{"versions": map[string]interface{}{"currentCommitted": map[string]interface{}{
			"epoch": int64(2), "rule": "nccl-timeout", "category": "CollectiveTimeout", "severity": "Critical",
			"firstSeen": "2026-08-28T06:01:00Z", "lastSeen": "2026-08-28T06:01:01Z", "detectedAt": "2026-08-28T06:01:02Z", "lastDetectedAt": "2026-08-28T06:01:02Z",
			"occurrences": int64(1), "affectedPodCount": int64(1), "affectedNodeCount": int64(1), "workerCount": int64(1), "rankCount": int64(1), "open": true,
			"podBitmaps":      []interface{}{map[string]interface{}{"shardName": "shard-1", "shardUid": "shard-uid", "mappingUid": "mapping-1", "mappingGeneration": int64(1), "bitmap": "AQ=="}},
			"samples":         []interface{}{map[string]interface{}{"evidenceId": "e-1", "eventTime": "2026-08-28T06:01:00Z", "message": "collective timed out", "pod": "training-a-worker-0", "podUid": "pod-uid", "node": "node-1", "role": "worker", "rank": int64(7)}},
			"executedActions": []interface{}{}, "suggestedActions": []interface{}{"inspect raw log context"},
		}}},
	}}
	foreign := event.DeepCopy()
	foreign.SetName("event-foreign")
	_ = unstructured.SetNestedField(foreign.Object, "training-b", "spec", "workloadID")

	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			trainingAnalysisSessionGVR: "TrainingAnalysisSessionList",
			trainingAnalysisEventGVR:   "TrainingAnalysisEventList",
			trainingAnalysisShardGVR:   "TrainingAnalysisShardList",
		},
		session, event, foreign, shard,
	)
	sessions, events, progress, err := listTrainingAnalysisObjects(context.Background(), client, "ws-1", "training-a", "safe-uid-a")

	assert.NoError(t, err)
	if assert.Len(t, sessions, 1) {
		assert.Equal(t, "2", sessions[0].Dispatch)
		assert.Equal(t, 1, sessions[0].ObservedPods)
	}
	if assert.Len(t, events, 1) {
		assert.Equal(t, "nccl-timeout", events[0].Rule)
		assert.Equal(t, int64(7), *events[0].Rank)
		assert.Equal(t, []string{"node-1"}, events[0].NodeSamples)
	}
	if assert.NotNil(t, progress) {
		assert.Equal(t, float64(68), *progress.Iteration)
		assert.Equal(t, float64(2176), *progress.ConsumedSamples)
		assert.Equal(t, 7.78, *progress.Loss)
		assert.Equal(t, 1.762, *progress.GradNorm)
	}
}

func TestLatestTrainingProgressDoesNotFallBackToOlderDispatch(t *testing.T) {
	items := []unstructured.Unstructured{
		{Object: map[string]interface{}{"metadata": map[string]interface{}{"name": "old"}, "spec": map[string]interface{}{"dispatch": "1"}, "status": map[string]interface{}{"state": map[string]interface{}{"metrics": map[string]interface{}{"master-0": map[string]interface{}{"eventTime": "2026-09-02T01:00:00Z", "values": map[string]interface{}{"iteration": float64(10)}}}}}}},
		{Object: map[string]interface{}{"metadata": map[string]interface{}{"name": "new"}, "spec": map[string]interface{}{"dispatch": "2"}, "status": map[string]interface{}{"state": map[string]interface{}{"metrics": map[string]interface{}{"master-0": map[string]interface{}{"eventTime": "2026-09-02T02:00:00Z", "values": map[string]interface{}{"loss": 1.0}}}}}}},
	}

	progress := latestTrainingProgress(items, map[string]int64{"old": 1, "new": 1})

	assert.Nil(t, progress)
}

func TestLatestTrainingProgressChoosesNewestAndMasterOnTie(t *testing.T) {
	item := unstructured.Unstructured{Object: map[string]interface{}{
		"metadata": map[string]interface{}{"name": "current"},
		"spec":     map[string]interface{}{"dispatch": "3"},
		"status": map[string]interface{}{"state": map[string]interface{}{"metrics": map[string]interface{}{
			"master-0": map[string]interface{}{"eventTime": "2026-09-02T03:00:00Z", "values": map[string]interface{}{"epoch": float64(3), "loss": 2.75, "gnorm": 0.91}},
			"worker-0": map[string]interface{}{"eventTime": "2026-09-02T02:59:59Z", "values": map[string]interface{}{"iteration": float64(99)}},
			"worker-7": map[string]interface{}{"eventTime": "2026-09-02T03:00:00Z", "values": map[string]interface{}{"iteration": float64(100)}},
		}}},
	}}

	progress := latestTrainingProgress([]unstructured.Unstructured{item}, map[string]int64{"current": 1})

	if assert.NotNil(t, progress) {
		assert.Equal(t, float64(3), *progress.Epoch)
		assert.Nil(t, progress.Iteration)
		assert.Equal(t, 0.91, *progress.GradNorm)
	}
}

func TestLatestTrainingProgressRejectsInvalidIdentitySession(t *testing.T) {
	item := unstructured.Unstructured{Object: map[string]interface{}{
		"metadata": map[string]interface{}{"name": "unaccepted"}, "spec": map[string]interface{}{"dispatch": "1"},
		"status": map[string]interface{}{"state": map[string]interface{}{"metrics": map[string]interface{}{"master-0": map[string]interface{}{"eventTime": "2026-09-02T03:00:00Z", "values": map[string]interface{}{"iteration": float64(1)}}}}},
	}}
	assert.Nil(t, latestTrainingProgress([]unstructured.Unstructured{item}, map[string]int64{}))
}

func TestBuildTrainingOperatorEventsOnlyIncludesFaultTransitions(t *testing.T) {
	now := metav1.NewTime(time.Date(2026, 8, 28, 6, 0, 0, 0, time.UTC))
	workload := &v1.Workload{Status: v1.WorkloadStatus{Conditions: []metav1.Condition{
		{Type: string(v1.K8sRunning), Status: metav1.ConditionTrue, LastTransitionTime: now},
		{Type: string(v1.K8sFailed), Status: metav1.ConditionTrue, Reason: "dispatch-1", Message: "pod failed", LastTransitionTime: now},
		{Type: string(v1.AdminFailover), Status: metav1.ConditionTrue, Reason: "dispatch-1", Message: "retry", LastTransitionTime: now},
	}}}

	result := buildTrainingOperatorEvents(workload)
	assert.Len(t, result, 2)
	assert.Equal(t, "Error", result[0].Severity)
}

func TestNodeFaultMatching(t *testing.T) {
	nodes := map[string]struct{}{"m09r2n10": {}, "m09r2n11": {}}
	assert.True(t, nodeValueMatches(`["m09r2n10"]`, nodes))
	assert.False(t, nodeValueMatches("m09r2n1", nodes))
	matched, ok := matchingNodeValue(`["m09r2n10"]`, nodes)
	assert.True(t, ok)
	assert.Equal(t, "m09r2n10", matched)

}

func TestWorkloadTrainingWindowAndInclusiveEventFilter(t *testing.T) {
	created := metav1.NewTime(time.Date(2026, 9, 1, 6, 0, 0, 0, time.UTC))
	started := metav1.NewTime(time.Date(2026, 9, 1, 6, 52, 34, 0, time.UTC))
	ended := metav1.NewTime(time.Date(2026, 9, 1, 7, 21, 19, 0, time.UTC))
	workload := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{CreationTimestamp: created},
		Status:     v1.WorkloadStatus{StartTime: &started, EndTime: &ended},
	}

	start, end := workloadTrainingWindow(workload, time.Date(2026, 9, 1, 8, 30, 0, 0, time.UTC))

	assert.Equal(t, started.Time, start)
	assert.Equal(t, ended.Time, end)
	assert.True(t, timeWithinClosedInterval(start, start, end))
	assert.True(t, timeWithinClosedInterval(end, start, end))
	assert.True(t, timeWithinClosedInterval(time.Date(2026, 9, 1, 7, 0, 0, 0, time.UTC), start, end))
	assert.False(t, timeWithinClosedInterval(time.Date(2026, 9, 1, 7, 21, 20, 0, time.UTC), start, end))
	assert.False(t, timeWithinClosedInterval(time.Date(2026, 9, 1, 8, 19, 58, 0, time.UTC), start, end))
}

func TestWorkloadTrainingWindowFallsBackForRunningWorkload(t *testing.T) {
	created := metav1.NewTime(time.Date(2026, 9, 1, 6, 0, 0, 0, time.UTC))
	now := time.Date(2026, 9, 1, 8, 30, 0, 0, time.UTC)
	workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{CreationTimestamp: created}}

	start, end := workloadTrainingWindow(workload, now)

	assert.Equal(t, created.Time, start)
	assert.Equal(t, now, end)
}

func TestFilterTrainingAnalysisEventsUsesEvidenceWindow(t *testing.T) {
	start := time.Date(2026, 9, 1, 7, 0, 0, 0, time.UTC)
	end := time.Date(2026, 9, 1, 7, 21, 19, 0, time.UTC)
	events := []view.TrainingAnalysisEventItem{
		{
			ID:             "during",
			FirstSeen:      "2026-09-01T07:21:18Z",
			LastSeen:       "2026-09-01T07:21:19Z",
			DetectedAt:     "2026-09-01T07:22:00Z",
			LastDetectedAt: "2026-09-01T07:22:00Z",
			Samples: []view.TrainingAnalysisEventSample{
				{EvidenceID: "inside", EventTime: "2026-09-01T07:21:18Z", Message: "inside"},
				{EvidenceID: "outside", EventTime: "2026-09-01T07:21:20Z", Message: "outside"},
			},
		},
		{
			ID:        "overlap-start",
			FirstSeen: "2026-09-01T06:59:59Z",
			LastSeen:  "2026-09-01T07:00:01Z",
		},
		{
			ID:        "after",
			FirstSeen: "2026-09-01T08:19:58Z",
			LastSeen:  "2026-09-01T08:20:00Z",
		},
	}

	result := filterTrainingAnalysisEvents(events, start, end)

	if assert.Len(t, result, 2) {
		assert.Equal(t, "during", result[0].ID)
		assert.Equal(t, "2026-09-01T07:22:00Z", result[0].DetectedAt)
		assert.Equal(t, "inside", result[0].Message)
		if assert.Len(t, result[0].Samples, 1) {
			assert.Equal(t, "inside", result[0].Samples[0].EvidenceID)
		}
		assert.Equal(t, start.Format(time.RFC3339Nano), result[1].FirstSeen)
	}
}

func TestFilterTrainingOperatorEventsUsesWindowAndTerminalSkew(t *testing.T) {
	start := time.Date(2026, 9, 1, 7, 0, 0, 0, time.UTC)
	end := time.Date(2026, 9, 1, 7, 21, 19, 0, time.UTC)
	events := []view.TrainingOperatorEventItem{
		{ID: "inside", Type: string(v1.AdminFailover), LastTransitionTime: "2026-09-01T07:10:00Z"},
		{ID: "terminal-skew", Type: string(v1.K8sFailed), LastTransitionTime: "2026-09-01T07:21:19.500Z"},
		{ID: "non-terminal-after", Type: string(v1.AdminFailover), LastTransitionTime: "2026-09-01T07:21:19.500Z"},
		{ID: "late-terminal", Type: string(v1.K8sFailed), LastTransitionTime: "2026-09-01T07:21:21Z"},
	}

	result := filterTrainingOperatorEvents(events, start, end)

	if assert.Len(t, result, 2) {
		assert.Equal(t, "inside", result[0].ID)
		assert.Equal(t, "terminal-skew", result[1].ID)
		assert.Equal(t, end.Format(time.RFC3339Nano), result[1].LastTransitionTime)
	}
}

func TestTrainingWorkloadNodeSetPrefersDispatchNodeTable(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockDB := mockclient.NewMockInterface(ctrl)
	workload := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{Name: "training-a"},
		Status: v1.WorkloadStatus{
			Nodes: [][]string{{"legacy-node"}},
		},
	}
	mockDB.EXPECT().ListWorkloadDispatchNodes(gomock.Any(), "training-a").Return(
		dbclient.WorkloadDispatchNodesFromV1("training-a", [][]string{{"db-node-1", "db-node-2"}}, nil),
		nil,
	)

	nodes := (&Handler{dbClient: mockDB}).trainingWorkloadNodeSet(context.Background(), workload)

	assert.Contains(t, nodes, "db-node-1")
	assert.Contains(t, nodes, "db-node-2")
	assert.NotContains(t, nodes, "legacy-node")
}

func TestTrainingWorkloadNodeSetFallsBackToLegacyStatusNodes(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockDB := mockclient.NewMockInterface(ctrl)
	workload := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{Name: "training-old"},
		Status: v1.WorkloadStatus{
			Nodes: [][]string{{"legacy-node"}},
		},
	}
	mockDB.EXPECT().ListWorkloadDispatchNodes(gomock.Any(), "training-old").Return(nil, nil)

	nodes := (&Handler{dbClient: mockDB}).trainingWorkloadNodeSet(context.Background(), workload)

	assert.Contains(t, nodes, "legacy-node")
}
