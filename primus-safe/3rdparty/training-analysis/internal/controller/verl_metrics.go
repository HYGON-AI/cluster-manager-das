package controller

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"training-analysis/internal/kube"
	"training-analysis/internal/model"
)

const maxVerlSnapshots = 64
const maxVerlSnapshotBytes = 64 * 1024

func storeVerlMetric(state *kube.SessionState, o model.Observation) {
	if state.Metrics == nil {
		state.Metrics = map[string]model.MetricSnapshot{}
	}
	identity := strings.Join([]string{o.PodUID, o.ContainerID, o.MetricKind, o.Component, o.Process, o.Operation}, "\x00")
	key := fmt.Sprintf("verl-%x", sha256.Sum256([]byte(identity)))
	old, exists := state.Metrics[key]
	step, hasStep := o.Metrics["step"]
	oldStep, oldHasStep := old.Values["step"]
	if exists {
		if hasStep && oldHasStep && step < oldStep {
			return
		}
		if o.MetricKind != "checkpoint" || step != oldStep {
			if (!hasStep || !oldHasStep || step == oldStep) && !o.EventTime.After(old.EventTime) {
				return
			}
		}
	}
	snapshot := model.MetricSnapshot{
		MetricContext: o.MetricContext, ContainerID: o.ContainerID,
		Pod: o.Pod, PodUID: o.PodUID, Node: o.Node, Role: o.Role,
		EventTime: o.EventTime, EvidenceID: o.EvidenceID, Values: o.Metrics,
	}
	if o.Role == "submitter" {
		snapshot.AttemptUID = o.PodUID
	}
	// A start line and duration may arrive in either order. Merge only the same
	// source incarnation and checkpoint step; never attach an old path to a new step.
	if exists && o.MetricKind == "checkpoint" && hasStep && oldHasStep && step == oldStep {
		values := map[string]float64{}
		for k, v := range old.Values {
			values[k] = v
		}
		for k, v := range o.Metrics {
			values[k] = v
		}
		snapshot.Values = values
		if snapshot.CheckpointPath == "" {
			snapshot.CheckpointPath = old.CheckpointPath
		}
		if old.EventTime.After(snapshot.EventTime) {
			snapshot.EventTime, snapshot.EvidenceID = old.EventTime, old.EvidenceID
		}
	}
	state.Metrics[key] = snapshot
	pruneVerlMetrics(state.Metrics)
}

func pruneVerlMetrics(metrics map[string]model.MetricSnapshot) {
	keys := []string{}
	total := 0
	sizes := map[string]int{}
	for key, m := range metrics {
		if m.Framework != "verl" {
			continue
		}
		data, _ := json.Marshal(m)
		sizes[key] = len(data) + len(key)
		total += sizes[key]
		keys = append(keys, key)
	}
	// Discard oldest performance entries before training/evaluation/checkpoints.
	sort.Slice(keys, func(i, j int) bool {
		a, b := metrics[keys[i]], metrics[keys[j]]
		perfA := strings.HasPrefix(a.MetricKind, "queue_") || strings.HasPrefix(a.MetricKind, "storage_")
		perfB := strings.HasPrefix(b.MetricKind, "queue_") || strings.HasPrefix(b.MetricKind, "storage_")
		if perfA != perfB {
			return perfA
		}
		if a.EventTime.Equal(b.EventTime) {
			return keys[i] < keys[j]
		}
		return a.EventTime.Before(b.EventTime)
	})
	count := len(keys)
	for _, key := range keys {
		if count <= maxVerlSnapshots && total <= maxVerlSnapshotBytes {
			break
		}
		delete(metrics, key)
		total -= sizes[key]
		count--
	}
}
