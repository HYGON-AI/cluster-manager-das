package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/util/retry"
)

// Running history and its delivery outbox live in the subscription status, not
// controller memory. A process restart cannot turn a pending first start into
// a restart notification. The workload UID prevents name reuse inheriting it.
type runningTransition struct {
	Sequence   int64  `json:"sequence"`
	Kind       string `json:"kind"`
	ObservedAt string `json:"observedAt"`
}

type runningClaim struct {
	Token     string `json:"token"`
	Sequence  int64  `json:"sequence"`
	ClaimedAt string `json:"claimedAt"`
}

type runningHistory struct {
	WorkloadUID       string              `json:"workloadUID"`
	ObservedPhase     string              `json:"observedPhase"`
	HasEverRunning    bool                `json:"hasEverRunning"`
	TransitionCount   int64               `json:"transitionCount"`
	DeliveredSequence int64               `json:"deliveredSequence"`
	FirstRunningAt    string              `json:"firstRunningAt,omitempty"`
	Pending           []runningTransition `json:"pending,omitempty"`
	Claim             *runningClaim       `json:"claim,omitempty"`
}

func readRunningHistory(sub *unstructured.Unstructured) (runningHistory, error) {
	var state runningHistory
	value, found, err := unstructured.NestedMap(sub.Object, "status", "runningHistory")
	if err != nil || !found {
		return state, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(data, &state)
	return state, err
}

func (c *controller) updateRunningHistory(ctx context.Context, sub *unstructured.Unstructured, change func(*runningHistory, *unstructured.Unstructured) (bool, error)) (*unstructured.Unstructured, error) {
	var result *unstructured.Unstructured
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := c.dynamic.Resource(subscriptionGVR).Get(ctx, sub.GetName(), metav1.GetOptions{})
		if err != nil {
			return err
		}
		if latest.GetUID() != sub.GetUID() {
			return fmt.Errorf("notification subscription UID changed")
		}
		state, err := readRunningHistory(latest)
		if err != nil {
			return err
		}
		changed, err := change(&state, latest)
		if err != nil {
			return err
		}
		if !changed {
			result = latest
			return nil
		}
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		var value map[string]interface{}
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		if err := unstructured.SetNestedMap(latest.Object, value, "status", "runningHistory"); err != nil {
			return err
		}
		result, err = c.dynamic.Resource(subscriptionGVR).UpdateStatus(ctx, latest, metav1.UpdateOptions{})
		return err
	})
	return result, err
}

func (c *controller) observeRunningHistory(ctx context.Context, sub, workload *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	uid := string(workload.GetUID())
	if uid == "" {
		return nil, fmt.Errorf("workload UID is required for running history")
	}
	phase := nestedString(workload, "status", "phase")
	return c.updateRunningHistory(ctx, sub, func(state *runningHistory, latest *unstructured.Unstructured) (bool, error) {
		before := *state
		if state.WorkloadUID == "" {
			// Preserve observed starts from the old controller during upgrade.
			// Pending/Creating alone is deliberately NOT proof of a previous run.
			previous := nestedString(latest, "status", "workloadPhase")
			lastDelivery := nestedString(latest, "status", "lastDelivery")
			seen := previous == "Running" || lastDelivery == "Running" || lastDelivery == "RunningRestarted"
			*state = runningHistory{WorkloadUID: uid, ObservedPhase: previous, HasEverRunning: seen}
			if seen {
				state.TransitionCount = 1
				state.DeliveredSequence = 1
			}
		} else if state.WorkloadUID != uid {
			*state = runningHistory{WorkloadUID: uid}
		}
		if phase == "Running" && state.ObservedPhase != "Running" {
			kind := "Running"
			if state.HasEverRunning {
				kind = "RunningRestarted"
			}
			state.TransitionCount++
			stamp := now()
			state.Pending = append(state.Pending, runningTransition{Sequence: state.TransitionCount, Kind: kind, ObservedAt: stamp})
			if !state.HasEverRunning {
				state.FirstRunningAt = stamp
			}
			state.HasEverRunning = true
		}
		state.ObservedPhase = phase
		return !reflect.DeepEqual(before, *state), nil
	})
}

func (c *controller) claimRunningTransition(ctx context.Context, sub *unstructured.Unstructured) (*unstructured.Unstructured, runningTransition, string, error) {
	var transition runningTransition
	var claimedToken string
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, transition, "", err
	}
	token := hex.EncodeToString(buf)
	latest, err := c.updateRunningHistory(ctx, sub, func(state *runningHistory, _ *unstructured.Unstructured) (bool, error) {
		claimedToken = "" // A failed CAS must never retain a provisional claim.
		if len(state.Pending) == 0 {
			return false, nil
		}
		if state.Claim != nil {
			at, err := time.Parse(time.RFC3339Nano, state.Claim.ClaimedAt)
			if err != nil {
				return false, fmt.Errorf("invalid running delivery lease: %w", err)
			}
			if time.Since(at) < eventClaimLease {
				return false, nil
			}
		}
		transition = state.Pending[0]
		if transition.Kind != "Running" && transition.Kind != "RunningRestarted" {
			return false, fmt.Errorf("invalid running transition kind")
		}
		state.Claim = &runningClaim{Token: token, Sequence: transition.Sequence, ClaimedAt: now()}
		claimedToken = token
		return true, nil
	})
	return latest, transition, claimedToken, err
}

func (c *controller) finishRunningTransition(ctx context.Context, sub *unstructured.Unstructured, transition runningTransition, token string, sent bool) error {
	_, err := c.updateRunningHistory(ctx, sub, func(state *runningHistory, latest *unstructured.Unstructured) (bool, error) {
		if state.Claim == nil || state.Claim.Token != token || state.Claim.Sequence != transition.Sequence {
			return false, fmt.Errorf("running notification claim changed")
		}
		if len(state.Pending) == 0 || state.Pending[0].Sequence != transition.Sequence {
			return false, fmt.Errorf("running outbox changed")
		}
		state.Claim = nil
		if sent {
			state.Pending = state.Pending[1:]
			state.DeliveredSequence = transition.Sequence
			_ = unstructured.SetNestedField(latest.Object, transition.Kind, "status", "lastDelivery")
			_ = unstructured.SetNestedField(latest.Object, now(), "status", "lastDeliveryAt")
		}
		return true, nil
	})
	return err
}

func (c *controller) deliverRunningTransitions(ctx context.Context, sub, workload *unstructured.Unstructured) error {
	for {
		latest, transition, token, err := c.claimRunningTransition(ctx, sub)
		if err != nil || token == "" {
			return err
		}
		if transition.Kind == "RunningRestarted" {
			c.flushCommittedEvents(ctx, latest, workload)
		}
		message := runningStartMessage(workload.GetName(), transition.Kind == "RunningRestarted")
		if err := c.deliver(ctx, latest, message); err != nil {
			if releaseErr := c.finishRunningTransition(ctx, latest, transition, token, false); releaseErr != nil {
				return releaseErr
			}
			return c.recordDeliveryFailure(ctx, latest, err, transition.Kind+" 通知发送失败: "+err.Error())
		}
		if err := c.finishRunningTransition(ctx, latest, transition, token, true); err != nil {
			return err
		}
	}
}
