// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package daemon

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/hostmetrics"
	statepkg "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/state"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/webhook"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/exporters"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/monitors"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/node"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

type Daemon struct {
	ctx    context.Context
	cancel context.CancelFunc
	opts   *types.Options
	queue  types.MonitorQueue

	node        *node.Node
	monitors    *monitors.MonitorManager
	exporters   *exporters.ExporterManager
	k8sExporter *exporters.K8sExporter
	state       *statepkg.Store
	lease       *statepkg.Lease
	wal         *statepkg.WAL
	outbox      *webhook.Outbox
	webhookCfg  webhook.Config
	webhookOn   bool
	health      *health.Registry
	logFile     io.Closer
	initialized bool
	wg          sync.WaitGroup
}

var compiledVersion, compiledSourceDigest, compiledBuildDigest = "dev", "unknown", "unknown"

func SetBuildIdentity(version, sourceDigest, buildDigest string) {
	compiledVersion, compiledSourceDigest, compiledBuildDigest = version, sourceDigest, buildDigest
}

func NewDaemon() (*Daemon, error) {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	d := &Daemon{ctx: ctx, cancel: cancel, opts: &types.Options{}, queue: exporters.NewQueue()}
	if err := d.opts.Init(); err != nil {
		cancel()
		return nil, err
	}
	if err := d.initLogging(); err != nil {
		cancel()
		return nil, err
	}
	store, err := statepkg.NewStore(d.opts.StatePath)
	if err != nil {
		d.closeResources()
		return nil, err
	}
	d.state = store
	if d.lease, err = store.AcquireLease(); err != nil {
		d.closeResources()
		return nil, err
	}
	d.health = health.New(nil)
	d.health.AddMetricSource(hostmetrics.New("/host/proc/stat", "/host/proc/meminfo"))
	d.health.SetReady("state", true)
	executionLog, err := utils.NewExecutionLogger(d.opts.ExecutionLogPath, utils.DefaultExecutionLogBytes, utils.DefaultExecutionLogFiles)
	if err != nil {
		d.closeResources()
		return nil, err
	}
	d.wal, err = statepkg.NewWAL(d.opts.StatePath)
	if err != nil {
		d.closeResources()
		return nil, err
	}
	if d.opts.DeploymentMode == types.DeploymentModeStandalone {
		d.webhookCfg, d.webhookOn, err = webhook.LoadConfig(d.opts.WebhookConfigFile)
		if err != nil {
			d.closeResources()
			return nil, fmt.Errorf("load standalone webhook configuration: %w", err)
		}
		if d.webhookOn {
			d.outbox, err = webhook.NewOutbox(d.opts.StatePath, d.webhookCfg.OutboxMaxBytes)
			if err != nil {
				d.closeResources()
				return nil, err
			}
			if d.webhookCfg.AllowInsecureHTTP {
				d.health.SetDegraded("insecure_webhook_http", true)
			}
			d.outbox.SetErrorHandler(func(storageErr error) {
				d.health.SetDegraded("webhook_storage", storageErr != nil)
			})
		}
	}
	d.node, err = node.NewNode(d.ctx, d.opts, d.health)
	if err != nil {
		d.closeResources()
		return nil, err
	}
	d.monitors = monitors.NewMonitorManager(d.ctx, &d.queue, d.opts, d.node, d.state, executionLog, d.health)
	if d.webhookOn && d.webhookCfg.NotifyUnknownNode == d.opts.NodeName && d.webhookCfg.NotifyUnknownID != "" {
		d.monitors.SetExecutionErrorNotifier(func(record utils.ExecutionErrorRecord) error {
			if record.MonitorID != d.webhookCfg.NotifyUnknownID {
				return nil
			}
			return d.outbox.Enqueue(webhook.NewExecutionErrorTestEvent(record))
		})
	}
	d.k8sExporter = exporters.NewK8sExporter(d.node, d.opts.DeploymentMode, d.opts.ExpectedLockToken,
		d.wal, d.state, d.outbox, d.webhookOn, d.monitors.GenerationBarrier(), d.health)
	d.k8sExporter.SetObservationPromoter(func(message *types.MonitorMessage) {
		d.queue.Add(message)
	})
	d.monitors.SetPreSwitchGuard(d.k8sExporter.EnsureGenerationDrained)
	d.exporters = exporters.NewExporterManager(d.ctx, &d.queue, d.k8sExporter)
	d.initialized = true
	return d, nil
}

func (d *Daemon) Start() error {
	if d == nil || !d.initialized {
		return fmt.Errorf("node-agent daemon is not initialized")
	}
	defer d.Stop()
	// Bind liveness immediately. Readiness remains false until configuration,
	// fencing, replay and monitor startup have all completed.
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		if err := health.Serve(d.ctx, d.opts.HealthAddress, d.health); err != nil {
			klog.ErrorS(err, "health endpoint stopped")
			d.cancel()
		}
	}()
	if err := d.monitors.Prepare(); err != nil {
		return fmt.Errorf("initial configuration rejected: %w", err)
	}
	if err := d.node.Start(); err != nil {
		return fmt.Errorf("fencing validation/start: %w", err)
	}
	// Replay all prepared core transitions before any script can be scheduled.
	if err := d.k8sExporter.Replay(); err != nil {
		d.health.SetIssue("state", "wal_replay", true)
		return fmt.Errorf("replay durable state transitions: %w", err)
	}
	d.health.SetIssue("state", "wal_replay", false)
	if err := d.k8sExporter.ReconcileCurrent(d.monitors.ActivePolicies(), d.monitors.Generation()); err != nil {
		return fmt.Errorf("reconcile owned startup state: %w", err)
	}
	d.replayObservationIntents()
	if err := d.monitors.Start(); err != nil {
		return err
	}
	d.exporters.Start()
	if d.webhookOn {
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			d.outbox.Run(d.ctx, d.webhookCfg,
				func(depth int) { d.health.SetGauge("webhook_outbox_depth", float64(depth)) },
				func() { d.health.Inc("webhook_dead_letter") })
		}()
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		d.replayLoop()
	}()
	klog.InfoS("node-agent started", "mode", d.opts.DeploymentMode, "node", d.opts.NodeName,
		"revision", d.monitors.Generation(), "scriptPolicyDigest", d.monitors.PolicyDigest(), "webhookEnabled", d.webhookOn)
	<-d.ctx.Done()
	return nil
}

func (d *Daemon) replayLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-d.ctx.Done():
			return
		case <-ticker.C:
			if err := d.k8sExporter.Replay(); err != nil {
				klog.ErrorS(err, "periodic durable transition replay failed")
				d.health.SetIssue("state", "wal_replay", true)
				d.health.SetDegraded("wal_replay_failed", true)
			} else {
				d.health.SetIssue("state", "wal_replay", false)
				d.health.SetDegraded("wal_replay_failed", false)
			}
			d.replayObservationIntents()
		}
	}
}

func (d *Daemon) replayObservationIntents() {
	intents, err := d.state.LoadObservationIntents()
	if err != nil {
		klog.ErrorS(err, "failed to read durable monitor observation intents")
		d.health.SetIssue("state", "observation_replay", true)
		d.health.SetDegraded("observation_intent_replay_failed", true)
		return
	}
	failed := false
	for _, intent := range intents {
		if err := d.k8sExporter.Handle(intent); err != nil {
			klog.ErrorS(err, "durable monitor observation remains pending", "monitor", intent.ID, "intent", intent.IntentID)
			failed = true
			continue
		}
	}
	remaining, reloadErr := d.state.LoadObservationIntents()
	if reloadErr != nil || len(remaining) != 0 {
		failed = true
	}
	d.health.SetIssue("state", "observation_replay", failed)
	d.health.SetDegraded("observation_intent_replay_failed", failed)
}

func (d *Daemon) Stop() {
	if d == nil {
		return
	}
	if d.cancel != nil {
		d.cancel()
	}
	if d.monitors != nil {
		d.monitors.Stop()
	}
	if d.exporters != nil {
		d.exporters.Stop()
	}
	d.wg.Wait()
	d.closeResources()
	klog.Flush()
}

func (d *Daemon) closeResources() {
	if d.lease != nil {
		_ = d.lease.Release()
		d.lease = nil
	}
	if d.logFile != nil {
		_ = d.logFile.Close()
		d.logFile = nil
	}
	if d.cancel != nil {
		d.cancel()
	}
}

func (d *Daemon) initLogging() error {
	if d.opts.LogfilePath == "" {
		return nil
	}
	file, err := utils.NewRotatingWriter(d.opts.LogfilePath, int64(d.opts.LogFileSize)*1024*1024, 5)
	if err != nil {
		return err
	}
	if err := configureKlogFileAndStderr(file); err != nil {
		_ = file.Close()
		return err
	}
	d.logFile = file
	return nil
}

// configureKlogFileAndStderr keeps klog's own severity routing instead of
// wrapping its output in a MultiWriter. one_output is essential because
// SetOutput points every severity sink at the same rotating file; without it,
// ERROR and WARNING records cascade into lower-severity sinks and duplicate.
func configureKlogFileAndStderr(file io.Writer) error {
	flags := flag.NewFlagSet("node-agent-klog", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	klog.InitFlags(flags)
	for name, value := range map[string]string{
		"alsologtostderr": "true",
		"one_output":      "true",
	} {
		if err := flags.Set(name, value); err != nil {
			return fmt.Errorf("configure klog %s=%s: %w", name, value, err)
		}
	}
	// The default true value bypasses SetOutput entirely. Disable only that
	// exclusive shortcut; alsologtostderr above provides the stderr copy.
	klog.LogToStderr(false)
	klog.SetOutput(file)
	return nil
}
