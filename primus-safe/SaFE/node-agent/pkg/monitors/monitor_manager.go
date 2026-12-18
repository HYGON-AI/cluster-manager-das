// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package monitors

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	statepkg "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/state"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/node"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

const (
	configReloadRetryInitial = time.Second
	configReloadRetryMax     = 30 * time.Second
)

var errGenerationNotDrained = errors.New("old generation has unfinished durable work")

type MonitorManager struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu                   sync.RWMutex
	monitors             map[string]*Monitor
	bundle               *Bundle
	queue                *types.MonitorQueue
	node                 *node.Node
	opts                 *types.Options
	store                *statepkg.Store
	execLog              *utils.ExecutionLogger
	health               *health.Registry
	notifyExecutionError ExecutionErrorNotifier
	wg                   sync.WaitGroup
	started              bool
	reloadMu             sync.Mutex
	barrier              *types.GenerationBarrier

	preSwitchGuard func(string) error
}

func NewMonitorManager(parent context.Context, queue *types.MonitorQueue, opts *types.Options, n *node.Node,
	store *statepkg.Store, execLog *utils.ExecutionLogger, registry *health.Registry) *MonitorManager {
	ctx, cancel := context.WithCancel(parent)
	return &MonitorManager{
		ctx: ctx, cancel: cancel, monitors: make(map[string]*Monitor), queue: queue,
		node: n, opts: opts, store: store, execLog: execLog, health: registry,
		barrier: types.NewGenerationBarrier(),
	}
}

// SetPreSwitchGuard installs a durable-state gate evaluated while exporters
// are excluded, after old monitors and their in-flight scripts are stopped.
func (m *MonitorManager) SetPreSwitchGuard(guard func(string) error) { m.preSwitchGuard = guard }

func (m *MonitorManager) GenerationBarrier() *types.GenerationBarrier { return m.barrier }

func (m *MonitorManager) SetExecutionErrorNotifier(notifier ExecutionErrorNotifier) {
	m.notifyExecutionError = notifier
}

func (m *MonitorManager) Start() error {
	if m.started {
		return nil
	}
	if err := m.Prepare(); err != nil {
		return err
	}
	m.mu.RLock()
	values := make([]*Monitor, 0, len(m.monitors))
	for _, monitor := range m.monitors {
		values = append(values, monitor)
	}
	m.mu.RUnlock()
	for _, monitor := range values {
		monitor.Start()
	}
	m.started = true
	m.wg.Add(1)
	go m.watchConfig()
	return nil
}

// Prepare validates and materializes the initial generation without scheduling
// scripts. Daemon replays the core WAL between Prepare and Start.
func (m *MonitorManager) Prepare() error {
	m.mu.RLock()
	alreadyPrepared := m.bundle != nil
	m.mu.RUnlock()
	if alreadyPrepared {
		return nil
	}
	bundle, err := LoadBundle(m.opts.ConfigMapPath, m.opts.FaultPolicyPath, m.opts.ScriptPath, m.opts.ExpectedPolicyDigest)
	if err != nil {
		return err
	}
	if err := m.store.RecoverFSMReset(bundle.Revision); err != nil {
		return fmt.Errorf("recover interrupted FSM migration: %w", err)
	}
	if err := m.barrier.Switch(bundle.Revision, func() error {
		return m.installBundle(bundle, true, false)
	}); err != nil {
		return err
	}
	if m.health != nil {
		m.health.SetAllowlist(bundle.IDs())
		m.health.SetReady("configuration", true)
	}
	return nil
}

func (m *MonitorManager) Stop() {
	if m == nil || !m.started {
		return
	}
	m.cancel()
	m.wg.Wait()
	m.stopAll()
	m.started = false
}

func (m *MonitorManager) Generation() string {
	return m.barrier.Current()
}

func (m *MonitorManager) PolicyDigest() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.bundle == nil {
		return ""
	}
	return m.bundle.ScriptPolicyDigest
}

func (m *MonitorManager) ActivePolicies() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make(map[string]string)
	if m.bundle == nil {
		return result
	}
	for name, config := range m.bundle.Monitors {
		if config.IsEnable() {
			result[config.ID] = m.bundle.Policies[name].Action
		}
	}
	return result
}

func (m *MonitorManager) watchConfig() {
	defer m.wg.Done()
	backoff := time.Second
	for m.ctx.Err() == nil {
		watcher, err := utils.GetDirWatcher(m.opts.ConfigMapPath)
		if err == nil {
			if m.health != nil {
				m.health.SetDegraded("config_watch_failed", false)
			}
			backoff = time.Second
			err = m.consumeConfigWatch(watcher)
			_ = watcher.Close()
		}
		if m.ctx.Err() != nil {
			return
		}
		klog.ErrorS(err, "configuration watch unavailable; keeping current valid generation and retrying")
		if m.health != nil {
			m.health.SetDegraded("config_watch_failed", true)
		}
		timer := time.NewTimer(backoff)
		select {
		case <-m.ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}

func (m *MonitorManager) consumeConfigWatch(watcher *fsnotify.Watcher) error {
	var debounce <-chan time.Time
	for {
		select {
		case <-m.ctx.Done():
			return nil
		case _, ok := <-watcher.Events:
			if !ok {
				return fmt.Errorf("configuration watch event channel closed")
			}
			debounce = time.After(500 * time.Millisecond)
		case err, ok := <-watcher.Errors:
			if !ok {
				return fmt.Errorf("configuration watch error channel closed")
			}
			if err != nil {
				return fmt.Errorf("configuration watch error: %w", err)
			}
		case <-debounce:
			debounce = nil
			if err := retryGenerationReload(m.ctx, m.Reload, configReloadRetryInitial, configReloadRetryMax, func(err error) {
				klog.ErrorS(err, "configuration activation waiting for old durable work to drain")
				if m.health != nil {
					m.health.SetDegraded("config_reload_rejected", true)
				}
			}); err != nil {
				klog.ErrorS(err, "rejected configuration hot reload; retaining previous generation")
				if m.health != nil {
					m.health.SetDegraded("config_reload_rejected", true)
				}
			} else if m.health != nil {
				m.health.SetDegraded("config_reload_rejected", false)
			}
		}
	}
}

// retryGenerationReload retries only the transient post-quiesce drain gate.
// Syntax, policy, migration and installation errors remain fail-fast so an
// invalid hot configuration cannot create a retry storm. The exponential
// delay is capped, while retries continue until the durable work drains, the
// configuration changes to a terminally invalid value, or shutdown begins.
func retryGenerationReload(ctx context.Context, attempt func() error, initial, maximum time.Duration, onRetry func(error)) error {
	if initial <= 0 {
		initial = time.Second
	}
	if maximum < initial {
		maximum = initial
	}
	delay := initial
	for {
		err := attempt()
		if err == nil || !errors.Is(err, errGenerationNotDrained) {
			return err
		}
		if onRetry != nil {
			onRetry(err)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return ctx.Err()
		case <-timer.C:
		}
		if delay < maximum {
			delay *= 2
			if delay > maximum {
				delay = maximum
			}
		}
	}
}

func (m *MonitorManager) Reload() error {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	bundle, err := LoadBundle(m.opts.ConfigMapPath, m.opts.FaultPolicyPath, m.opts.ScriptPath, m.opts.ExpectedPolicyDigest)
	if err != nil {
		return err
	}
	m.mu.RLock()
	current := m.bundle
	m.mu.RUnlock()
	if current != nil && current.Revision == bundle.Revision {
		return nil
	}
	if current == nil {
		return fmt.Errorf("monitor manager has no active configuration")
	}
	if err := validateHotChange(current, bundle); err != nil {
		return err
	}
	migrationPending := false
	err = m.barrier.Switch(bundle.Revision, func() error {
		// Freeze and wait every old execution before the final durable-state
		// check. Otherwise a script can create an old-generation observation in
		// the gap between the check and Stop and have it discarded as stale.
		if err := m.quiesceAndCheckGeneration(current.Revision); err != nil {
			return m.restartAfterRejectedReload(current, err)
		}
		var migrateErr error
		migrationPending, migrateErr = m.migrateFSM(current, bundle)
		if migrateErr != nil {
			if migrationPending {
				if rollbackErr := m.store.RollbackFSMReset(); rollbackErr != nil {
					return fmt.Errorf("FSM migration failed (%v) and rollback failed: %w", migrateErr, rollbackErr)
				}
				migrationPending = false
			}
			return m.restartAfterRejectedReload(current, migrateErr)
		}
		if err := m.installBundle(bundle, false, false); err != nil {
			if migrationPending {
				if rollbackErr := m.store.RollbackFSMReset(); rollbackErr != nil {
					return fmt.Errorf("install new generation failed (%v) and FSM rollback failed: %w", err, rollbackErr)
				}
				migrationPending = false
			}
			return m.restartAfterRejectedReload(current, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if migrationPending {
		if err := m.store.CommitFSMReset(bundle.Revision); err != nil {
			klog.ErrorS(err, "FSM migration commit marker remains for startup recovery")
			if m.health != nil {
				m.health.SetIssue("state", "fsm_migration", true)
				m.health.SetDegraded("fsm_migration_commit_pending", true)
			}
		} else if m.health != nil {
			m.health.SetIssue("state", "fsm_migration", false)
			m.health.SetDegraded("fsm_migration_commit_pending", false)
		}
	}
	// Generation is now visible; only now may the immediate first run enqueue.
	m.startCurrentMonitors()
	return nil
}

func (m *MonitorManager) quiesceAndCheckGeneration(generation string) error {
	m.stopAll()
	if m.preSwitchGuard != nil {
		if err := m.preSwitchGuard(generation); err != nil {
			return fmt.Errorf("%w: %v", errGenerationNotDrained, err)
		}
	}
	return nil
}

func (m *MonitorManager) startCurrentMonitors() {
	m.mu.RLock()
	values := make([]*Monitor, 0, len(m.monitors))
	for _, monitor := range m.monitors {
		values = append(values, monitor)
	}
	m.mu.RUnlock()
	for _, monitor := range values {
		monitor.Start()
	}
}

func (m *MonitorManager) restartAfterRejectedReload(current *Bundle, cause error) error {
	if err := m.installBundle(current, false, true); err != nil {
		return fmt.Errorf("reload failed (%v) and previous generation could not restart: %w", cause, err)
	}
	return cause
}

func validateHotChange(oldBundle, newBundle *Bundle) error {
	for name, oldConfig := range oldBundle.Monitors {
		newConfig, ok := newBundle.Monitors[name]
		if !ok {
			return fmt.Errorf("destructive hot change rejected: monitor %s removed", name)
		}
		oldPolicy := oldBundle.Policies[name]
		newPolicy := newBundle.Policies[name]
		if oldConfig.ID != newConfig.ID || oldConfig.Script != newConfig.Script ||
			oldConfig.Chip != newConfig.Chip || oldConfig.Toggle != newConfig.Toggle ||
			oldPolicy.Action != newPolicy.Action || oldPolicy.Toggle != newPolicy.Toggle {
			return fmt.Errorf("destructive hot change rejected for monitor %s (id/script/chip/toggle/action)", name)
		}
	}
	return nil
}

func (m *MonitorManager) migrateFSM(oldBundle, newBundle *Bundle) (bool, error) {
	resets := make([]statepkg.FSM, 0)
	for name, oldConfig := range oldBundle.Monitors {
		newConfig := newBundle.Monitors[name]
		semanticChange := oldConfig.TimeoutSecond != newConfig.TimeoutSecond ||
			oldConfig.ConsecutiveCount != newConfig.ConsecutiveCount ||
			!reflect.DeepEqual(oldConfig.Arguments, newConfig.Arguments) ||
			!reflect.DeepEqual(oldConfig.ArgumentSensitivity, newConfig.ArgumentSensitivity)
		if !semanticChange {
			continue
		}
		value, err := m.store.LoadFSM(oldConfig.ID)
		if statepkg.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if value.Active {
			// Established faults survive every accepted generation and can only be
			// recovered by a later explicit exit 0.
			continue
		}
		if value.Streak > 0 {
			resets = append(resets, value)
		}
	}
	if len(resets) == 0 {
		return false, nil
	}
	return true, m.store.ResetStreakBatchWithArchive(resets, newBundle.Revision)
}

func (m *MonitorManager) installBundle(bundle *Bundle, initial, start bool) error {
	newMonitors := make(map[string]*Monitor, len(bundle.Monitors))
	names := make([]string, 0, len(bundle.Monitors))
	for name := range bundle.Monitors {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		config := bundle.Monitors[name]
		if !config.IsEnable() || !m.node.IsMatchGpuChip(config.Chip) {
			continue
		}
		monitor, err := NewMonitor(m.ctx, config, bundle.Policies[name], m.queue, m.node, m.opts.ScriptPath,
			bundle.Revision, m.opts.ExpectedLockToken, m.store, m.execLog, m.health, m.notifyExecutionError)
		if err != nil {
			for _, created := range newMonitors {
				created.Stop()
			}
			return fmt.Errorf("initialize monitor %s: %w", config.ID, err)
		}
		newMonitors[config.ID] = monitor
	}
	if !initial {
		m.stopAll()
	}
	m.mu.Lock()
	m.monitors = newMonitors
	m.bundle = bundle
	m.mu.Unlock()
	if start {
		for _, monitor := range newMonitors {
			monitor.Start()
		}
	}
	klog.InfoS("activated monitor configuration generation", "revision", bundle.Revision,
		"scriptPolicyDigest", bundle.ScriptPolicyDigest, "monitors", len(newMonitors))
	return nil
}

func (m *MonitorManager) stopAll() {
	m.mu.RLock()
	values := make([]*Monitor, 0, len(m.monitors))
	for _, monitor := range m.monitors {
		values = append(values, monitor)
	}
	m.mu.RUnlock()
	for _, monitor := range values {
		monitor.Stop()
	}
}

func (m *MonitorManager) MonitorCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.monitors)
}
