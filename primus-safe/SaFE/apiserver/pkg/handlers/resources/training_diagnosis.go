/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	sqrl "github.com/Masterminds/squirrel"
	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/klog/v2"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	dbclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
)

var (
	trainingAnalysisSessionGVR = schema.GroupVersionResource{
		Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysissessions",
	}
	trainingAnalysisEventGVR = schema.GroupVersionResource{
		Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysisevents",
	}
	trainingAnalysisShardGVR = schema.GroupVersionResource{
		Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysisshards",
	}
	trainingPyTorchJobGVR = schema.GroupVersionResource{
		Group: "kubeflow.org", Version: "v1", Resource: "pytorchjobs",
	}
)

const (
	trainingDiagnosisNodeLimit = 2000
	trainingAnalysisCleanupKey = "analysis.primus-safe.io/cleanup-generation"
	trainingWorkloadIDLabel    = "primus-safe.workload.id"
	trainingWorkloadUIDLabel   = "primus-safe.workload.uid"
)

// GetTrainingDiagnosis returns read-only evidence for the lower 30% of the
// training log page. A failure in one optional source does not hide evidence
// from the other sources.
func (h *Handler) GetTrainingDiagnosis(c *gin.Context) {
	handle(c, h.getTrainingDiagnosis)
}

func (h *Handler) getTrainingDiagnosis(c *gin.Context) (interface{}, error) {
	workload, err := h.getAndAuthWorkload(c)
	if err != nil {
		return nil, err
	}

	generatedAt := time.Now().UTC()
	trainingStart, trainingEnd := workloadTrainingWindow(workload, generatedAt)
	result := &view.TrainingDiagnosisResponse{
		GeneratedAt: generatedAt.Format(time.RFC3339Nano),
		Sources: map[string]view.DiagnosisSource{
			"trainingOperator": {Available: true},
			"trainingAnalysis": {Available: false},
			"nodeAgent":        {Available: false},
		},
	}
	result.OperatorEvents = filterTrainingOperatorEvents(
		buildTrainingOperatorEvents(workload), trainingStart, trainingEnd)

	k8sClients, clientErr := commonutils.GetK8sClientFactory(h.clientManager, v1.GetClusterId(workload))
	if clientErr != nil {
		result.Sources["trainingAnalysis"] = view.DiagnosisSource{
			Available: false, Message: "训练解析集群连接不可用",
		}
		klog.ErrorS(clientErr, "failed to get training-analysis cluster client", "workload", workload.Name)
	} else if k8sClients.DynamicClient() == nil {
		result.Sources["trainingAnalysis"] = view.DiagnosisSource{
			Available: false, Message: "训练解析动态客户端不可用",
		}
	} else {
		result.Sessions, result.TrainingEvents, result.Progress, err = listTrainingAnalysisObjects(
			c.Request.Context(), k8sClients.DynamicClient(), workload.Spec.Workspace, workload.Name, string(workload.UID))
		if err != nil {
			message := "训练解析 CRD 暂不可用"
			if !apierrors.IsNotFound(err) {
				klog.ErrorS(err, "failed to list training-analysis objects", "workload", workload.Name)
			}
			result.Sources["trainingAnalysis"] = view.DiagnosisSource{Available: false, Message: message}
		} else {
			result.TrainingEvents = filterTrainingAnalysisEvents(
				result.TrainingEvents, trainingStart, trainingEnd)
			result.AnalysisAvailable = true
			result.Sources["trainingAnalysis"] = view.DiagnosisSource{Available: true}
			for _, session := range result.Sessions {
				if session.LastSourceError != "" {
					result.Sources["trainingAnalysis"] = view.DiagnosisSource{
						Available: false,
						Message:   "日志解析数据源异常：" + session.LastSourceError,
					}
					break
				}
			}
		}
	}

	if !commonconfig.IsDBEnable() {
		result.Sources["nodeAgent"] = view.DiagnosisSource{Available: false, Message: "node-agent 故障数据库未启用"}
	} else {
		result.NodeFaults, err = h.listTrainingNodeFaults(
			c.Request.Context(), workload, trainingStart, trainingEnd)
		if err != nil {
			klog.ErrorS(err, "failed to list node-agent faults", "workload", workload.Name)
			result.Sources["nodeAgent"] = view.DiagnosisSource{Available: false, Message: "node-agent 故障数据暂不可用"}
		} else {
			result.Sources["nodeAgent"] = view.DiagnosisSource{Available: true}
		}
	}

	result.HasFault = len(result.TrainingEvents) > 0 || len(result.OperatorEvents) > 0 || len(result.NodeFaults) > 0 ||
		!result.Sources["trainingAnalysis"].Available
	return result, nil
}

// requestTrainingAnalysisCleanup establishes a write fence before deleting the
// analysis root. Event and Shard objects are owned by the Session, so foreground
// deletion removes the complete snapshot without leaving detached evidence.
func (h *Handler) requestTrainingAnalysisCleanup(ctx context.Context, workload *v1.Workload) error {
	clients, err := commonutils.GetK8sClientFactory(h.clientManager, v1.GetClusterId(workload))
	if err != nil {
		return err
	}
	dynamicClient := clients.DynamicClient()
	if dynamicClient == nil {
		return fmt.Errorf("training-analysis cleanup dynamic client is unavailable")
	}
	namespace := workload.Spec.Workspace
	generation := fmt.Sprintf("%d", time.Now().UTC().UnixNano())
	selector := trainingWorkloadIDLabel + "=" + workload.Name
	if workload.UID != "" {
		selector += "," + trainingWorkloadUIDLabel + "=" + string(workload.UID)
	}
	jobs, err := dynamicClient.Resource(trainingPyTorchJobGVR).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil {
		for i := range jobs.Items {
			resource := dynamicClient.Resource(trainingPyTorchJobGVR).Namespace(namespace)
			name := jobs.Items[i].GetName()
			for attempt := 0; attempt < 5; attempt++ {
				job, getErr := resource.Get(ctx, name, metav1.GetOptions{})
				if getErr != nil {
					return getErr
				}
				annotations := job.GetAnnotations()
				if annotations == nil {
					annotations = map[string]string{}
				}
				annotations[trainingAnalysisCleanupKey] = generation
				job.SetAnnotations(annotations)
				if _, updateErr := resource.Update(ctx, job, metav1.UpdateOptions{}); updateErr == nil {
					break
				} else if !apierrors.IsConflict(updateErr) || attempt == 4 {
					return updateErr
				}
			}
		}
	}
	sessions, err := dynamicClient.Resource(trainingAnalysisSessionGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	policy := metav1.DeletePropagationForeground
	for i := range sessions.Items {
		session := &sessions.Items[i]
		if nestedString(session.Object, "spec", "workloadID") != workload.Name ||
			nestedString(session.Object, "spec", "workloadUID") != string(workload.UID) {
			continue
		}
		if err := dynamicClient.Resource(trainingAnalysisSessionGVR).Namespace(namespace).Delete(ctx, session.GetName(), metav1.DeleteOptions{PropagationPolicy: &policy}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func listTrainingAnalysisObjects(
	ctx context.Context,
	dynamicClient dynamic.Interface,
	namespace, workloadID, workloadUID string,
) ([]view.TrainingAnalysisSessionItem, []view.TrainingAnalysisEventItem, *view.TrainingProgressItem, error) {
	// Read the Session before and after its children. The revision/epoch pair is
	// a seqlock: a mixed snapshot is rejected instead of being shown as valid.
	sessionList, err := dynamicClient.Resource(trainingAnalysisSessionGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, nil, err
	}
	eventList, err := dynamicClient.Resource(trainingAnalysisEventGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, nil, err
	}
	shardList, err := dynamicClient.Resource(trainingAnalysisShardGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, nil, err
	}

	sessions := make([]view.TrainingAnalysisSessionItem, 0)
	sessionEpochs := map[string]int64{}
	sessionRevisions := map[string]int64{}
	for i := range sessionList.Items {
		item := &sessionList.Items[i]
		if nestedString(item.Object, "spec", "workloadID") != workloadID ||
			nestedString(item.Object, "spec", "workloadUID") != workloadUID ||
			nestedString(item.Object, "spec", "mode") == "CleanupAck" {
			continue
		}
		epoch := nestedInt64(item.Object, "status", "state", "committedEpoch")
		revision := nestedInt64(item.Object, "status", "state", "snapshotRevision")
		sessionEpochs[item.GetName()] = epoch
		sessionRevisions[item.GetName()] = revision
		sessions = append(sessions, view.TrainingAnalysisSessionItem{
			Name: item.GetName(), Dispatch: nestedString(item.Object, "spec", "dispatch"),
			Phase:              nestedString(item.Object, "status", "state", "phase"),
			PyTorchJobName:     nestedString(item.Object, "spec", "pytorchJobName"),
			PyTorchJobUID:      nestedString(item.Object, "spec", "pytorchJobUID"),
			DispatchStart:      nestedString(item.Object, "spec", "dispatchStart"),
			LastSuccessfulPoll: nestedString(item.Object, "status", "state", "lastSuccessfulPoll"),
			LastSourceError:    nestedString(item.Object, "status", "state", "lastSourceError"),
			ExpectedPods:       nestedInt64(item.Object, "status", "state", "expectedPods"),
			ObservedPods:       int(nestedInt64(item.Object, "status", "state", "observedPods")),
			CommittedEpoch:     epoch, SnapshotRevision: revision,
		})
	}

	type podSlot struct {
		Pod, PodUID, Node, Role string
		Rank                    *int64
	}
	shards := map[string]map[int64]podSlot{}
	for i := range shardList.Items {
		item := &shardList.Items[i]
		sessionRef := nestedString(item.Object, "spec", "sessionRef")
		epoch, ok := sessionEpochs[sessionRef]
		if !ok {
			continue
		}
		payload, found := versionAt(item.Object, epoch)
		if !found {
			return nil, nil, nil, fmt.Errorf("training-analysis shard %s has no committed epoch <= %d", item.GetName(), epoch)
		}
		mappingUID := stringValue(payload["mappingUid"])
		mappingGeneration := int64Value(payload["mappingGeneration"])
		if mappingUID != nestedString(item.Object, "spec", "mappingUID") {
			return nil, nil, nil, fmt.Errorf("training-analysis shard %s mapping UID mismatch", item.GetName())
		}
		key := shardKey(item.GetName(), string(item.GetUID()), mappingUID, mappingGeneration)
		slots := map[int64]podSlot{}
		for slot, raw := range sliceValue(payload["slots"]) {
			pod, _ := raw.(map[string]interface{})
			rank := int64Value(pod["replicaIndex"])
			slots[int64(slot)] = podSlot{Pod: stringValue(pod["name"]), PodUID: stringValue(pod["uid"]), Node: stringValue(pod["node"]), Role: stringValue(pod["role"]), Rank: &rank}
		}
		shards[key] = slots
	}

	events := make([]view.TrainingAnalysisEventItem, 0)
	for i := range eventList.Items {
		item := &eventList.Items[i]
		if nestedString(item.Object, "spec", "workloadID") != workloadID || nestedString(item.Object, "spec", "workloadUID") != workloadUID {
			continue
		}
		sessionRef := nestedString(item.Object, "spec", "sessionRef")
		epoch, ok := sessionEpochs[sessionRef]
		if !ok {
			continue
		}
		payload, found := versionAt(item.Object, epoch)
		if !found {
			continue
		}
		samples := decodeEventSamples(payload["samples"])
		nodes := map[string]struct{}{}
		for _, raw := range sliceValue(payload["podBitmaps"]) {
			bitmap, _ := raw.(map[string]interface{})
			key := shardKey(stringValue(bitmap["shardName"]), stringValue(bitmap["shardUid"]), stringValue(bitmap["mappingUid"]), int64Value(bitmap["mappingGeneration"]))
			slots, found := shards[key]
			if !found {
				return nil, nil, nil, fmt.Errorf("training-analysis event %s references unavailable shard mapping", item.GetName())
			}
			data, err := base64.StdEncoding.DecodeString(stringValue(bitmap["bitmap"]))
			if err != nil {
				return nil, nil, nil, fmt.Errorf("training-analysis event %s has invalid bitmap: %w", item.GetName(), err)
			}
			for byteIndex, value := range data {
				for bit := 0; bit < 8; bit++ {
					if value&(1<<uint(bit)) != 0 {
						if slot, ok := slots[int64(byteIndex*8+bit)]; ok && slot.Node != "" {
							nodes[slot.Node] = struct{}{}
						}
					}
				}
			}
		}
		nodeSamples := sortedSet(nodes, 5)
		representative := view.TrainingAnalysisEventSample{}
		if len(samples) > 0 {
			representative = samples[0]
		}
		events = append(events, view.TrainingAnalysisEventItem{
			ID: item.GetName(), SessionRef: sessionRef, Dispatch: nestedString(item.Object, "spec", "dispatch"),
			PyTorchJobName: nestedString(item.Object, "spec", "pytorchJobName"), PyTorchJobUID: nestedString(item.Object, "spec", "pytorchJobUID"),
			Rule: stringValue(payload["rule"]), Category: stringValue(payload["category"]), Severity: stringValue(payload["severity"]),
			Message: representative.Message, Pod: representative.Pod, Node: representative.Node, Role: representative.Role, Rank: representative.Rank,
			FirstSeen: stringValue(payload["firstSeen"]), LastSeen: stringValue(payload["lastSeen"]), DetectedAt: stringValue(payload["detectedAt"]), LastDetectedAt: stringValue(payload["lastDetectedAt"]),
			Occurrences: int64Value(payload["occurrences"]), ExecutedActions: stringSliceValue(payload["executedActions"]), SuggestedActions: stringSliceValue(payload["suggestedActions"]),
			AffectedPodCount: int(int64Value(payload["affectedPodCount"])), AffectedNodeCount: int(int64Value(payload["affectedNodeCount"])), MasterCount: int(int64Value(payload["masterCount"])), WorkerCount: int(int64Value(payload["workerCount"])), RankCount: int(int64Value(payload["rankCount"])),
			NodeSamples: nodeSamples, Samples: samples, Open: boolValue(payload["open"]), SupersededBy: stringValue(payload["supersededBy"]),
		})
	}

	latestSessions, err := dynamicClient.Resource(trainingAnalysisSessionGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, nil, nil, err
	}
	for i := range latestSessions.Items {
		item := &latestSessions.Items[i]
		if before, ok := sessionRevisions[item.GetName()]; ok && (before != nestedInt64(item.Object, "status", "state", "snapshotRevision") || sessionEpochs[item.GetName()] != nestedInt64(item.Object, "status", "state", "committedEpoch")) {
			return nil, nil, nil, fmt.Errorf("training-analysis snapshot changed while reading; retry")
		}
	}

	sort.Slice(sessions, func(i, j int) bool {
		return dispatchNumber(sessions[i].Dispatch) > dispatchNumber(sessions[j].Dispatch)
	})
	sort.Slice(events, func(i, j int) bool {
		return eventTime(events[i].LastSeen).After(eventTime(events[j].LastSeen))
	})
	return sessions, events, latestTrainingProgress(sessionList.Items, sessionEpochs), nil
}

const maxJavaScriptSafeInteger = float64(1<<53 - 1)

type progressSnapshot struct {
	role      string
	eventTime time.Time
	values    map[string]interface{}
}

// latestTrainingProgress selects only the newest valid dispatch, then compares
// master-0 with the highest-index worker. A tie is resolved in favour of the
// master. Older dispatches are never used as a fallback.
func latestTrainingProgress(items []unstructured.Unstructured, accepted map[string]int64) *view.TrainingProgressItem {
	latestDispatch := 0
	candidates := make([]progressSnapshot, 0, 2)
	for i := range items {
		item := &items[i]
		if _, ok := accepted[item.GetName()]; !ok {
			continue
		}
		dispatch, err := strconv.Atoi(nestedString(item.Object, "spec", "dispatch"))
		if err != nil || dispatch <= 0 {
			continue
		}
		if dispatch > latestDispatch {
			latestDispatch = dispatch
			candidates = candidates[:0]
		}
		if dispatch != latestDispatch {
			continue
		}
		metrics, found, _ := unstructured.NestedMap(item.Object, "status", "state", "metrics")
		if !found {
			continue
		}
		if snapshot, ok := eligibleMetricSnapshot(metrics["master-0"], "master"); ok {
			candidates = append(candidates, snapshot)
		}
		workerKey := highestWorkerMetricKey(metrics)
		if workerKey != "" {
			if snapshot, ok := eligibleMetricSnapshot(metrics[workerKey], "worker"); ok {
				candidates = append(candidates, snapshot)
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	selected := candidates[0]
	for _, candidate := range candidates[1:] {
		if candidate.eventTime.After(selected.eventTime) ||
			(candidate.eventTime.Equal(selected.eventTime) && candidate.role == "master" && selected.role != "master") {
			selected = candidate
		}
	}
	return buildTrainingProgress(selected)
}

func highestWorkerMetricKey(metrics map[string]interface{}) string {
	bestKey, bestIndex := "", -1
	for key := range metrics {
		if !strings.HasPrefix(key, "worker-") {
			continue
		}
		index, err := strconv.Atoi(strings.TrimPrefix(key, "worker-"))
		if err == nil && index >= 0 && index > bestIndex {
			bestKey, bestIndex = key, index
		}
	}
	return bestKey
}

func eligibleMetricSnapshot(raw interface{}, role string) (progressSnapshot, bool) {
	snapshot, ok := raw.(map[string]interface{})
	if !ok {
		return progressSnapshot{}, false
	}
	values, ok := snapshot["values"].(map[string]interface{})
	if !ok || (finiteMetric(values, "iteration", true) == nil && finiteMetric(values, "epoch", true) == nil) {
		return progressSnapshot{}, false
	}
	at := eventTime(stringValue(snapshot["eventTime"]))
	if at.IsZero() {
		return progressSnapshot{}, false
	}
	return progressSnapshot{role: role, eventTime: at, values: values}, true
}

func buildTrainingProgress(snapshot progressSnapshot) *view.TrainingProgressItem {
	values := snapshot.values
	return &view.TrainingProgressItem{
		EventTime: snapshot.eventTime.UTC().Format(time.RFC3339Nano),
		Iteration: finiteMetric(values, "iteration", true), TotalIterations: finiteMetric(values, "totalIterations", true),
		Epoch: finiteMetric(values, "epoch", true), ConsumedSamples: finiteMetric(values, "consumedSamples", true),
		Loss: finiteMetric(values, "loss", false), TFlopsPerHCU: finiteMetric(values, "tflops", false),
		StepTimeMs: finiteMetric(values, "stepTimeMs", false), WordsPerSecond: finiteMetric(values, "wps", false),
		UpdatesPerSecond: finiteMetric(values, "ups", false), LearningRate: finiteMetric(values, "lr", false),
		GradNorm: firstFiniteMetric(values, "grad", "gnorm"),
	}
}

func firstFiniteMetric(values map[string]interface{}, keys ...string) *float64 {
	for _, key := range keys {
		if value := finiteMetric(values, key, false); value != nil {
			return value
		}
	}
	return nil
}

func finiteMetric(values map[string]interface{}, key string, safeInteger bool) *float64 {
	raw, found := values[key]
	if !found {
		return nil
	}
	var value float64
	switch typed := raw.(type) {
	case float64:
		value = typed
	case float32:
		value = float64(typed)
	case int64:
		value = float64(typed)
	case int:
		value = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return nil
		}
		value = parsed
	default:
		return nil
	}
	if math.IsNaN(value) || math.IsInf(value, 0) || (safeInteger && (value < 0 || value > maxJavaScriptSafeInteger || math.Trunc(value) != value)) {
		return nil
	}
	return &value
}

func buildTrainingOperatorEvents(workload *v1.Workload) []view.TrainingOperatorEventItem {
	severity := map[string]string{
		string(v1.K8sFailed):     "Error",
		string(v1.K8sDeleted):    "Warning",
		string(v1.AdminFailover): "Warning",
		string(v1.AdminFailed):   "Critical",
	}
	result := make([]view.TrainingOperatorEventItem, 0)
	for _, condition := range workload.Status.Conditions {
		level, ok := severity[condition.Type]
		if !ok || condition.Status != metav1.ConditionTrue {
			continue
		}
		at := condition.LastTransitionTime.UTC().Format(time.RFC3339Nano)
		result = append(result, view.TrainingOperatorEventItem{
			ID:                 fmt.Sprintf("%s-%s-%s", condition.Type, condition.Reason, at),
			Type:               condition.Type,
			Reason:             condition.Reason,
			Message:            condition.Message,
			Severity:           level,
			LastTransitionTime: at,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return eventTime(result[i].LastTransitionTime).After(eventTime(result[j].LastTransitionTime))
	})
	return result
}

func (h *Handler) listTrainingNodeFaults(
	ctx context.Context,
	workload *v1.Workload,
	trainingStart, trainingEnd time.Time,
) ([]view.TrainingNodeFaultItem, error) {
	nodes := h.trainingWorkloadNodeSet(ctx, workload)
	if len(nodes) == 0 {
		return []view.TrainingNodeFaultItem{}, nil
	}

	query := &view.ListFaultRequest{
		ClusterId: v1.GetClusterId(workload),
		Limit:     trainingDiagnosisNodeLimit,
		SortBy:    dbclient.GetFieldTag(dbclient.GetFaultFieldTags(), "CreationTime"),
		Order:     dbclient.DESC,
	}
	dbSQL, orderBy := cvtToListFaultSql(query)
	creationTime := dbclient.GetFieldTag(dbclient.GetFaultFieldTags(), "CreationTime")
	dbSQL = sqrl.And{
		dbSQL,
		sqrl.GtOrEq{creationTime: trainingStart},
		sqrl.LtOrEq{creationTime: trainingEnd},
	}

	faults, err := h.dbClient.SelectFaults(ctx, dbSQL, orderBy, trainingDiagnosisNodeLimit, 0)
	if err != nil {
		return nil, err
	}
	result := make([]view.TrainingNodeFaultItem, 0)
	for _, fault := range faults {
		item := cvtToFaultResponseItem(fault)
		matchedNode, matched := matchingNodeValue(item.NodeId, nodes)
		if !matched {
			continue
		}
		creation := item.CreationTime
		if fault.CreationTime.Valid {
			creation = fault.CreationTime.Time.UTC().Format(time.RFC3339Nano)
		}
		if !timeWithinClosedInterval(eventTime(creation), trainingStart, trainingEnd) {
			continue
		}
		deletion := item.DeletionTime
		if fault.DeletionTime.Valid {
			deletion = fault.DeletionTime.Time.UTC().Format(time.RFC3339Nano)
		}
		open := strings.TrimSpace(deletion) == ""
		result = append(result, view.TrainingNodeFaultItem{
			ID:           item.ID,
			NodeID:       matchedNode,
			MonitorID:    item.MonitorId,
			Message:      item.Message,
			Action:       item.Action,
			Phase:        item.Phase,
			ClusterID:    item.ClusterId,
			CreationTime: creation,
			DeletionTime: deletion,
			Open:         open,
		})
	}
	return result, nil
}

// workloadTrainingWindow returns the inclusive interval in which timeline
// events are allowed to appear. StartTime/EndTime are authoritative when set;
// creation time and now are fallbacks for queued and running workloads.
func workloadTrainingWindow(workload *v1.Workload, now time.Time) (time.Time, time.Time) {
	end := now.UTC()
	if workload == nil {
		return end, end
	}
	start := workload.CreationTimestamp.Time.UTC()
	if workload.Status.StartTime != nil && !workload.Status.StartTime.IsZero() {
		start = workload.Status.StartTime.Time.UTC()
	}
	if workload.Status.EndTime != nil && !workload.Status.EndTime.IsZero() {
		end = workload.Status.EndTime.Time.UTC()
	}
	if start.IsZero() {
		start = end
	}
	if end.Before(start) {
		end = start
	}
	return start, end
}

func timeWithinClosedInterval(value, start, end time.Time) bool {
	return !value.IsZero() && !value.Before(start) && !value.After(end)
}

// filterTrainingAnalysisEvents scopes analyzer output by evidence time rather
// than detection time. The analyzer may finish processing after a workload has
// stopped, but only evidence whose [FirstSeen, LastSeen] interval intersects the
// training window belongs on that workload's timeline.
func filterTrainingAnalysisEvents(
	events []view.TrainingAnalysisEventItem,
	start, end time.Time,
) []view.TrainingAnalysisEventItem {
	result := make([]view.TrainingAnalysisEventItem, 0, len(events))
	for _, item := range events {
		first := eventTime(item.FirstSeen)
		last := eventTime(item.LastSeen)
		if first.IsZero() {
			first = last
		}
		if last.IsZero() {
			last = first
		}
		if first.IsZero() || last.Before(start) || first.After(end) {
			continue
		}
		if first.Before(start) {
			first = start
		}
		if last.After(end) {
			last = end
		}
		item.FirstSeen = first.UTC().Format(time.RFC3339Nano)
		item.LastSeen = last.UTC().Format(time.RFC3339Nano)

		if len(item.Samples) > 0 {
			samples := make([]view.TrainingAnalysisEventSample, 0, len(item.Samples))
			for _, sample := range item.Samples {
				if timeWithinClosedInterval(eventTime(sample.EventTime), start, end) {
					samples = append(samples, sample)
				}
			}
			sort.SliceStable(samples, func(i, j int) bool {
				return eventTime(samples[i].EventTime).Before(eventTime(samples[j].EventTime))
			})
			item.Samples = samples
			if len(samples) > 0 {
				representative := samples[0]
				item.Message = representative.Message
				item.Pod = representative.Pod
				item.Node = representative.Node
				item.Role = representative.Role
				item.Rank = representative.Rank
			} else {
				item.Message = ""
				item.Pod = ""
				item.Node = ""
				item.Role = ""
				item.Rank = nil
			}
		}
		result = append(result, item)
	}
	return result
}

const trainingTerminalConditionSkew = time.Second

func filterTrainingOperatorEvents(
	events []view.TrainingOperatorEventItem,
	start, end time.Time,
) []view.TrainingOperatorEventItem {
	terminalTypes := map[string]struct{}{
		string(v1.K8sFailed):   {},
		string(v1.K8sDeleted):  {},
		string(v1.AdminFailed): {},
	}
	result := make([]view.TrainingOperatorEventItem, 0, len(events))
	for _, item := range events {
		at := eventTime(item.LastTransitionTime)
		if timeWithinClosedInterval(at, start, end) {
			result = append(result, item)
			continue
		}
		_, terminal := terminalTypes[item.Type]
		if terminal && at.After(end) && at.Sub(end) <= trainingTerminalConditionSkew {
			// Workload EndTime can be persisted immediately before its terminal
			// Condition. Treat that tiny reconciliation delay as the end event.
			item.LastTransitionTime = end.UTC().Format(time.RFC3339Nano)
			result = append(result, item)
		}
	}
	return result
}

// trainingWorkloadNodeSet loads the authoritative per-dispatch node history
// from workload_dispatch_node and falls back to the legacy Workload.Status.Nodes
// field for workloads created before status offload was enabled.
func (h *Handler) trainingWorkloadNodeSet(ctx context.Context, workload *v1.Workload) map[string]struct{} {
	return workloadNodeSet(commonworkload.DispatchNodesOf(ctx, h.dbClient, workload))
}

func workloadNodeSet(dispatchNodeGroups [][]string) map[string]struct{} {
	result := make(map[string]struct{})
	for _, dispatchNodes := range dispatchNodeGroups {
		for _, node := range dispatchNodes {
			if node = strings.TrimSpace(node); node != "" {
				result[node] = struct{}{}
			}
		}
	}
	return result
}

func nodeValueMatches(raw string, nodes map[string]struct{}) bool {
	_, matched := matchingNodeValue(raw, nodes)
	return matched
}

func matchingNodeValue(raw string, nodes map[string]struct{}) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if _, ok := nodes[trimmed]; ok {
		return trimmed, true
	}
	for _, token := range strings.FieldsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",[]{}\"'", r)
	}) {
		if _, ok := nodes[token]; ok {
			return token, true
		}
	}
	return "", false
}

func nestedString(object map[string]interface{}, fields ...string) string {
	value, _, _ := unstructured.NestedString(object, fields...)
	return value
}

func nestedInt64(object map[string]interface{}, fields ...string) int64 {
	value, _, _ := unstructured.NestedInt64(object, fields...)
	return value
}

func nestedOptionalInt64(object map[string]interface{}, fields ...string) *int64 {
	value, found, _ := unstructured.NestedInt64(object, fields...)
	if !found {
		return nil
	}
	return &value
}

func nestedBool(object map[string]interface{}, fields ...string) bool {
	value, _, _ := unstructured.NestedBool(object, fields...)
	return value
}

func nestedStringSlice(object map[string]interface{}, fields ...string) []string {
	value, found, _ := unstructured.NestedStringSlice(object, fields...)
	if !found {
		return []string{}
	}
	return value
}

func versionAt(object map[string]interface{}, epoch int64) (map[string]interface{}, bool) {
	versions, found, _ := unstructured.NestedMap(object, "status", "versions")
	if !found {
		return nil, false
	}
	for _, name := range []string{"stagedNext", "currentCommitted", "previousCommitted"} {
		value, ok := versions[name].(map[string]interface{})
		if ok && int64Value(value["epoch"]) <= epoch {
			return value, true
		}
	}
	return nil, false
}

func decodeEventSamples(raw interface{}) []view.TrainingAnalysisEventSample {
	result := make([]view.TrainingAnalysisEventSample, 0)
	for _, value := range sliceValue(raw) {
		sample, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		var rank *int64
		if _, found := sample["rank"]; found {
			value := int64Value(sample["rank"])
			rank = &value
		}
		result = append(result, view.TrainingAnalysisEventSample{
			EvidenceID: stringValue(sample["evidenceId"]), EventTime: stringValue(sample["eventTime"]), Message: stringValue(sample["message"]),
			Pod: stringValue(sample["pod"]), PodUID: stringValue(sample["podUid"]), Node: stringValue(sample["node"]), Role: stringValue(sample["role"]), Rank: rank,
		})
	}
	return result
}

func shardKey(name, uid, mappingUID string, generation int64) string {
	return fmt.Sprintf("%s\x1f%s\x1f%s\x1f%d", name, uid, mappingUID, generation)
}

func sortedSet(values map[string]struct{}, limit int) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	if len(result) > limit {
		result = result[:limit]
	}
	return result
}

func sliceValue(value interface{}) []interface{} { result, _ := value.([]interface{}); return result }
func stringSliceValue(value interface{}) []string {
	result := []string{}
	for _, item := range sliceValue(value) {
		if text := stringValue(item); text != "" {
			result = append(result, text)
		}
	}
	return result
}
func stringValue(value interface{}) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	data, _ := json.Marshal(value)
	return string(data)
}
func boolValue(value interface{}) bool { result, _ := value.(bool); return result }
func int64Value(value interface{}) int64 {
	switch typed := value.(type) {
	case int64:
		return typed
	case int:
		return int64(typed)
	case float64:
		return int64(typed)
	case json.Number:
		result, _ := typed.Int64()
		return result
	case string:
		var result int64
		_, _ = fmt.Sscanf(typed, "%d", &result)
		return result
	}
	return 0
}

func dispatchNumber(value string) int {
	var result int
	_, _ = fmt.Sscanf(value, "%d", &result)
	return result
}

func eventTime(value string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, value)
	if parsed.IsZero() {
		parsed, _ = time.Parse("2006-01-02T15:04:05", value)
	}
	return parsed
}
