package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"training-analysis/internal/model"
)

type SlotRecord struct {
	Identity model.PodIdentity
	Ref      model.PodSlotRef
}

type ShardPayload struct {
	Epoch             int64               `json:"epoch"`
	MappingUID        string              `json:"mappingUid"`
	MappingGeneration int64               `json:"mappingGeneration"`
	Slots             []model.PodIdentity `json:"slots"`
	ParserState       model.ParserState   `json:"parserState,omitempty"`
}

type VersionedShardState struct {
	PreviousCommitted *ShardPayload `json:"previousCommitted,omitempty"`
	CurrentCommitted  *ShardPayload `json:"currentCommitted,omitempty"`
	StagedNext        *ShardPayload `json:"stagedNext,omitempty"`
}

type shardObject struct {
	object  *unstructured.Unstructured
	payload ShardPayload
}

func (c *Client) EnsurePodShards(ctx context.Context, identity model.WorkloadIdentity, sessionName, sessionUID string, committedEpoch int64, maxIncarnations int) (map[string]SlotRecord, bool, error) {
	objects, err := c.listShardObjects(ctx, identity.Namespace, sessionName, committedEpoch)
	if err != nil {
		return nil, false, err
	}
	total := 0
	byIncarnation := map[string]SlotRecord{}
	for _, item := range objects {
		total += len(item.payload.Slots)
		for slot, pod := range item.payload.Slots {
			byIncarnation[incarnationKey(pod)] = SlotRecord{Identity: pod, Ref: slotRef(item.object, item.payload, slot)}
		}
	}
	changed := false
	for _, pod := range identity.Pods {
		if pod.UID == "" || pod.ContainerID == "" || pod.ContainerName == "" {
			continue
		}
		key := incarnationKey(pod)
		if _, found := byIncarnation[key]; found {
			continue
		}
		if total >= maxIncarnations {
			return nil, changed, fmt.Errorf("IdentityCapacityExceeded: %d Pod incarnations", total)
		}
		index := -1
		for i := range objects {
			if len(objects[i].payload.Slots) < c.podsPerShard {
				index = i
				break
			}
		}
		if index < 0 {
			item, err := c.createShard(ctx, identity, sessionName, sessionUID, len(objects), committedEpoch)
			if err != nil {
				return nil, changed, err
			}
			objects = append(objects, item)
			index = len(objects) - 1
		}
		if pod.FirstObserved.IsZero() {
			pod.FirstObserved = time.Now().UTC()
		}
		objects[index].payload.Slots = append(objects[index].payload.Slots, pod)
		objects[index].payload.MappingGeneration++
		if err := c.saveShardCurrent(ctx, identity.Namespace, objects[index].object.GetName(), objects[index].payload); err != nil {
			return nil, changed, err
		}
		ref := slotRef(objects[index].object, objects[index].payload, len(objects[index].payload.Slots)-1)
		byIncarnation[key] = SlotRecord{Identity: pod, Ref: ref}
		total++
		changed = true
	}
	result := map[string]SlotRecord{}
	for _, item := range byIncarnation {
		// Pod UID is immutable and sufficient to select the current container epoch.
		// When a container restarts, the newer slot wins for live log correlation.
		old, found := result[item.Identity.UID]
		if !found || item.Identity.FirstObserved.After(old.Identity.FirstObserved) {
			result[item.Identity.UID] = item
		}
	}
	return result, changed, nil
}

func (c *Client) LoadSlots(ctx context.Context, namespace, sessionName string, epoch int64) ([]model.PodIdentity, map[string]SlotRecord, error) {
	objects, err := c.listShardObjects(ctx, namespace, sessionName, epoch)
	if err != nil {
		return nil, nil, err
	}
	pods := []model.PodIdentity{}
	refs := map[string]SlotRecord{}
	for _, item := range objects {
		for slot, pod := range item.payload.Slots {
			pods = append(pods, pod)
			refs[pod.UID] = SlotRecord{Identity: pod, Ref: slotRef(item.object, item.payload, slot)}
		}
	}
	return pods, refs, nil
}

func (c *Client) listShardObjects(ctx context.Context, namespace, sessionName string, epoch int64) ([]shardObject, error) {
	list, err := c.dynamic.Resource(ShardGVR).Namespace(namespace).List(ctx, metav1.ListOptions{LabelSelector: sessionLabel + "=" + sessionName})
	if err != nil {
		return nil, err
	}
	result := make([]shardObject, 0, len(list.Items))
	for i := range list.Items {
		state, err := decodeShardState(&list.Items[i])
		if err != nil {
			return nil, err
		}
		payload, ok := shardPayloadAt(state, epoch)
		if !ok {
			return nil, fmt.Errorf("CorrelationDataUnavailable: Shard %s lacks epoch %d", list.Items[i].GetName(), epoch)
		}
		result = append(result, shardObject{object: list.Items[i].DeepCopy(), payload: payload})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].object.GetName() < result[j].object.GetName() })
	return result, nil
}

func (c *Client) createShard(ctx context.Context, identity model.WorkloadIdentity, sessionName, sessionUID string, index int, epoch int64) (shardObject, error) {
	name := fmt.Sprintf("shard-%s-%05d", shortHash(sessionName)[:12], index)
	mappingUID := shortHash(sessionUID + "\x00" + strconv.Itoa(index))
	controller := true
	block := true
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisShard",
		"metadata": map[string]any{
			"name": name, "namespace": identity.Namespace,
			"labels":          map[string]any{sessionLabel: sessionName, workloadHashLabel: shortHash(identity.WorkloadUID)},
			"ownerReferences": []any{map[string]any{"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisSession", "name": sessionName, "uid": sessionUID, "controller": controller, "blockOwnerDeletion": block}},
		},
		"spec": map[string]any{"sessionRef": sessionName, "workloadUID": identity.WorkloadUID, "dispatch": identity.Dispatch, "shardIndex": int64(index), "mappingUID": mappingUID},
	}}
	resource := c.dynamic.Resource(ShardGVR).Namespace(identity.Namespace)
	created, err := resource.Create(ctx, object, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		created, err = resource.Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return shardObject{}, err
	}
	payload := ShardPayload{Epoch: epoch, MappingUID: mappingUID, MappingGeneration: 1, Slots: []model.PodIdentity{}, ParserState: model.ParserState{}}
	if err := c.saveShardCurrent(ctx, identity.Namespace, name, payload); err != nil {
		return shardObject{}, err
	}
	created, err = resource.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return shardObject{}, err
	}
	return shardObject{object: created, payload: payload}, nil
}

func (c *Client) saveShardCurrent(ctx context.Context, namespace, name string, payload ShardPayload) error {
	resource := c.dynamic.Resource(ShardGVR).Namespace(namespace)
	for attempt := 0; attempt < 6; attempt++ {
		object, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		state, err := decodeShardState(object)
		if err != nil {
			return err
		}
		state.CurrentCommitted = &payload
		data, _ := json.Marshal(state)
		if len(data) > model.MaxObjectBytes {
			return fmt.Errorf("ShardObjectTooLarge: %s is %d bytes", name, len(data))
		}
		var value map[string]any
		_ = json.Unmarshal(data, &value)
		if err := unstructured.SetNestedField(object.Object, value, "status", "versions"); err != nil {
			return err
		}
		if _, err = resource.UpdateStatus(ctx, object, metav1.UpdateOptions{}); err == nil {
			return nil
		}
		if !apierrors.IsConflict(err) {
			return err
		}
	}
	return fmt.Errorf("update Shard %s/%s: too many conflicts", namespace, name)
}

func decodeShardState(object *unstructured.Unstructured) (VersionedShardState, error) {
	state := VersionedShardState{}
	raw, found, _ := unstructured.NestedFieldNoCopy(object.Object, "status", "versions")
	if !found {
		return state, nil
	}
	data, _ := json.Marshal(raw)
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("decode Shard %s: %w", object.GetName(), err)
	}
	return state, nil
}

func shardPayloadAt(state VersionedShardState, epoch int64) (ShardPayload, bool) {
	for _, payload := range []*ShardPayload{state.StagedNext, state.CurrentCommitted, state.PreviousCommitted} {
		if payload != nil && payload.Epoch <= epoch {
			return *payload, true
		}
	}
	return ShardPayload{}, false
}

// LoadParserState returns the parser state visible at the Session's committed
// epoch. Staged data from an interrupted page is deliberately invisible.
func (c *Client) LoadParserState(ctx context.Context, namespace, sessionName string, epoch int64) (model.ParserState, error) {
	objects, err := c.listShardObjects(ctx, namespace, sessionName, epoch)
	if err != nil {
		return nil, err
	}
	result := model.ParserState{}
	for _, item := range objects {
		for key, frame := range item.payload.ParserState {
			if _, exists := result[key]; exists {
				return nil, fmt.Errorf("ParserStateConflict: duplicate frame %q", key)
			}
			result[key] = frame
		}
	}
	return result, nil
}

func (c *Client) stageParserState(ctx context.Context, namespace, sessionName string, currentEpoch, nextEpoch int64, next model.ParserState) ([]string, error) {
	objects, err := c.listShardObjects(ctx, namespace, sessionName, currentEpoch)
	if err != nil {
		return nil, err
	}
	byPod := map[string]int{}
	for i, item := range objects {
		for _, pod := range item.payload.Slots {
			byPod[pod.UID] = i
		}
	}
	states := make([]model.ParserState, len(objects))
	for i := range states {
		states[i] = model.ParserState{}
	}
	for key, frame := range next {
		index, found := byPod[frame.PodUID]
		if !found {
			return nil, fmt.Errorf("ParserStateIdentityMissing: Pod UID %s", frame.PodUID)
		}
		states[index][key] = frame
	}
	changed := make([]string, 0, len(objects))
	for i, item := range objects {
		payload := item.payload
		payload.Epoch = nextEpoch
		payload.ParserState = states[i]
		name := item.object.GetName()
		resource := c.dynamic.Resource(ShardGVR).Namespace(namespace)
		if err := updateStatusWithRetry(ctx, resource, name, func(current *unstructured.Unstructured) error {
			versions, err := decodeShardState(current)
			if err != nil {
				return err
			}
			versions.StagedNext = &payload
			data, _ := json.Marshal(versions)
			if len(data) > model.MaxObjectBytes {
				return fmt.Errorf("ShardObjectTooLarge: %s is %d bytes", name, len(data))
			}
			var value map[string]any
			_ = json.Unmarshal(data, &value)
			return unstructured.SetNestedField(current.Object, value, "status", "versions")
		}); err != nil {
			return nil, err
		}
		changed = append(changed, name)
	}
	return changed, nil
}

func (c *Client) promoteShard(ctx context.Context, namespace, name string, epoch int64) error {
	resource := c.dynamic.Resource(ShardGVR).Namespace(namespace)
	return updateStatusWithRetry(ctx, resource, name, func(current *unstructured.Unstructured) error {
		state, err := decodeShardState(current)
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

func slotRef(object *unstructured.Unstructured, payload ShardPayload, slot int) model.PodSlotRef {
	return model.PodSlotRef{ShardName: object.GetName(), ShardUID: string(object.GetUID()), MappingUID: payload.MappingUID, MappingGeneration: payload.MappingGeneration, Slot: slot}
}

func incarnationKey(pod model.PodIdentity) string { return pod.UID + "\x1f" + pod.ContainerID }

func updateStatusWithRetry(ctx context.Context, resource dynamic.ResourceInterface, name string, mutate func(*unstructured.Unstructured) error) error {
	for attempt := 0; attempt < 6; attempt++ {
		object, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if err := mutate(object); err != nil {
			return err
		}
		if _, err = resource.UpdateStatus(ctx, object, metav1.UpdateOptions{}); err == nil {
			return nil
		}
		if !apierrors.IsConflict(err) {
			return err
		}
	}
	return fmt.Errorf("update status %s: too many conflicts", name)
}
