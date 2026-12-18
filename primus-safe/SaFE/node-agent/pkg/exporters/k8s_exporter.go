// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package exporters

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/health"
	statepkg "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/state"
	internaltimezone "github.com/HYGON-AI-DAS/SAFE/node-agent/internal/timezone"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/internal/webhook"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/node"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/types"
	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/utils"
)

type K8sExporter struct {
	node           *node.Node
	mode           string
	lockToken      string
	wal            *statepkg.WAL
	store          *statepkg.Store
	outbox         *webhook.Outbox
	webhookEnabled bool
	generation     *types.GenerationBarrier
	health         *health.Registry
	promote        func(*types.MonitorMessage)
	mu             sync.Mutex
}

var errNotificationDeferred = errors.New("webhook notification durability deferred")

func NewK8sExporter(n *node.Node, mode, lockToken string, wal *statepkg.WAL, store *statepkg.Store,
	outbox *webhook.Outbox, webhookEnabled bool, generation *types.GenerationBarrier, registry *health.Registry) *K8sExporter {
	return &K8sExporter{
		node: n, mode: mode, lockToken: lockToken, wal: wal, store: store, outbox: outbox,
		webhookEnabled: webhookEnabled, generation: generation, health: registry,
	}
}

func (e *K8sExporter) Name() string { return "k8sExporter" }

// SetObservationPromoter schedules a successor only after its current intent
// has been durably acknowledged. It is configured before exporter startup.
func (e *K8sExporter) SetObservationPromoter(promote func(*types.MonitorMessage)) {
	e.promote = promote
}

func (e *K8sExporter) Handle(message *types.MonitorMessage) (resultErr error) {
	if e == nil || e.node == nil || e.node.GetK8sNode() == nil {
		return fmt.Errorf("the node being monitored is empty")
	}
	if message == nil || (message.StatusCode != types.StatusOK && message.StatusCode != types.StatusError) {
		return nil
	}
	defer func() {
		notificationDeferred := errors.Is(resultErr, errNotificationDeferred)
		if resultErr != nil && !notificationDeferred {
			return
		}
		if message.IntentID != "" {
			promoted, err := e.store.ClearObservationIntent(message.ID, message.IntentID)
			if err != nil {
				if e.health != nil {
					e.health.SetIssue("state", "intent_ack_"+message.ID, true)
					e.health.SetDegraded("observation_intent_ack_failed", true)
				}
				resultErr = fmt.Errorf("acknowledge durable observation intent: %w", err)
				return
			} else if e.health != nil {
				e.health.SetIssue("state", "intent_ack_"+message.ID, false)
				e.health.SetDegraded("observation_intent_ack_failed", false)
			}
			if promoted != nil && e.promote != nil {
				e.promote(promoted)
			}
		}
		// Core Kubernetes state is already committed and the notification remains
		// in the WAL. Do not rate-limit-requeue this now-stale observation after a
		// successor is promoted; periodic WAL replay owns the deferred enqueue.
		if notificationDeferred {
			resultErr = nil
		}
	}()
	e.mu.Lock()
	defer e.mu.Unlock()
	release, current := e.generation.Acquire(message.Generation)
	if !current {
		if e.health != nil {
			e.health.Inc("stale_generation_results")
		}
		return nil
	}
	defer release()
	desiredFault := message.StatusCode == types.StatusError
	taintMutationRequired := e.mode == types.DeploymentModeStandalone && (message.Action == "taint" || !desiredFault)
	transition := statepkg.NewTransition(e.node.GetK8sNode().Name, message.ID, message.Generation, e.lockToken,
		desiredFault, taintMutationRequired, false,
		limit(message.Value, types.ConditionMessageMaxBytes), message.TransitionTime)
	transition.PolicyAction = message.Action
	transition.Resolved = false
	// Persist intent before the first Kubernetes request. A transient API error
	// can therefore be replayed; authoritative fence revocation below marks the
	// intent terminal instead of requeueing stale work.
	transition, err := e.wal.BeginOrResumeLegacy2048JSONMessage(transition)
	if e.health != nil {
		e.health.SetIssue("state", "wal", err != nil)
	}
	if err != nil {
		return fmt.Errorf("persist prepared transition: %w", err)
	}
	if statepkg.Terminal(transition) {
		if transition.Phase != statepkg.PhaseDiscarded {
			e.persistActive(transition)
		}
		return e.wal.Compact()
	}
	if err := e.node.ValidateFence(context.Background()); err != nil {
		if node.IsFenceDenied(err) {
			if e.health != nil {
				e.health.Inc("fence_denied_results")
			}
			return e.discard(transition)
		}
		return err
	}
	if err := e.convergeEarlier(transition); err != nil && !errors.Is(err, errNotificationDeferred) {
		return err
	}
	if transition.Resolved {
		return e.converge(transition)
	}
	transition, noChange, err := e.resolveTransition(transition)
	if err != nil {
		return err
	}
	if noChange {
		return e.discard(transition)
	}
	if err := e.appendWAL(transition); err != nil {
		return fmt.Errorf("persist resolved transition: %w", err)
	}
	return e.converge(transition)
}

// ReconcileCurrent repairs standalone taint drift at startup without emitting
// a health transition notification. Foreign taints are never considered.
func (e *K8sExporter) ReconcileCurrent(policies map[string]string, generation string) error {
	if e.mode != types.DeploymentModeStandalone {
		return nil
	}
	release, current := e.generation.Acquire(generation)
	if !current {
		return fmt.Errorf("startup reconciliation generation %q is stale", generation)
	}
	defer release()
	if err := e.node.ValidateFence(context.Background()); err != nil {
		return err
	}
	ids := make([]string, 0, len(policies))
	for id := range policies {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		action := policies[id]
		condition, err := e.node.GetOwnCondition(id)
		if err != nil {
			return err
		}
		active := condition != nil && condition.Status == corev1.ConditionTrue
		if condition != nil && !active {
			transition := statepkg.NewTransition(e.node.GetK8sNode().Name, id, generation, e.lockToken,
				false, false, false, "", internaltimezone.Now())
			if err := e.appendWAL(transition); err != nil {
				return err
			}
			if err := e.converge(transition); err != nil {
				return err
			}
			condition = nil
		}
		ownTaint, err := e.node.HasOwnTaint(id)
		if err != nil {
			return err
		}
		desiredTaint := e.mode == types.DeploymentModeStandalone && action == "taint" && active
		if ownTaint == desiredTaint {
			continue
		}
		if ownTaint && !desiredTaint {
			// A missing Condition is not proof of health, and configuration edits
			// never recover an established hard-fault taint. Preserve it until an
			// explicit exit 0 or confirmed cleanup command.
			klog.ErrorS(nil, "owned taint has no matching active taint policy; preserving fail-closed state", "monitor", id)
			if e.health != nil {
				e.health.SetDegraded("orphan_owned_taint", true)
			}
			continue
		}
		message := ""
		transitionTime := internaltimezone.Now()
		if condition != nil {
			message = condition.Message
			transitionTime = condition.LastTransitionTime.Time
		}
		transition := statepkg.NewTransition(e.node.GetK8sNode().Name, id, generation, e.lockToken,
			active, true, false, message, transitionTime)
		if err := e.appendWAL(transition); err != nil {
			return err
		}
		if err := e.convergePersisted(transition); err != nil {
			return err
		}
	}
	return nil
}

func (e *K8sExporter) Replay() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	transitions, err := e.wal.Incomplete()
	if err != nil {
		return err
	}
	for _, transition := range transitions {
		if transition.LockToken != e.lockToken {
			return fmt.Errorf("WAL transition %s belongs to a different fence/config generation", transition.TransitionID)
		}
		if transition.Node != e.node.GetK8sNode().Name {
			return fmt.Errorf("WAL transition %s belongs to node %q, not this node", transition.TransitionID, transition.Node)
		}
		release, current := e.generation.Acquire(transition.Generation)
		if !current {
			return fmt.Errorf("WAL transition %s belongs to a different fence/config generation", transition.TransitionID)
		}
		if err := e.node.ValidateFence(context.Background()); err != nil {
			release()
			return err
		}
		if err := e.convergePersisted(transition); err != nil {
			release()
			if errors.Is(err, errNotificationDeferred) {
				if e.health != nil {
					e.health.SetDegraded("notification_durability_lost", true)
				}
				continue
			}
			return err
		}
		release()
	}
	return nil
}

// EnsureGenerationDrained is called under the generation write barrier before
// hot activation. A prepared old transition must converge first; silently
// changing its generation would lose the durable recovery contract.
func (e *K8sExporter) EnsureGenerationDrained(generation string) error {
	transitions, err := e.wal.Incomplete()
	if err != nil {
		return err
	}
	for _, transition := range transitions {
		if transition.Generation == generation {
			return fmt.Errorf("transition %s is still at phase %s", transition.TransitionID, transition.Phase)
		}
	}
	observations, err := e.store.LoadObservationIntents()
	if err != nil {
		return err
	}
	for _, observation := range observations {
		if observation.Generation == generation {
			return fmt.Errorf("monitor %s still has pending observation intent %s", observation.ID, observation.IntentID)
		}
	}
	return nil
}

func (e *K8sExporter) converge(transition statepkg.Transition) error {
	if !transition.Resolved {
		return fmt.Errorf("refusing to mutate from unresolved transition %s", transition.TransitionID)
	}
	var err error
	if transition.TaintRemovalOnly {
		if _, err = e.node.EnsureTaint(transition.MonitorID, false); err != nil {
			return err
		}
		if transition.Phase == statepkg.PhasePrepared {
			if transition, err = e.wal.Advance(transition, statepkg.PhaseTaintRemoved); err != nil {
				return err
			}
		}
		if transition.Phase != statepkg.PhaseCommitted && transition.Phase != statepkg.PhaseNotificationAcked {
			if transition, err = e.wal.Advance(transition, statepkg.PhaseCommitted); err != nil {
				return err
			}
		}
		e.persistActive(transition)
		return e.wal.Compact()
	}
	if transition.DesiredFault {
		if _, err = e.node.EnsureCondition(transition.MonitorID, transition.Message, transition.TransitionTime); err != nil {
			return err
		}
		if transition.Phase == statepkg.PhasePrepared {
			if transition, err = e.wal.Advance(transition, statepkg.PhaseConditionApplied); err != nil {
				return err
			}
		}
		if transition.TaintRequired {
			if _, err = e.node.EnsureTaint(transition.MonitorID, true); err != nil {
				return err
			}
			if transition.Phase == statepkg.PhaseConditionApplied {
				if transition, err = e.wal.Advance(transition, statepkg.PhaseTaintApplied); err != nil {
					return err
				}
			}
		}
	} else {
		if transition.TaintRequired {
			if _, err = e.node.EnsureTaint(transition.MonitorID, false); err != nil {
				return err
			}
			if transition.Phase == statepkg.PhasePrepared {
				if transition, err = e.wal.Advance(transition, statepkg.PhaseTaintRemoved); err != nil {
					return err
				}
			}
		}
		if _, err = e.node.RemoveCondition(transition.MonitorID); err != nil {
			return err
		}
		if transition.Phase == statepkg.PhasePrepared || transition.Phase == statepkg.PhaseTaintRemoved {
			if transition, err = e.wal.Advance(transition, statepkg.PhaseConditionRemoved); err != nil {
				return err
			}
		}
	}
	if transition.Phase != statepkg.PhaseCommitted && transition.Phase != statepkg.PhaseNotificationAcked {
		if transition, err = e.wal.Advance(transition, statepkg.PhaseCommitted); err != nil {
			return err
		}
	}
	e.persistActive(transition)
	if transition.NotificationRequired {
		blocked, err := e.hasEarlierNotificationIntent(transition)
		if err != nil {
			return err
		}
		if blocked {
			return errNotificationDeferred
		}
		if e.outbox == nil {
			return fmt.Errorf("notification required but durable outbox is unavailable")
		}
		eventType := "fault"
		if !transition.DesiredFault {
			eventType = "recovery"
		}
		event := webhook.NewEvent(transition.TransitionID, eventType, transition.Node, transition.MonitorID,
			types.ConditionType(transition.MonitorID), types.ConditionReason, transition.Message,
			transition.PolicyAction, transition.TransitionTime)
		err = e.outbox.Enqueue(event)
		if err != nil && !errors.Is(err, webhook.ErrQueuedPending) {
			if e.health != nil {
				e.health.SetDegraded("notification_durability_lost", true)
			}
			// Node state is already committed. Preserve the WAL intent for replay;
			// never roll back, but stop later alerts from overtaking this event.
			klog.ErrorS(err, "failed to durably enqueue webhook notification", "transition", transition.TransitionID)
			return fmt.Errorf("%w: webhook intent remains in core WAL: %v", errNotificationDeferred, err)
		}
		if errors.Is(err, webhook.ErrQueuedPending) && e.health != nil {
			e.health.Inc("webhook_outbox_overflow")
			e.health.SetDegraded("webhook_outbox_overflow", true)
		}
		if transition, err = e.wal.Advance(transition, statepkg.PhaseNotificationAcked); err != nil {
			return err
		}
	}
	if err := e.wal.Compact(); err != nil {
		klog.ErrorS(err, "failed to compact state transition WAL")
	}
	return nil
}

func (e *K8sExporter) resolveTransition(transition statepkg.Transition) (statepkg.Transition, bool, error) {
	condition, err := e.node.GetOwnCondition(transition.MonitorID)
	if err != nil {
		return transition, false, err
	}
	conditionPresent := condition != nil
	active := conditionPresent && condition.Status == corev1.ConditionTrue
	conditionMatched := (transition.DesiredFault && active) || (!transition.DesiredFault && !conditionPresent)
	ownTaint := false
	if e.mode == types.DeploymentModeStandalone {
		ownTaint, err = e.node.HasOwnTaint(transition.MonitorID)
		if err != nil {
			return transition, false, err
		}
	}
	expectedTaint := transition.DesiredFault && transition.TaintRequired
	noChange := conditionMatched && (e.mode == types.DeploymentModeIntegrated || ownTaint == expectedTaint)
	transition.NotificationRequired = e.mode == types.DeploymentModeStandalone && e.webhookEnabled && active != transition.DesiredFault
	transition.Resolved = true
	return transition, noChange, nil
}

func (e *K8sExporter) convergePersisted(transition statepkg.Transition) error {
	if !transition.Resolved {
		resolved, noChange, err := e.resolveTransition(transition)
		if err != nil {
			return err
		}
		transition = resolved
		if noChange {
			return e.discard(transition)
		}
		if err := e.appendWAL(transition); err != nil {
			return err
		}
	}
	return e.converge(transition)
}

func (e *K8sExporter) hasEarlierNotificationIntent(current statepkg.Transition) (bool, error) {
	transitions, err := e.wal.Incomplete()
	if err != nil {
		return false, err
	}
	for _, transition := range transitions {
		if transition.TransitionID == current.TransitionID || !transition.NotificationRequired {
			continue
		}
		if transition.TransitionTime.Before(current.TransitionTime) ||
			(transition.TransitionTime.Equal(current.TransitionTime) && transition.TransitionID < current.TransitionID) {
			return true, nil
		}
	}
	return false, nil
}

func (e *K8sExporter) appendWAL(transition statepkg.Transition) error {
	err := e.wal.Append(transition)
	if e.health != nil {
		e.health.SetIssue("state", "wal", err != nil)
	}
	return err
}

func (e *K8sExporter) discard(transition statepkg.Transition) error {
	if _, err := e.wal.Advance(transition, statepkg.PhaseDiscarded); err != nil {
		if e.health != nil {
			e.health.SetIssue("state", "wal", true)
		}
		return err
	}
	return e.wal.Compact()
}

func (e *K8sExporter) convergeEarlier(current statepkg.Transition) error {
	transitions, err := e.wal.Incomplete()
	if err != nil {
		return err
	}
	for _, transition := range transitions {
		if transition.TransitionID == current.TransitionID {
			continue
		}
		if transition.LockToken != e.lockToken || transition.Generation != current.Generation {
			return fmt.Errorf("earlier WAL transition %s has incompatible generation/fence", transition.TransitionID)
		}
		if transition.TransitionTime.After(current.TransitionTime) {
			continue
		}
		if err := e.convergePersisted(transition); err != nil {
			return err
		}
	}
	return nil
}

func (e *K8sExporter) persistActive(transition statepkg.Transition) {
	if _, err := e.store.CommitActive(transition.MonitorID, transition.Generation, transition.LockToken, transition.DesiredFault); err != nil {
		if e.health != nil {
			e.health.SetDegraded("fsm_persist_failed", true)
			e.health.SetIssue("state", "fsm_"+transition.MonitorID, true)
		}
	} else if e.health != nil {
		e.health.SetDegraded("fsm_persist_failed", false)
		e.health.SetIssue("state", "fsm_"+transition.MonitorID, false)
	}
}

func limit(value string, max int) string {
	return utils.RedactTextLimit(value, max)
}
