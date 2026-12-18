// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package exporters

import (
	"context"
	"sync"

	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
)

const maxRetries = 8

type Exporter interface {
	Handle(*types.MonitorMessage) error
	Name() string
}

type ExporterManager struct {
	ctx       context.Context
	cancel    context.CancelFunc
	queue     *types.MonitorQueue
	exporters []Exporter
	wg        sync.WaitGroup
	mu        sync.RWMutex
	exited    bool
}

func NewExporterManager(parent context.Context, queue *types.MonitorQueue, exporters ...Exporter) *ExporterManager {
	ctx, cancel := context.WithCancel(parent)
	return &ExporterManager{ctx: ctx, cancel: cancel, queue: queue, exporters: exporters, exited: true}
}

func (m *ExporterManager) Register(exporter Exporter) { m.exporters = append(m.exporters, exporter) }

func (m *ExporterManager) Start() {
	m.mu.Lock()
	if !m.exited {
		m.mu.Unlock()
		return
	}
	m.exited = false
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		for {
			select {
			case <-m.ctx.Done():
				return
			default:
				if m.Dispatch() {
					return
				}
			}
		}
	}()
}

func (m *ExporterManager) Stop() {
	if m == nil {
		return
	}
	m.cancel()
	if m.queue != nil {
		(*m.queue).ShutDownWithDrain()
	}
	m.wg.Wait()
	m.mu.Lock()
	m.exited = true
	m.mu.Unlock()
}

func (m *ExporterManager) IsExited() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.exited
}

func (m *ExporterManager) Dispatch() bool {
	message, shutdown := (*m.queue).Get()
	if shutdown {
		return true
	}
	defer (*m.queue).Done(message)
	if (*m.queue).NumRequeues(message) > maxRetries {
		klog.ErrorS(nil, "monitor result exceeded max retries; durable WAL remains for replay", "monitor", message.ID)
		(*m.queue).Forget(message)
		return false
	}
	for _, exporter := range m.exporters {
		if err := exporter.Handle(message); err != nil {
			klog.ErrorS(err, "failed to export monitor result", "exporter", exporter.Name(), "monitor", message.ID)
			(*m.queue).AddRateLimited(message)
			return false
		}
	}
	(*m.queue).Forget(message)
	return false
}

func NewQueue() types.MonitorQueue {
	return workqueue.NewTypedRateLimitingQueueWithConfig(
		workqueue.DefaultTypedControllerRateLimiter[*types.MonitorMessage](),
		workqueue.TypedRateLimitingQueueConfig[*types.MonitorMessage]{Name: "node-agent"},
	)
}
