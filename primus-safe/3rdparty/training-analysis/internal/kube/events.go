package kube

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"training-analysis/internal/model"
)

type VersionedEventState struct {
	PreviousCommitted *model.EventPayload `json:"previousCommitted,omitempty"`
	CurrentCommitted  *model.EventPayload `json:"currentCommitted,omitempty"`
	StagedNext        *model.EventPayload `json:"stagedNext,omitempty"`
}

type eventRecord struct {
	name    string
	object  *unstructured.Unstructured
	payload model.EventPayload
}

func (c *Client) CommitPage(ctx context.Context, request CommitRequest) (SessionState, error) {
	state := request.State
	state.ensureMaps()
	if err := c.validateSessionFence(ctx, request.Identity.Namespace, request.SessionName, request.SessionUID); err != nil {
		return request.State, err
	}
	if request.CloseStaleOpen && !request.AdvanceCursor && len(request.Observations) == 0 && request.NextParserState == nil {
		stale, err := c.hasStaleOpenEvents(ctx, request.Identity.Namespace, request.SessionName, state.CommittedEpoch, request.DetectedAt, request.EpisodeWindow)
		if err != nil {
			return request.State, err
		}
		if !stale {
			return state, nil
		}
	}
	key := "control"
	if request.AdvanceCursor {
		key = request.Page.Partition.Key()
	}
	epoch := state.CommittedEpoch + 1
	if state.Pending != nil {
		if state.Pending.PartitionKey != key || state.Pending.ProposedCursor != request.Page.NextCursor {
			// The Session epoch is still the authority. Any staged Event/Shard
			// above it is invisible and can be overwritten by this retry.
			state.Pending = nil
			if err := c.SaveSession(ctx, request.Identity.Namespace, request.SessionName, state); err != nil {
				return request.State, fmt.Errorf("abort stale pending transaction: %w", err)
			}
		}
	}
	if state.Pending != nil {
		epoch = state.Pending.Epoch
	} else {
		state.Pending = &PendingTransaction{Epoch: epoch, PartitionKey: key, ProposedCursor: request.Page.NextCursor, PreparedAt: request.DetectedAt.UTC()}
		if err := c.SaveSession(ctx, request.Identity.Namespace, request.SessionName, state); err != nil {
			return request.State, err
		}
	}
	changed, err := c.stageEvents(ctx, request, epoch)
	if err != nil {
		return request.State, err
	}
	changedShards := []string{}
	if request.NextParserState != nil {
		changedShards, err = c.stageParserState(ctx, request.Identity.Namespace, request.SessionName, state.CommittedEpoch, epoch, request.NextParserState)
		if err != nil {
			return request.State, err
		}
	}
	state.Pending.ChangedEvents = changed
	state.Pending.ChangedShards = changedShards
	if err := c.SaveSession(ctx, request.Identity.Namespace, request.SessionName, state); err != nil {
		return request.State, err
	}
	summary, err := c.snapshotSummary(ctx, request.Identity.Namespace, request.SessionName, epoch)
	if err != nil {
		return request.State, err
	}
	now := request.DetectedAt.UTC()
	proposed := request.ProposedState
	if proposed.SchemaVersion == "" {
		proposed = state
	}
	proposed.ensureMaps()
	proposed.Pending = state.Pending
	state = proposed
	if request.AdvanceCursor {
		cursor, found := state.PartitionCursors[key]
		if !found {
			cursor = model.PartitionCursor{Partition: request.Page.Partition, CommittedSeqNo: -1, FirstDiscovered: now}
		}
		cursor.PrimaryTerm = request.Page.PrimaryTerm
		cursor.CommittedSeqNo = request.Page.NextCursor
		cursor.CapturedHead = request.Page.Head
		cursor.RefreshGeneration = request.Page.RefreshGeneration
		cursor.LastDiscovered = now
		state.PartitionCursors[key] = cursor
	}
	for reason, count := range request.Page.Completeness.Rejected {
		state.RejectedDocuments[reason] += count
	}
	state.CommittedEpoch = epoch
	state.SnapshotRevision++
	state.Summary = summary
	state.Pending = nil
	state.LastSuccessfulPoll = &now
	state.LastSourceError = ""
	delete(state.Conditions, "SourceError")
	if len(request.Page.Completeness.Rejected) != 0 {
		state.Conditions["CompletenessDegraded"] = "one or more malformed documents were quarantined"
	}
	if err := c.SaveSession(ctx, request.Identity.Namespace, request.SessionName, state); err != nil {
		return request.State, err
	}
	for _, name := range changed {
		if err := c.promoteEvent(ctx, request.Identity.Namespace, name, epoch); err != nil {
			// Root visibility is already committed. Readers can select stagedNext,
			// so promotion is retryable compaction rather than data loss.
			state.Conditions["CompactionDegraded"] = err.Error()
			_ = c.SaveSession(context.WithoutCancel(ctx), request.Identity.Namespace, request.SessionName, state)
			break
		}
	}
	for _, name := range changedShards {
		if err := c.promoteShard(ctx, request.Identity.Namespace, name, epoch); err != nil {
			state.Conditions["CompactionDegraded"] = err.Error()
			_ = c.SaveSession(context.WithoutCancel(ctx), request.Identity.Namespace, request.SessionName, state)
			break
		}
	}
	return state, nil
}

func (c *Client) validateSessionFence(ctx context.Context, namespace, name, uid string) error {
	object, err := c.dynamic.Resource(SessionGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(object.GetUID()) != uid || object.GetDeletionTimestamp() != nil {
		return fmt.Errorf("SessionFenceClosed: %s/%s identity changed or deletion requested", namespace, name)
	}
	return nil
}

func (c *Client) RefreshSnapshot(ctx context.Context, namespace, sessionName string, state SessionState) (SessionState, error) {
	summary, err := c.snapshotSummary(ctx, namespace, sessionName, state.CommittedEpoch)
	if err != nil {
		return state, err
	}
	state.Summary = summary
	state.SnapshotRevision++
	if err := c.SaveSession(ctx, namespace, sessionName, state); err != nil {
		return state, err
	}
	return state, nil
}

func (c *Client) stageEvents(ctx context.Context, request CommitRequest, epoch int64) ([]string, error) {
	if len(request.Observations) == 0 && !request.CloseStaleOpen {
		return nil, nil
	}
	existing, err := c.listEventRecords(ctx, request.Identity.Namespace, request.SessionName, request.State.CommittedEpoch)
	if err != nil {
		return nil, err
	}
	byRule := map[string][]model.Observation{}
	for _, observation := range request.Observations {
		if observation.PodRef == nil {
			return nil, fmt.Errorf("observation %s lacks immutable Pod slot reference", observation.EvidenceID)
		}
		byRule[observation.Rule] = append(byRule[observation.Rule], observation)
	}
	changed := map[string]struct{}{}
	for rule, observations := range byRule {
		records := []eventRecord{}
		for _, record := range existing {
			if record.payload.Rule == rule && record.payload.SupersededBy == "" {
				records = append(records, record)
			}
		}
		staged, err := c.aggregateRule(ctx, request, epoch, records, observations)
		if err != nil {
			return nil, err
		}
		for name := range staged {
			changed[name] = struct{}{}
		}
	}
	if request.CloseStaleOpen {
		for _, record := range existing {
			if !record.payload.Open || record.payload.SupersededBy != "" || request.DetectedAt.Sub(record.payload.LastSeen) < request.EpisodeWindow {
				continue
			}
			if _, found := changed[record.name]; found {
				continue
			}
			payload := record.payload
			payload.Epoch = epoch
			payload.Open = false
			if err := c.stageEvent(ctx, request, record.name, payload); err != nil {
				return nil, err
			}
			changed[record.name] = struct{}{}
		}
	}
	names := make([]string, 0, len(changed))
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (c *Client) hasStaleOpenEvents(ctx context.Context, namespace, sessionName string, epoch int64, now time.Time, window time.Duration) (bool, error) {
	records, err := c.listEventRecords(ctx, namespace, sessionName, epoch)
	if err != nil {
		return false, err
	}
	for _, record := range records {
		if record.payload.Open && record.payload.SupersededBy == "" && now.Sub(record.payload.LastSeen) >= window {
			return true, nil
		}
	}
	return false, nil
}

type intervalNode struct {
	existing *eventRecord
	obs      *model.Observation
	first    time.Time
	last     time.Time
}

func (c *Client) aggregateRule(ctx context.Context, request CommitRequest, epoch int64, existing []eventRecord, observations []model.Observation) (map[string]struct{}, error) {
	unique := map[string]model.Observation{}
	for _, observation := range observations {
		unique[observation.EvidenceID] = observation
	}
	observations = observations[:0]
	for _, observation := range unique {
		observations = append(observations, observation)
	}
	sort.Slice(observations, func(i, j int) bool {
		if observations[i].EventTime.Equal(observations[j].EventTime) {
			return observations[i].EvidenceID < observations[j].EvidenceID
		}
		return observations[i].EventTime.Before(observations[j].EventTime)
	})
	nodes := make([]intervalNode, 0, len(existing)+len(observations))
	for i := range existing {
		nodes = append(nodes, intervalNode{existing: &existing[i], first: existing[i].payload.FirstSeen, last: existing[i].payload.LastSeen})
	}
	for i := range observations {
		nodes = append(nodes, intervalNode{obs: &observations[i], first: observations[i].EventTime, last: observations[i].EventTime})
	}
	parent := make([]int, len(nodes))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	union := func(a, b int) {
		a, b = find(a), find(b)
		if a != b {
			parent[b] = a
		}
	}
	for i := range nodes {
		for j := i + 1; j < len(nodes); j++ {
			if intervalDistance(nodes[i].first, nodes[i].last, nodes[j].first, nodes[j].last) <= request.EpisodeWindow {
				union(i, j)
			}
		}
	}
	components := map[int][]intervalNode{}
	for i := range nodes {
		components[find(i)] = append(components[find(i)], nodes[i])
	}
	changed := map[string]struct{}{}
	for _, component := range components {
		hasNew := false
		for _, node := range component {
			hasNew = hasNew || node.obs != nil
		}
		if !hasNew {
			continue
		}
		canonical := ""
		for _, node := range component {
			if node.existing != nil && (canonical == "" || node.existing.name < canonical) {
				canonical = node.existing.name
			}
		}
		if canonical == "" {
			first := firstObservation(component)
			canonical = "event-" + shortHash(request.SessionName+"\x00"+first.Rule+"\x00"+first.EvidenceID)
		}
		payload, err := c.mergeComponent(component, epoch, request.Slots, request.DetectedAt)
		if err != nil {
			return nil, err
		}
		if err := c.stageEvent(ctx, request, canonical, payload); err != nil {
			return nil, err
		}
		changed[canonical] = struct{}{}
		for _, node := range component {
			if node.existing == nil || node.existing.name == canonical {
				continue
			}
			superseded := node.existing.payload
			superseded.Epoch = epoch
			superseded.Open = false
			superseded.SupersededBy = canonical
			if err := c.stageEvent(ctx, request, node.existing.name, superseded); err != nil {
				return nil, err
			}
			changed[node.existing.name] = struct{}{}
		}
	}
	return changed, nil
}

func intervalDistance(aFirst, aLast, bFirst, bLast time.Time) time.Duration {
	if !aLast.Before(bFirst) && !bLast.Before(aFirst) {
		return 0
	}
	if aLast.Before(bFirst) {
		return bFirst.Sub(aLast)
	}
	return aFirst.Sub(bLast)
}

func firstObservation(component []intervalNode) model.Observation {
	var result model.Observation
	for _, node := range component {
		if node.obs == nil {
			continue
		}
		if result.EvidenceID == "" || node.obs.EventTime.Before(result.EventTime) || (node.obs.EventTime.Equal(result.EventTime) && node.obs.EvidenceID < result.EvidenceID) {
			result = *node.obs
		}
	}
	return result
}

func (c *Client) mergeComponent(component []intervalNode, epoch int64, slots map[string]SlotRecord, detectedAt time.Time) (model.EventPayload, error) {
	result := model.EventPayload{Epoch: epoch, Open: true, DetectedAt: detectedAt.UTC(), LastDetectedAt: detectedAt.UTC(), SuggestedActions: []string{"inspect raw log context"}}
	bitmap := map[string]bitmapValue{}
	sampleMap := map[string]model.EventSample{}
	for _, node := range component {
		if node.existing != nil {
			value := node.existing.payload
			if result.Rule == "" {
				result.Rule, result.Category, result.Severity, result.DetectedAt = value.Rule, value.Category, value.Severity, value.DetectedAt
			}
			result.Occurrences += value.Occurrences
			mergeRange(&result, value.FirstSeen, value.LastSeen)
			for _, item := range value.PodBitmaps {
				if err := mergeBitmap(bitmap, item); err != nil {
					return result, err
				}
			}
			for _, sample := range value.Samples {
				sampleMap[sample.EvidenceID] = sample
			}
		}
		if node.obs != nil {
			value := node.obs
			if result.Rule == "" {
				result.Rule, result.Category, result.Severity = value.Rule, value.Category, value.Severity
			}
			result.Occurrences++
			mergeRange(&result, value.EventTime, value.EventTime)
			if err := addSlot(bitmap, *value.PodRef); err != nil {
				return result, err
			}
			sampleMap[value.EvidenceID] = model.EventSample{EvidenceID: value.EvidenceID, EventTime: value.EventTime, Message: value.Message, Pod: value.Pod, PodUID: value.PodUID, Node: value.Node, Role: value.Role, Rank: value.Rank, Locator: value.Locator}
		}
	}
	result.PodBitmaps = encodeBitmaps(bitmap)
	result.AffectedPodCount = bitmapCount(bitmap)
	nodes := map[string]struct{}{}
	ranks := map[int]struct{}{}
	slotsByRef := map[string]SlotRecord{}
	for _, slot := range slots {
		slotsByRef[slot.Ref.ShardName+"/"+strconv.Itoa(slot.Ref.Slot)] = slot
	}
	for key := range bitmapSlots(bitmap) {
		slot, found := slotsByRef[key]
		if !found {
			continue
		}
		if slot.Identity.Node != "" {
			nodes[slot.Identity.Node] = struct{}{}
		}
		if slot.Identity.Role == "master" {
			result.MasterCount++
		} else if slot.Identity.Role == "worker" {
			result.WorkerCount++
		}
	}
	result.AffectedNodeCount = len(nodes)
	for _, sample := range sampleMap {
		if sample.Rank != nil {
			ranks[*sample.Rank] = struct{}{}
		}
		result.Samples = append(result.Samples, sample)
	}
	result.RankCount = len(ranks)
	model.SortSamples(result.Samples)
	if len(result.Samples) > model.MaxEventSamples {
		result.Samples = result.Samples[:model.MaxEventSamples]
	}
	return result, nil
}

func mergeRange(payload *model.EventPayload, first, last time.Time) {
	if payload.FirstSeen.IsZero() || first.Before(payload.FirstSeen) {
		payload.FirstSeen = first.UTC()
	}
	if payload.LastSeen.IsZero() || last.After(payload.LastSeen) {
		payload.LastSeen = last.UTC()
	}
}

type bitmapValue struct {
	meta model.ShardBitmap
	data []byte
}

func bitmapKey(item model.ShardBitmap) string {
	return strings.Join([]string{item.ShardName, item.ShardUID, item.MappingUID, fmt.Sprint(item.MappingGeneration)}, "\x1f")
}

func mergeBitmap(values map[string]bitmapValue, item model.ShardBitmap) error {
	data, err := base64.StdEncoding.DecodeString(item.Bitmap)
	if err != nil {
		return fmt.Errorf("decode Event bitmap: %w", err)
	}
	key := bitmapKey(item)
	current := values[key]
	if len(current.data) < len(data) {
		current.data = append(current.data, make([]byte, len(data)-len(current.data))...)
	}
	for i := range data {
		current.data[i] |= data[i]
	}
	current.meta = item
	values[key] = current
	return nil
}

func addSlot(values map[string]bitmapValue, ref model.PodSlotRef) error {
	if ref.Slot < 0 {
		return fmt.Errorf("negative Pod slot")
	}
	meta := model.ShardBitmap{ShardName: ref.ShardName, ShardUID: ref.ShardUID, MappingUID: ref.MappingUID, MappingGeneration: ref.MappingGeneration}
	key := bitmapKey(meta)
	current := values[key]
	need := ref.Slot/8 + 1
	if len(current.data) < need {
		current.data = append(current.data, make([]byte, need-len(current.data))...)
	}
	current.data[ref.Slot/8] |= byte(1 << uint(ref.Slot%8))
	current.meta = meta
	values[key] = current
	return nil
}

func encodeBitmaps(values map[string]bitmapValue) []model.ShardBitmap {
	result := make([]model.ShardBitmap, 0, len(values))
	for _, value := range values {
		value.meta.Bitmap = base64.StdEncoding.EncodeToString(value.data)
		result = append(result, value.meta)
	}
	sort.Slice(result, func(i, j int) bool { return bitmapKey(result[i]) < bitmapKey(result[j]) })
	return result
}

func bitmapCount(values map[string]bitmapValue) int {
	count := 0
	for _, value := range values {
		for _, b := range value.data {
			count += bits.OnesCount8(b)
		}
	}
	return count
}

func bitmapSlots(values map[string]bitmapValue) map[string]struct{} {
	result := map[string]struct{}{}
	for _, value := range values {
		for i, b := range value.data {
			for bit := 0; bit < 8; bit++ {
				if b&(1<<uint(bit)) != 0 {
					result[value.meta.ShardName+"/"+strconv.Itoa(i*8+bit)] = struct{}{}
				}
			}
		}
	}
	return result
}

func (c *Client) stageEvent(ctx context.Context, request CommitRequest, name string, payload model.EventPayload) error {
	resource := c.dynamic.Resource(EventGVR).Namespace(request.Identity.Namespace)
	object, err := resource.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		controller, block := true, true
		object = &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisEvent",
			"metadata": map[string]any{"name": name, "namespace": request.Identity.Namespace, "labels": map[string]any{sessionLabel: request.SessionName, "analysis.primus-safe.io/rule": sanitizeLabel(payload.Rule)}, "ownerReferences": []any{map[string]any{"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisSession", "name": request.SessionName, "uid": request.SessionUID, "controller": controller, "blockOwnerDeletion": block}}},
			"spec":     map[string]any{"sessionRef": request.SessionName, "workloadID": request.Identity.WorkloadID, "workloadUID": request.Identity.WorkloadUID, "dispatch": request.Identity.Dispatch, "pytorchJobName": request.Identity.JobName, "pytorchJobUID": request.Identity.PyTorchJobUID, "jobKind": request.Identity.JobKind, "rule": payload.Rule},
		}}
		object, err = resource.Create(ctx, object, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			object, err = resource.Get(ctx, name, metav1.GetOptions{})
		}
	}
	if err != nil {
		return err
	}
	return updateStatusWithRetry(ctx, resource, name, func(current *unstructured.Unstructured) error {
		state, err := decodeEventState(current)
		if err != nil {
			return err
		}
		state.StagedNext = &payload
		data, _ := json.Marshal(state)
		if len(data) > model.MaxObjectBytes {
			return fmt.Errorf("EventObjectTooLarge: %s is %d bytes", name, len(data))
		}
		var value map[string]any
		_ = json.Unmarshal(data, &value)
		return unstructured.SetNestedField(current.Object, value, "status", "versions")
	})
}

func (c *Client) promoteEvent(ctx context.Context, namespace, name string, epoch int64) error {
	resource := c.dynamic.Resource(EventGVR).Namespace(namespace)
	return updateStatusWithRetry(ctx, resource, name, func(current *unstructured.Unstructured) error {
		state, err := decodeEventState(current)
		if err != nil {
			return err
		}
		if state.StagedNext == nil || state.StagedNext.Epoch != epoch {
			return nil
		}
		state.PreviousCommitted = state.CurrentCommitted
		state.CurrentCommitted = state.StagedNext
		state.StagedNext = nil
		data, _ := json.Marshal(state)
		var value map[string]any
		_ = json.Unmarshal(data, &value)
		return unstructured.SetNestedField(current.Object, value, "status", "versions")
	})
}

func (c *Client) listEventRecords(ctx context.Context, namespace, sessionName string, epoch int64) ([]eventRecord, error) {
	list, err := c.dynamic.Resource(EventGVR).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: sessionLabel + "=" + sessionName})
	if err != nil {
		return nil, err
	}
	result := []eventRecord{}
	for i := range list.Items {
		state, err := decodeEventState(&list.Items[i])
		if err != nil {
			return nil, err
		}
		payload, ok := eventPayloadAt(state, epoch)
		if !ok {
			continue
		}
		result = append(result, eventRecord{name: list.Items[i].GetName(), object: list.Items[i].DeepCopy(), payload: payload})
	}
	return result, nil
}

func decodeEventState(object *unstructured.Unstructured) (VersionedEventState, error) {
	state := VersionedEventState{}
	raw, found, _ := unstructured.NestedFieldNoCopy(object.Object, "status", "versions")
	if !found {
		return state, nil
	}
	data, _ := json.Marshal(raw)
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("decode Event %s: %w", object.GetName(), err)
	}
	return state, nil
}

func eventPayloadAt(state VersionedEventState, epoch int64) (model.EventPayload, bool) {
	for _, payload := range []*model.EventPayload{state.StagedNext, state.CurrentCommitted, state.PreviousCommitted} {
		if payload != nil && payload.Epoch <= epoch {
			return *payload, true
		}
	}
	return model.EventPayload{}, false
}

func (c *Client) snapshotSummary(ctx context.Context, namespace, sessionName string, epoch int64) (SnapshotSummary, error) {
	events, err := c.listEventRecords(ctx, namespace, sessionName, epoch)
	if err != nil {
		return SnapshotSummary{}, err
	}
	shards, err := c.listShardObjects(ctx, namespace, sessionName, epoch)
	if err != nil {
		return SnapshotSummary{}, err
	}
	eventParts := make([]string, 0, len(events))
	for _, event := range events {
		data, _ := json.Marshal(event.payload)
		digest := sha256.Sum256(data)
		eventParts = append(eventParts, event.name+"="+hex.EncodeToString(digest[:]))
	}
	shardParts := make([]string, 0, len(shards))
	for _, shard := range shards {
		data, _ := json.Marshal(shard.payload)
		digest := sha256.Sum256(data)
		shardParts = append(shardParts, shard.object.GetName()+"="+hex.EncodeToString(digest[:]))
	}
	sort.Strings(eventParts)
	sort.Strings(shardParts)
	eventDigest := sha256.Sum256([]byte(strings.Join(eventParts, "\x00")))
	shardDigest := sha256.Sum256([]byte(strings.Join(shardParts, "\x00")))
	return SnapshotSummary{EventCount: len(events), EventDigest: hex.EncodeToString(eventDigest[:]), ShardCount: len(shards), ShardDigest: hex.EncodeToString(shardDigest[:])}, nil
}
