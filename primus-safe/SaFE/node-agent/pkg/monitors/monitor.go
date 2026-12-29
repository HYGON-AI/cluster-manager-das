// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package monitors

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	statepkg "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/state"
	internaltimezone "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/timezone"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/node"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

type executionErrorWriter interface {
	Write(utils.ExecutionErrorRecord) error
}

type ExecutionErrorNotifier func(utils.ExecutionErrorRecord) error

type Monitor struct {
	config               MonitorConfig
	policy               Policy
	queue                *types.MonitorQueue
	scriptPath           string
	node                 *node.Node
	generation           string
	store                *statepkg.Store
	execLog              executionErrorWriter
	health               *health.Registry
	notifyExecutionError ExecutionErrorNotifier
	unknownNotified      bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	fsm    statepkg.FSM
	// A corrupt FSM is deliberately not overwritten automatically. Operators
	// retain the forensic file while live Condition/taint remain untouched.
	persistDisabled bool
	started         bool
}

type NodeInfo struct {
	ExpectedGpuCount         int    `json:"expectedGpuCount"`
	ObservedGpuCount         int    `json:"observedGpuCount"`
	ExpectedEphemeralStorage int64  `json:"expectedEphemeralStorage"`
	ObservedEphemeralStorage int64  `json:"observedEphemeralStorage"`
	ExpectedDiskType         string `json:"expectedDiskType"`
	ExpectedDiskCount        int    `json:"expectedDiskCount"`
	NodeName                 string `json:"nodeName"`
	WorkspaceID              string `json:"workspaceId"`
	ClusterID                string `json:"clusterId"`
	ObservedRDMACount        int    `json:"observeRdmaCount"`
	KubePodsSubnet           string `json:"kubePodsSubnet"`
}

func NewMonitor(parent context.Context, config MonitorConfig, policy Policy, queue *types.MonitorQueue,
	n *node.Node, scriptDir, generation, lockToken string, store *statepkg.Store,
	execLog *utils.ExecutionLogger, registry *health.Registry, notifier ...ExecutionErrorNotifier) (*Monitor, error) {
	schedule, err := monitorSchedule(config, os.Getenv("NODE_AGENT_NHC_INTERVAL_MINUTES"))
	if err != nil {
		return nil, err
	}
	config.Cronjob = schedule
	ctx, cancel := context.WithCancel(parent)
	m := &Monitor{
		config: config, policy: policy, queue: queue, scriptPath: filepath.Join(scriptDir, config.Script),
		node: n, generation: generation, store: store, execLog: execLog, health: registry,
		ctx: ctx, cancel: cancel,
		fsm: statepkg.FSM{
			SchemaVersion: types.FSMStateVersion, MonitorID: config.ID,
			Generation: generation, LockToken: lockToken,
		},
	}
	if len(notifier) > 0 {
		m.notifyExecutionError = notifier[0]
	}
	active, err := n.HasOwnCondition(config.ID)
	if err != nil {
		cancel()
		return nil, err
	}
	if persisted, err := store.LoadFSM(config.ID); err == nil {
		if persisted.LockToken != "" && persisted.LockToken != lockToken {
			cancel()
			return nil, fmt.Errorf("monitor %s FSM belongs to a different fencing token", config.ID)
		}
		m.fsm = persisted
		m.fsm.Active = active // the API is authoritative after a restart
		m.fsm.Generation = generation
		m.fsm.LockToken = lockToken
	} else if !statepkg.IsNotExist(err) {
		m.fsm.Active = active
		m.fsm.Streak = 0
		m.fsm.Degraded = true
		m.persistDisabled = true
		if registry != nil {
			registry.SetDegraded("fsm_corrupt", true)
			registry.SetIssue("state", "fsm_"+config.ID, true)
		}
		klog.ErrorS(err, "monitor FSM is corrupt; preserving file and disabling this monitor", "monitor", config.ID)
	} else {
		m.fsm.Active = active
	}
	return m, nil
}

func (m *Monitor) Start() {
	if m == nil || !m.config.IsEnable() || m.persistDisabled || m.started {
		return
	}
	m.started = true
	m.wg.Add(1)
	go m.startCronJob()
}

func (m *Monitor) Stop() {
	if m == nil {
		return
	}
	m.cancel()
	if m.started {
		m.wg.Wait()
	}
	m.started = false
}

func (m *Monitor) IsExited() bool { return m == nil || !m.started }

// Apply the deployment interval to the runtime copy of monitor 211 only.
func monitorSchedule(config MonitorConfig, nhcInterval string) (string, error) {
	if config.ID != "211" || nhcInterval == "" {
		return config.Cronjob, nil
	}
	minutes, err := strconv.Atoi(nhcInterval)
	// time.Duration is a signed 64-bit number of nanoseconds.
	if err != nil || minutes < 1 || minutes > 153722867 {
		return "", fmt.Errorf("node_agent.nhc_interval_minutes must be a positive integer within the scheduling range")
	}
	return fmt.Sprintf("@every %dm", minutes), nil
}

func (m *Monitor) startCronJob() {
	defer m.wg.Done()
	if !m.config.IsDebug {
		jitter := time.Duration(rand.Int63n(int64(30 * time.Second)))
		select {
		case <-time.After(jitter):
		case <-m.ctx.Done():
			return
		}
	}
	schedule, err := cron.ParseStandard(m.config.Cronjob)
	if err != nil {
		klog.ErrorS(err, "invalid cron schedule after validated load", "monitor", m.config.ID)
		return
	}
	c := cron.New(cron.WithChain(cron.SkipIfStillRunning(cron.VerbosePrintfLogger(klogPrintf{}))))
	c.Schedule(schedule, m)
	m.Run()
	c.Start()
	<-m.ctx.Done()
	stopCtx := c.Stop()
	<-stopCtx.Done()
}

func (m *Monitor) Run() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || m.persistDisabled {
		return
	}
	arguments := make([]string, 0, len(m.config.Arguments))
	for _, argument := range m.config.Arguments {
		converted, ok := m.convertReservedWord(argument)
		if !ok {
			m.fsm, _ = applyObservation(m.fsm, types.StatusUnknown, internaltimezone.Now())
			m.handleUnknown(utils.ExecutionResult{Code: types.StatusUnknown, ExitCode: -1, Failure: "failed to expand reserved argument"}, arguments)
			return
		}
		arguments = append(arguments, converted)
	}
	command := append([]string{m.scriptPath}, arguments...)
	result := utils.ExecuteScriptDetailed(m.ctx, command, time.Duration(m.config.TimeoutSecond)*time.Second, utils.DefaultOutputLimit)
	now := internaltimezone.Now()
	if isFilteredNHCResult(m.config.ID, result) {
		// Record freshness without clearing an active fault or emitting a transition.
		m.fsm.LastResult = "filtered"
		m.fsm.LastResultAt = now
		m.unknownNotified = false
		m.persistFSM()
		m.observe("filtered")
		klog.InfoS("run_nhc findings filtered", "monitor", m.config.ID)
		return
	}
	m.fsm, _ = applyObservation(m.fsm, result.Code, now)
	switch result.Code {
	case types.StatusOK:
		m.unknownNotified = false
		m.persistFSM()
		m.observe("healthy")
		m.enqueue(types.StatusOK, result.Output, now)
	case types.StatusError:
		m.unknownNotified = false
		m.persistFSM()
		m.observe("fault")
		if m.fsm.Streak >= m.config.ConsecutiveCount {
			m.enqueue(types.StatusError, result.Output, now)
		}
	default:
		m.handleUnknown(result, arguments)
	}
}

func isFilteredNHCResult(id string, result utils.ExecutionResult) bool {
	return id == "211" && result.ExitCode == 3 && !result.TimedOut && result.Signal == "" &&
		strings.TrimSpace(result.Output) == "3，NHC 故障全部被过滤"
}

func (m *Monitor) handleUnknown(result utils.ExecutionResult, arguments []string) {
	m.persistFSM()
	m.observe("unknown")
	reason := result.Failure
	if reason == "" {
		reason = "script returned an unknown result"
	}
	reason = utils.RedactTextLimit(reason, 1024)
	record := utils.ExecutionErrorRecord{
		Time: internaltimezone.Now(), Node: m.node.GetK8sNode().Name, MonitorID: m.config.ID,
		Script: m.scriptPath, Arguments: utils.RedactArguments(arguments, m.config.ArgumentSensitivity),
		ExitCode: result.ExitCode, Signal: result.Signal, TimeoutSeconds: m.config.TimeoutSecond,
		FailureReason: reason, Truncated: result.Truncated,
	}
	if err := m.execLog.Write(record); err != nil {
		klog.ErrorS(err, "failed to persist execution error log", "monitor", m.config.ID)
		if m.health != nil {
			m.health.SetDegraded("execution_log_unwritable", true)
		}
	} else if m.health != nil {
		m.health.SetDegraded("execution_log_unwritable", false)
	}
	if m.notifyExecutionError != nil && !m.unknownNotified {
		if err := m.notifyExecutionError(record); err != nil {
			klog.ErrorS(err, "failed to enqueue execution-error test notification", "monitor", m.config.ID)
			if m.health != nil {
				m.health.SetDegraded("webhook_execution_error_test", true)
			}
		} else {
			m.unknownNotified = true
			if m.health != nil {
				m.health.SetDegraded("webhook_execution_error_test", false)
			}
		}
	}
}

func applyObservation(value statepkg.FSM, status int, at time.Time) (statepkg.FSM, string) {
	switch status {
	case types.StatusOK:
		value.LastResultAt = internaltimezone.InBeijing(at)
		value.Streak = 0
		value.LastResult = "healthy"
		return value, "healthy"
	case types.StatusError:
		value.LastResultAt = internaltimezone.InBeijing(at)
		value.Streak++
		value.LastResult = "fault"
		return value, "fault"
	default:
		// Unknown is not a health verdict and never changes Active or emits an
		// exporter event. It does break a pre-threshold sequence of explicit
		// failures: failures separated by an execution error are not consecutive.
		// Persist the unknown timestamp for faithful restart diagnostics without
		// clearing an established fault.
		value.LastResultAt = internaltimezone.InBeijing(at)
		value.LastResult = "unknown"
		if !value.Active {
			value.Streak = 0
		}
		return value, "unknown"
	}
}

func (m *Monitor) enqueue(status int, output string, at time.Time) {
	message := &types.MonitorMessage{
		ID: m.config.ID, StatusCode: status, Value: utils.RedactText(output), Action: m.policy.Action,
		Generation: m.generation, TransitionTime: at,
	}
	stored, err := m.store.SaveObservationIntent(message)
	if err != nil {
		klog.ErrorS(err, "failed to persist monitor observation intent", "monitor", m.config.ID)
		if m.health != nil {
			m.health.SetIssue("state", "intent_"+m.config.ID, true)
			m.health.SetDegraded("observation_intent_persist_failed", true)
		}
		return
	}
	if !stored {
		if m.health != nil {
			m.health.Inc("observation_intent_already_pending")
		}
		return
	}
	if m.health != nil {
		m.health.SetIssue("state", "intent_"+m.config.ID, false)
		m.health.SetDegraded("observation_intent_persist_failed", false)
	}
	(*m.queue).Add(message)
}

func (m *Monitor) persistFSM() {
	if m.persistDisabled {
		return
	}
	m.fsm.Generation = m.generation
	updated, err := m.store.SaveObservation(m.fsm)
	if err != nil {
		m.fsm.Degraded = true
		if m.health != nil {
			m.health.SetDegraded("fsm_persist_failed", true)
			m.health.SetIssue("state", "fsm_"+m.config.ID, true)
		}
		klog.ErrorS(err, "failed to persist monitor FSM", "monitor", m.config.ID)
		return
	}
	m.fsm = updated
	if m.health != nil {
		m.health.SetDegraded("fsm_persist_failed", false)
		m.health.SetIssue("state", "fsm_"+m.config.ID, false)
	}
}

func (m *Monitor) observe(kind string) {
	if m.health != nil {
		m.health.ObserveResult(m.config.ID, kind)
	}
}

func (m *Monitor) convertReservedWord(argument string) (string, bool) {
	if argument != "$Node" {
		return argument, true
	}
	info := m.generateNodeInfo()
	if info == nil {
		return "", false
	}
	data, err := json.Marshal(info)
	return string(data), err == nil
}

func (m *Monitor) generateNodeInfo() *NodeInfo {
	current := m.node.GetK8sNode()
	if current == nil {
		return nil
	}
	disk := node.DecodeDiskInfo(current)
	info := &NodeInfo{
		NodeName: current.Name, WorkspaceID: current.Labels[node.WorkspaceIDLabel], ClusterID: current.Labels[node.ClusterIDLabel],
		ExpectedGpuCount: parseInt(current.Labels[node.NodeGPUCountLabel]), ExpectedEphemeralStorage: disk.EphemeralStorage,
		ExpectedDiskType: disk.Type, ExpectedDiskCount: disk.Count, KubePodsSubnet: current.Annotations[node.NodeSubnetAnnotation],
	}
	if quantity := m.node.GetGpuQuantity(); !quantity.IsZero() {
		info.ObservedGpuCount = int(quantity.Value())
	}
	if quantity := m.node.GetEphemeralStorage(); !quantity.IsZero() {
		info.ObservedEphemeralStorage = quantity.Value()
	}
	for name, quantity := range current.Status.Allocatable {
		if isRDMAResource(name) {
			info.ObservedRDMACount += int(quantity.Value())
		}
	}
	return info
}

func isRDMAResource(name corev1.ResourceName) bool {
	value := string(name)
	return value == "rdma/hca" || value == "rdma/rdma_shared_device_a" || filepath.Base(value) == "rdma"
}

func parseInt(value string) int {
	n, _ := strconv.Atoi(value)
	return n
}

type klogPrintf struct{}

func (klogPrintf) Printf(format string, values ...interface{}) { klog.Warningf(format, values...) }

func (m *Monitor) Config() MonitorConfig { return m.config }
func (m *Monitor) Policy() Policy        { return m.policy }

func (m *Monitor) String() string { return fmt.Sprintf("monitor(%s,%s)", m.config.ID, m.generation) }
