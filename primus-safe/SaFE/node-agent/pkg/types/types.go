// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package types

import (
	"fmt"
	"sync"
	"time"

	"k8s.io/client-go/util/workqueue"
)

const (
	StatusOK      = 0
	StatusError   = 1
	StatusUnknown = 2
	// StatusDisable is retained only for wire compatibility. Configuration
	// removal/disable is destructive and must never clear a live fault at runtime.
	StatusDisable = 127

	// Deprecated spelling retained for callers compiled against the old module.
	StatusOk = StatusOK

	DeploymentModeStandalone = "standalone"
	DeploymentModeIntegrated = "integrated"

	ConditionPrefix = "primus-safe."
	ConditionReason = "PrimusNodeAgentCheckFailed"
	TaintValue      = "primus-node-agent"
	// ConditionMessageMaxBytes is the prefix budget used by the transition
	// WAL, NodeCondition, and standalone webhook payload. A truncation marker
	// may be appended after this budget.
	ConditionMessageMaxBytes = 4096

	NodeStartupTimeLabel    = "primus-safe.node.startup.time"
	HygonHCUResource        = "hygon.com/hcu"
	LegacyGpuResource       = "amd.com/gpu"
	NVIDIAResource          = "nvidia.com/gpu"
	LegacyGpuIdentification = "feature.node.kubernetes.io/amd-gpu"
	NVIDIAIdentification    = "nvidia.com/gpu.present"

	FencePrefix             = "primus-safe.node-agent/"
	FenceModeAnnotation     = FencePrefix + "mode"
	FenceTokenAnnotation    = FencePrefix + "lock-token"
	FenceClusterAnnotation  = FencePrefix + "cluster-uid"
	AnchorModeAnnotation    = FencePrefix + "anchor-mode"
	AnchorTokenAnnotation   = FencePrefix + "anchor-lock-token"
	AnchorClusterAnnotation = FencePrefix + "anchor-cluster-uid"
	AnchorUIDAnnotation     = FencePrefix + "anchor-node-uid"

	AppConfig       = "config.yaml"
	MonitorConfig   = "monitors.yaml"
	FaultPolicy     = "fault-policy.yaml"
	ConfigSchemaV1  = "primus-safe.node-agent.config/v1"
	FSMStateVersion = 1
)

type MonitorQueue workqueue.TypedRateLimitingInterface[*MonitorMessage]

// GenerationBarrier linearizes configuration activation with durable exporter
// work. A result may hold a read lease only while its generation is current;
// reload takes the write lease and waits for every old mutation to finish.
type GenerationBarrier struct {
	mu         sync.RWMutex
	generation string
}

func NewGenerationBarrier() *GenerationBarrier { return &GenerationBarrier{} }

func (b *GenerationBarrier) Current() string {
	if b == nil {
		return ""
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.generation
}

// Acquire returns a release function only when expected is still current.
// The caller retains the lease through WAL and Kubernetes mutations.
func (b *GenerationBarrier) Acquire(expected string) (func(), bool) {
	if b == nil {
		return func() {}, false
	}
	b.mu.RLock()
	if expected == "" || expected != b.generation {
		b.mu.RUnlock()
		return func() {}, false
	}
	return b.mu.RUnlock, true
}

// Switch runs quiesce/migration while exporters are excluded, and publishes
// next only after the transaction succeeds.
func (b *GenerationBarrier) Switch(next string, transaction func() error) error {
	if b == nil || next == "" {
		return fmt.Errorf("configuration generation is empty")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := transaction(); err != nil {
		return err
	}
	b.generation = next
	return nil
}

// MonitorMessage is immutable output from one configuration generation.
// Action is advisory only: integrated mode ignores it and never writes taints.
type MonitorMessage struct {
	IntentID       string    `json:"intentId"`
	ID             string    `json:"monitorId"`
	StatusCode     int       `json:"statusCode"`
	Value          string    `json:"value,omitempty"`
	Action         string    `json:"action,omitempty"`
	Generation     string    `json:"generation"`
	TransitionTime time.Time `json:"transitionTime"`
}

// Id is kept as a compatibility accessor for old code during migration.
func (m *MonitorMessage) Id() string {
	if m == nil {
		return ""
	}
	return m.ID
}

func ConditionType(id string) string {
	if len(id) >= len(ConditionPrefix) && id[:len(ConditionPrefix)] == ConditionPrefix {
		return id
	}
	return ConditionPrefix + id
}
