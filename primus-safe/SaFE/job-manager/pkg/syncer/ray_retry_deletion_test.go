/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */
package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/k8sclient"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestRayDeletionSettlesBeforeReleasingUID(t *testing.T) {
	for _, tc := range []string{"native-finalizer", "owned-cluster", "owned-submitter", "active-pod", "settled", "late-exhaustion", "foreign-uid", "orphan"} {
		t.Run(tc, func(t *testing.T) {
			ctx := context.Background()
			w := jobutils.TestRayWorkloadData.DeepCopy()
			w.Name = "w"
			w.ResourceVersion = ""
			w.Labels = map[string]string{v1.WorkloadDispatchCntLabel: "1"}
			w.Status.Phase = v1.WorkloadRunning
			ledger := &jobutils.RayRetryBudget{Version: 1, Limit: 3, Attempts: []jobutils.RayRetryAttempt{{Dispatch: 1, UID: "uid", NativeLimit: 3, NativeRetries: 1, Fallback: true}}}
			b, _ := json.Marshal(ledger)
			w.Annotations = map[string]string{jobutils.RayRetryAnnotation: string(b)}
			cl := fake.NewClientBuilder().WithScheme(syncerScheme(t)).WithStatusSubresource(&v1.Workload{}).WithObjects(w).Build()
			if err := cl.Get(ctx, client.ObjectKey{Name: w.Name}, w); err != nil {
				t.Fatal(err)
			}
			finalizers := []any{jobutils.RayRetryFinalizer}
			if tc == "native-finalizer" {
				finalizers = append(finalizers, "ray.io/rayjob-finalizer")
			}
			failed := int64(1)
			if tc == "late-exhaustion" {
				failed = 3
			}
			obj := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "ray.io/v1", "kind": "RayJob", "metadata": map[string]any{"name": "job", "namespace": "ns", "uid": "uid", "resourceVersion": "7", "deletionTimestamp": "2026-10-30T08:00:00Z", "finalizers": finalizers}, "status": map[string]any{"failed": failed}}}
			patched := false
			server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
				resp.Header().Set("Content-Type", "application/json")
				if req.URL.Path == "/apis/ray.io/v1/namespaces/ns/rayjobs/job" {
					if req.Method == http.MethodPatch {
						var patch map[string]any
						_ = json.NewDecoder(req.Body).Decode(&patch)
						md := patch["metadata"].(map[string]any)
						if md["resourceVersion"] != "7" {
							t.Error("missing resourceVersion guard")
						}
						fresh := &v1.Workload{}
						_ = cl.Get(ctx, client.ObjectKey{Name: "w"}, fresh)
						s, _ := jobutils.ReadRayRetryBudget(fresh)
						if tc != "orphan" && !s.Attempts[0].Closed {
							t.Error("UID released before ledger commit")
						}
						patched = true
					}
					_ = json.NewEncoder(resp).Encode(obj.Object)
					return
				}
				kind, api := "", ""
				items := []any{}
				owner := map[string]any{"apiVersion": "ray.io/v1", "kind": "RayJob", "name": "job", "uid": "uid", "controller": true}
				switch req.URL.Path {
				case "/apis/ray.io/v1/namespaces/ns/rayclusters":
					kind = "RayClusterList"
					api = "ray.io/v1"
					if tc == "owned-cluster" {
						items = append(items, map[string]any{"metadata": map[string]any{"name": "cluster", "ownerReferences": []any{owner}}})
					}
				case "/apis/batch/v1/namespaces/ns/jobs":
					kind = "JobList"
					api = "batch/v1"
					if tc == "owned-submitter" {
						items = append(items, map[string]any{"metadata": map[string]any{"name": "submitter", "ownerReferences": []any{owner}}})
					}
				case "/api/v1/namespaces/ns/pods":
					kind = "PodList"
					api = "v1"
					if tc == "active-pod" {
						items = append(items, map[string]any{"metadata": map[string]any{"name": "head"}, "status": map[string]any{"phase": "Running"}})
					}
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
					resp.WriteHeader(404)
					return
				}
				_ = json.NewEncoder(resp).Encode(map[string]any{"apiVersion": api, "kind": kind, "items": items})
			}))
			defer server.Close()
			factory, err := commonclient.NewClientFactoryFromConfig(ctx, "settle", &rest.Config{Host: server.URL}, commonclient.DisableInformer)
			if err != nil {
				t.Fatal(err)
			}
			msg := &resourceMessage{name: "job", namespace: "ns", uid: "uid", dispatchCount: 1, workloadId: "w", gvk: schema.GroupVersionKind{Group: "ray.io", Version: "v1", Kind: "RayJob"}}
			if tc == "foreign-uid" {
				msg.uid = "foreign"
			}
			if tc == "orphan" {
				w = nil
			}
			r := &SyncerReconciler{Client: cl}
			_, err = r.settleDeletingRayJob(ctx, &ClusterClientSets{dataClientFactory: factory}, msg, w)
			if err != nil {
				t.Fatal(err)
			}
			want := tc == "settled" || tc == "late-exhaustion" || tc == "orphan"
			if patched != want {
				t.Fatalf("released=%v want=%v", patched, want)
			}
			if tc == "late-exhaustion" {
				fresh := &v1.Workload{}
				_ = cl.Get(ctx, client.ObjectKey{Name: "w"}, fresh)
				if fresh.Status.Phase != v1.WorkloadFailed {
					t.Fatal("late native exhaustion did not stop workload", fresh.Status.Phase)
				}
			}
		})
	}
}
