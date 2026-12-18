package kube

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"training-analysis/internal/model"
)

func (c *Client) CanWrite(ctx context.Context, identity model.WorkloadIdentity) error {
	// A prior dispatch owns its Session/Event/Shard objects and may drain them
	// even after a same-name job with a new UID has been created.
	if identity.Orphan {
		return nil
	}
	gvr := PyTorchJobGVR
	if identity.JobKind == "RayJob" {
		gvr = RayJobGVR
	}
	job, err := c.dynamic.Resource(gvr).Namespace(identity.Namespace).Get(ctx, identity.JobName, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(job.GetUID()) != identity.PyTorchJobUID {
		return fmt.Errorf("%s UID changed", identity.JobKind)
	}
	if job.GetDeletionTimestamp() != nil {
		return fmt.Errorf("cleanup fence: %s deletion requested", identity.JobKind)
	}
	if generation := job.GetAnnotations()[cleanupGenerationKey]; generation != "" {
		return fmt.Errorf("cleanup fence generation %s", generation)
	}
	return nil
}

func (c *Client) AcknowledgeCleanup(ctx context.Context, identity model.WorkloadIdentity, analyzerInstance string) error {
	if identity.CleanupGeneration == "" {
		return fmt.Errorf("cleanup generation is empty")
	}
	name := "cleanup-" + shortHash(identity.WorkloadUID+"\x00"+identity.CleanupGeneration)
	resource := c.dynamic.Resource(SessionGVR).Namespace(identity.Namespace)
	labels := map[string]any{
		workloadHashLabel: shortHash(identity.WorkloadUID), openLabel: "false",
		phaseLabel: "cleanupack", "analysis.primus-safe.io/mode": "cleanup-ack",
	}
	if identity.JobKind != "" {
		labels[jobKindLabel] = identity.JobKind
	}
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisSession",
		"metadata": map[string]any{"name": name, "namespace": identity.Namespace, "labels": labels},
		"spec":     map[string]any{"mode": "CleanupAck", "workloadID": identity.WorkloadID, "workloadUID": identity.WorkloadUID, "dispatch": identity.Dispatch, "pytorchJobName": identity.JobName, "pytorchJobUID": identity.PyTorchJobUID, "jobKind": identity.JobKind, "dispatchStart": identity.DispatchStart.Format(time.RFC3339Nano), "cleanupGeneration": identity.CleanupGeneration},
	}}
	created, err := resource.Create(ctx, object, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		created, err = resource.Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return err
	}
	return updateStatusWithRetry(ctx, resource, created.GetName(), func(current *unstructured.Unstructured) error {
		ack := map[string]any{"workloadUID": identity.WorkloadUID, "cleanupGeneration": identity.CleanupGeneration, "acknowledgedAt": time.Now().UTC().Format(time.RFC3339Nano), "analyzerInstanceID": analyzerInstance}
		return unstructured.SetNestedField(current.Object, ack, "status", "cleanupAck")
	})
}

func (c *Client) GarbageCollect(ctx context.Context, now time.Time) error {
	list, err := c.dynamic.Resource(SessionGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{LabelSelector: phaseLabel + "=sealed", Limit: 500})
	if err != nil {
		return err
	}
	for i := range list.Items {
		object := &list.Items[i]
		state, err := decodeState(object)
		if err != nil {
			return err
		}
		if state.SealedAt == nil || now.Sub(*state.SealedAt) < c.retention {
			continue
		}
		policy := metav1.DeletePropagationForeground
		if err := c.dynamic.Resource(SessionGVR).Namespace(object.GetNamespace()).Delete(ctx, object.GetName(), metav1.DeleteOptions{PropagationPolicy: &policy}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
