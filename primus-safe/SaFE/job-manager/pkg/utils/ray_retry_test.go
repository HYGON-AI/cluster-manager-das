/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package utils

import (
	"context"
	"encoding/json"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func budgetFixture(t *testing.T, n int) (context.Context, client.Client, *v1.Workload) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	w := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Name: "w"}, Spec: v1.WorkloadSpec{MaxRetry: n}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(w).Build()
	if err := c.Get(context.Background(), client.ObjectKey{Name: "w"}, w); err != nil {
		t.Fatal(err)
	}
	return context.Background(), c, w
}
func budgetObject(uid string, failed int64) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"failed": failed}}}
	o.SetUID(types.UID(uid))
	return o
}
func setBudgetDispatch(t *testing.T, ctx context.Context, c client.Client, w *v1.Workload, count string) {
	t.Helper()
	base := w.DeepCopy()
	w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: count}
	if err := c.Patch(ctx, w, client.MergeFrom(base)); err != nil {
		t.Fatal(err)
	}
}
func TestRaySharedBudget(t *testing.T) {
	ctx, c, w := budgetFixture(t, 3)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(PrepareRayRetryDispatch(ctx, c, w))
	must(PrepareRayRetryDispatch(ctx, c, w))
	limit, err := RayNativeRetryLimit(w)
	must(err)
	if limit != 3 {
		t.Fatal(limit)
	}
	setBudgetDispatch(t, ctx, c, w, "1")
	old := budgetObject("old", 1)
	must(ObserveRayRetryBudget(ctx, c, w, old, 1))
	must(ObserveRayRetryBudget(ctx, c, w, old, 1))
	must(AuthorizeRayFallback(ctx, c, w, old, 1))
	// A retry cannot be allocated until the old native controller has stopped.
	if PrepareRayRetryDispatch(ctx, c, w) == nil {
		t.Fatal("unsettled UID was allowed to restart")
	}
	s, _ := ReadRayRetryBudget(w)
	s.Attempts[0].Closed = true
	must(StoreRayRetryBudget(ctx, c, w, s))
	must(PrepareRayRetryDispatch(ctx, c, w))
	limit, err = RayNativeRetryLimit(w)
	must(err)
	if limit != 1 {
		t.Fatalf("expected remaining native budget1, got%d", limit)
	}
	// Reload simulates controller restart: one native + one SaFE has used two.
	fresh := &v1.Workload{}
	must(c.Get(ctx, client.ObjectKey{Name: w.Name}, fresh))
	setBudgetDispatch(t, ctx, c, fresh, "2")
	must(ObserveRayRetryBudget(ctx, c, fresh, budgetObject("new", 2), 2))
	s, _ = ReadRayRetryBudget(fresh)
	n, f := s.Used()
	if n != 2 || f != 1 || s.Remaining() != 0 {
		t.Fatalf("budget %+v native%d fallback%d", s, n, f)
	}
	must(ObserveRayRetryBudget(ctx, c, fresh, budgetObject("old", 99), 1))
	must(AuthorizeRayFallback(ctx, c, fresh, budgetObject("new", 2), 2))
	if RayFallbackAllowed(fresh) {
		t.Fatal("terminal native failure refilled budget")
	}
	// Last terminal failure (2) is capped to the one native retry, not charged twice.
	s2, _ := ReadRayRetryBudget(fresh)
	if s2.Attempts[1].NativeRetries != 1 {
		t.Fatal(s2)
	}
}
func TestRayBudgetBoundariesAndConflicts(t *testing.T) {
	for _, n := range []int{0, 1, 3} {
		ctx, c, w := budgetFixture(t, n)
		if err := PrepareRayRetryDispatch(ctx, c, w); err != nil {
			t.Fatal(err)
		}
		limit, _ := RayNativeRetryLimit(w)
		if limit != n {
			t.Fatal(limit)
		}
		// Persist the real dispatch label, as the dispatcher does after Create.
		base := w.DeepCopy()
		w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "1"}
		if err := c.Patch(ctx, w, client.MergeFrom(base)); err != nil {
			t.Fatal(err)
		}
		stale := w.DeepCopy()
		if err := ObserveRayRetryBudget(ctx, c, w, budgetObject("uid", int64(n+1)), 1); err != nil {
			t.Fatal(err)
		}
		s, _ := ReadRayRetryBudget(w)
		used, _ := s.Used()
		if used != n || s.Remaining() != 0 {
			t.Fatal(s)
		}
		if err := ObserveRayRetryBudget(ctx, c, stale, budgetObject("uid", 0), 1); err == nil {
			t.Fatal("stale optimistic write succeeded")
		}
	}
	ctx, c, w := budgetFixture(t, 3)
	w.Annotations = map[string]string{RayRetryAnnotation: "{broken"}
	if PrepareRayRetryDispatch(ctx, c, w) == nil {
		t.Fatal("corrupt ledger reset")
	}
	w.Annotations = nil
	w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "2"}
	if PrepareRayRetryDispatch(ctx, c, w) == nil {
		t.Fatal("lost legacy history reset")
	}
}
func TestRayNativeAdvanceDuringFallback(t *testing.T) {
	ctx, c, w := budgetFixture(t, 3)
	if err := PrepareRayRetryDispatch(ctx, c, w); err != nil {
		t.Fatal(err)
	}
	setBudgetDispatch(t, ctx, c, w, "1")
	obj := budgetObject("uid", 1)
	for _, f := range []func() error{func() error { return ObserveRayRetryBudget(ctx, c, w, obj, 1) }, func() error { return AuthorizeRayFallback(ctx, c, w, obj, 1) }} {
		if err := f(); err != nil {
			t.Fatal(err)
		}
	}
	// KubeRay advances after the watchdog decision. Finalization must settle it.
	obj.Object["status"].(map[string]any)["failed"] = int64(3)
	if err := ObserveRayRetryBudget(ctx, c, w, obj, 1); err != nil {
		t.Fatal(err)
	}
	s, _ := ReadRayRetryBudget(w)
	s.Attempts[0].Closed = true
	if err := StoreRayRetryBudget(ctx, c, w, s); err != nil {
		t.Fatal(err)
	}
	if PrepareRayRetryDispatch(ctx, c, w) == nil {
		t.Fatal("late native retries overspent budget")
	}
}
func TestRayBudgetUIDAndValidation(t *testing.T) {
	ctx, c, w := budgetFixture(t, 3)
	_ = PrepareRayRetryDispatch(ctx, c, w)
	w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "1"}
	if err := ObserveRayRetryBudget(ctx, c, w, budgetObject("uid", 0), 1); err != nil {
		t.Fatal(err)
	}
	if ObserveRayRetryBudget(ctx, c, w, budgetObject("other", 1), 1) == nil {
		t.Fatal("foreign UID accepted")
	}
	s, _ := ReadRayRetryBudget(w)
	s.Attempts[0].NativeRetries = -1
	b, _ := json.Marshal(s)
	w.Annotations[RayRetryAnnotation] = string(b)
	if _, err := ReadRayRetryBudget(w); err == nil {
		t.Fatal("negative counters accepted")
	}
}

func TestAnalysisRecoveryUsesSharedBudgetOnce(t *testing.T) {
	ctx, c, w := budgetFixture(t, 3)
	if err := PrepareRayRetryDispatch(ctx, c, w); err != nil {
		t.Fatal(err)
	}
	setBudgetDispatch(t, ctx, c, w, "1")
	obj := budgetObject("uid", 1) // one native restart already consumed
	if err := ObserveRayRetryBudget(ctx, c, w, obj, 1); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if err := AuthorizeRayFallback(ctx, c, w, obj, 1); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := ReadRayRetryBudget(w)
	s.Attempts[0].Closed = true
	if err := StoreRayRetryBudget(ctx, c, w, s); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := PrepareRayRetryDispatch(ctx, c, w); err != nil {
			t.Fatal(err)
		}
	}
	s, _ = ReadRayRetryBudget(w)
	n, f := s.Used()
	if n != 1 || f != 1 || s.Remaining() != 1 || len(s.Attempts) != 2 || s.Attempts[1].NativeLimit != 1 {
		t.Fatalf("duplicate faults changed budget: %+v", s)
	}
}
