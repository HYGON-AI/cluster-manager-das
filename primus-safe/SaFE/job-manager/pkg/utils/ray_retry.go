/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const RayRetryAnnotation = "primus-safe.hygon.com/ray-retry-budget"
const RayRetryFinalizer = "primus-safe.hygon.com/ray-retry-budget"
const RayRecoveryStalled = "RayJobNativeRecoveryStalled: "
const RayAnalysisFailure = "RayJobTrainingAnalysisFault: "
const RaySuccessReviewAnnotation = "analysis.primus-safe.io/success-review"

func IsRayRecoveryFailure(message string) bool {
	return strings.HasPrefix(message, RayRecoveryStalled) || strings.HasPrefix(message, RayAnalysisFailure)
}

// Each dispatch owns one immutable native allocation. Native failures reserve
// the retry KubeRay selected, capped at that allocation: the last, terminal
// failure does not count as another restart. Reservations never decrease.
// A deletion finalizer settles the last counter before another UID is allowed.
type RayRetryAttempt struct {
	Dispatch      int    `json:"dispatch"`
	UID           string `json:"uid,omitempty"`
	NativeLimit   int    `json:"nativeLimit"`
	NativeRetries int    `json:"nativeRetries"`
	Fallback      bool   `json:"fallback,omitempty"`
	Closed        bool   `json:"closed,omitempty"`
}
type RayRetryBudget struct {
	Version  int               `json:"version"`
	Limit    int               `json:"limit"`
	Attempts []RayRetryAttempt `json:"attempts"`
}

func (s *RayRetryBudget) Used() (native, fallback int) {
	for i, a := range s.Attempts {
		native += a.NativeRetries
		if i > 0 {
			fallback++
		}
	}
	return
}
func (s *RayRetryBudget) Remaining() int {
	n, f := s.Used()
	return max(0, s.Limit-n-f)
}
func ReadRayRetryBudget(w *v1.Workload) (*RayRetryBudget, error) {
	raw := w.Annotations[RayRetryAnnotation]
	if raw == "" {
		return nil, nil
	}
	var s RayRetryBudget
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, fmt.Errorf("invalid Ray retry ledger: %w", err)
	}
	if s.Version != 1 || s.Limit < 0 || len(s.Attempts) == 0 {
		return nil, fmt.Errorf("invalid Ray retry ledger header")
	}
	for i, a := range s.Attempts {
		if a.Dispatch != i+1 || a.NativeLimit < 0 || a.NativeRetries < 0 || a.NativeRetries > a.NativeLimit {
			return nil, fmt.Errorf("invalid Ray retry attempt %d", i+1)
		}
		if i > 0 && (!s.Attempts[i-1].Closed || !s.Attempts[i-1].Fallback) {
			return nil, fmt.Errorf("unsettled Ray retry history")
		}
	}
	return &s, nil
}
func StoreRayRetryBudget(ctx context.Context, cli client.Client, w *v1.Workload, s *RayRetryBudget) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if w.Annotations[RayRetryAnnotation] == string(b) {
		return nil
	}
	before := w.DeepCopy()
	if w.Annotations == nil {
		w.Annotations = map[string]string{}
	}
	w.Annotations[RayRetryAnnotation] = string(b)
	// Conflicts requeue with fresh state; never reset or overwrite another writer.
	return cli.Patch(ctx, w, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}
func PrepareRayRetryDispatch(ctx context.Context, cli client.Client, w *v1.Workload) error {
	s, err := ReadRayRetryBudget(w)
	if err != nil {
		return err
	}
	target := v1.GetWorkloadDispatchCnt(w) + 1
	if s == nil {
		if target != 1 {
			return fmt.Errorf("Ray retry history unavailable; refusing to refill budget")
		}
		if w.Spec.MaxRetry < 0 {
			return fmt.Errorf("negative Ray retry budget")
		}
		s = &RayRetryBudget{Version: 1, Limit: w.Spec.MaxRetry}
	}
	if s.Limit != w.Spec.MaxRetry {
		return fmt.Errorf("Ray maxRetry cannot change after first dispatch")
	}
	if len(s.Attempts) == target {
		return nil
	} // API retry after allocation or Create.
	if len(s.Attempts) != target-1 {
		return fmt.Errorf("Ray retry dispatch history mismatch")
	}
	allocation := s.Limit
	if target > 1 {
		prev := s.Attempts[len(s.Attempts)-1]
		if !prev.Closed || !prev.Fallback || s.Remaining() <= 0 {
			return fmt.Errorf("Ray retry budget exhausted or previous UID not settled")
		}
		allocation = s.Remaining() - 1 // this SaFE restart also consumes one credit
	}
	s.Attempts = append(s.Attempts, RayRetryAttempt{Dispatch: target, NativeLimit: allocation})
	return StoreRayRetryBudget(ctx, cli, w, s)
}
func RayNativeRetryLimit(w *v1.Workload) (int, error) {
	s, err := ReadRayRetryBudget(w)
	if err != nil {
		return 0, err
	}
	if s == nil {
		if v1.GetWorkloadDispatchCnt(w) > 0 {
			return 0, fmt.Errorf("Ray retry history unavailable")
		}
		return max(0, w.Spec.MaxRetry), nil
	}
	target := v1.GetWorkloadDispatchCnt(w) + 1
	if len(s.Attempts) != target {
		return 0, fmt.Errorf("Ray retry allocation missing")
	}
	return s.Attempts[target-1].NativeLimit, nil
}
func ObserveRayRetryBudget(ctx context.Context, cli client.Client, w *v1.Workload, obj *unstructured.Unstructured, dispatch int) error {
	s, err := ReadRayRetryBudget(w)
	if err != nil {
		return err
	}
	if s == nil {
		return nil
	} // legacy objects are never granted an outer retry
	if dispatch != len(s.Attempts) {
		return nil
	} // delayed events from an older dispatch
	a := &s.Attempts[len(s.Attempts)-1]
	if a.Closed {
		return nil
	}
	uid := string(obj.GetUID())
	if uid == "" {
		return fmt.Errorf("RayJob UID missing")
	}
	if a.UID != "" && a.UID != uid {
		return fmt.Errorf("RayJob UID does not match retry ledger")
	}
	a.UID = uid
	failed, _, err := unstructured.NestedInt64(obj.Object, "status", "failed")
	if err != nil || failed < 0 {
		return fmt.Errorf("invalid Ray native failure counter")
	}
	// FAILED/Running precedes the counter update: do not consume twice there.
	if failed > int64(a.NativeRetries) {
		a.NativeRetries = int(min(failed, int64(a.NativeLimit)))
	}
	return StoreRayRetryBudget(ctx, cli, w, s)
}
func AuthorizeRayFallback(ctx context.Context, cli client.Client, w *v1.Workload, obj *unstructured.Unstructured, dispatch int) error {
	s, err := ReadRayRetryBudget(w)
	if err != nil {
		return err
	}
	if s == nil || dispatch != len(s.Attempts) {
		return nil
	}
	a := &s.Attempts[len(s.Attempts)-1]
	if a.UID != string(obj.GetUID()) || a.Closed || s.Remaining() <= 0 {
		return nil
	}
	a.Fallback = true
	return StoreRayRetryBudget(ctx, cli, w, s)
}
func RayFallbackAllowed(w *v1.Workload) bool {
	s, err := ReadRayRetryBudget(w)
	if err != nil || s == nil || len(s.Attempts) != v1.GetWorkloadDispatchCnt(w) || s.Remaining() <= 0 {
		return false
	}
	return s.Attempts[len(s.Attempts)-1].Fallback
}

// RayHasStalledCondition also accepts analyzer-confirmed false success.
// Both causes share the same durable fallback authorization and budget.
func RayHasStalledCondition(w *v1.Workload) bool {
	reason := commonworkload.GenerateDispatchReason(v1.GetWorkloadDispatchCnt(w))
	for _, c := range w.Status.Conditions {
		if c.Type == string(v1.K8sFailed) && c.Reason == reason && IsRayRecoveryFailure(c.Message) {
			return true
		}
	}
	return false
}
func RayRetrySummary(w *v1.Workload) string {
	s, err := ReadRayRetryBudget(w)
	if err != nil || s == nil {
		return "Ray retry budget unavailable"
	}
	n, f := s.Used()
	return fmt.Sprintf("Ray retries: total=%d/%d, native=%d, SaFE=%d, remaining=%d", n+f, s.Limit, n, f, s.Remaining())
}
