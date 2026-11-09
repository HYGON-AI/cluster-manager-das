/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package model_handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
)

const (
	rlNotificationNamespace = "primus-safe"
	rlNotificationSecretKey = "webhookUrl"
	rlNotificationLabel     = "notifications.primus-safe.io/workload"
)

var rlTrainingNotificationGVR = schema.GroupVersionResource{
	Group: "notifications.primus-safe.io", Version: "v1alpha1", Resource: "trainingnotificationsubscriptions",
}

func (h *Handler) rlNotificationAvailable() bool {
	if h.discoveryClient == nil || h.dynamicClient == nil {
		return false
	}
	resources, err := h.discoveryClient.ServerResourcesForGroupVersion("notifications.primus-safe.io/v1alpha1")
	if err != nil {
		return false
	}
	for _, r := range resources.APIResources {
		if r.Name == rlTrainingNotificationGVR.Resource {
			return true
		}
	}
	return false
}

func rlNotificationName(workload string) string {
	sum := sha256.Sum256([]byte(workload))
	return "tns-" + hex.EncodeToString(sum[:10])
}

func rlNotificationSecretName(id string) string {
	name := "training-notification-" + id
	if len(name) > 63 {
		name = name[:63]
	}
	return strings.TrimRight(name, "-")
}

func validateRlNotificationRequest(req *view.TrainingNotificationRequest) error {
	if req == nil || !req.Enabled {
		return nil
	}
	if req.Type != "" && req.Type != "webhook" && req.Type != "feishu" {
		return commonerrors.NewBadRequest("unsupported notification type")
	}
	if req.IntervalMinutes == 0 {
		req.IntervalMinutes = 20
	}
	if req.IntervalMinutes < 5 || req.IntervalMinutes > 1440 {
		return commonerrors.NewBadRequest("intervalMinutes must be between 5 and 1440")
	}
	rawURL := strings.TrimSpace(req.WebhookURL)
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return commonerrors.NewBadRequest("webhookUrl must be a valid HTTP(S) URL")
	}
	if ip := net.ParseIP(parsed.Hostname()); ip != nil && (ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
		return commonerrors.NewBadRequest("webhookUrl host is not allowed")
	}
	req.WebhookURL = rawURL
	if strings.EqualFold(parsed.Hostname(), "open.feishu.cn") {
		req.Type = "feishu"
	} else {
		req.Type = "webhook"
	}
	return nil
}

// putRlNotificationSecret creates or updates the Kubernetes Secret storing the webhook URL.
// Uses ctrl-runtime client so no separate clientSet is required.
func (h *Handler) putRlNotificationSecret(ctx context.Context, name, webhookURL string) error {
	existing := &corev1.Secret{}
	err := h.k8sClient.Get(ctx, ctrlclient.ObjectKey{Name: name, Namespace: rlNotificationNamespace}, existing)
	if apierrors.IsNotFound(err) {
		newSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: rlNotificationNamespace},
			Data:       map[string][]byte{rlNotificationSecretKey: []byte(webhookURL)},
		}
		return h.k8sClient.Create(ctx, newSecret)
	}
	if err != nil {
		return err
	}
	if existing.Data == nil {
		existing.Data = map[string][]byte{}
	}
	existing.Data[rlNotificationSecretKey] = []byte(webhookURL)
	return h.k8sClient.Update(ctx, existing)
}

// upsertTrainingNotification creates or updates a TrainingNotificationSubscription for an RL RayJob workload.
func (h *Handler) upsertTrainingNotification(ctx context.Context, workload *v1.Workload, req *view.TrainingNotificationRequest) error {
	if !h.rlNotificationAvailable() {
		return fmt.Errorf("training notification plugin is unavailable")
	}
	if err := validateRlNotificationRequest(req); err != nil {
		return err
	}
	name := rlNotificationName(workload.Name)
	secretName := rlNotificationSecretName(name)
	if err := h.putRlNotificationSecret(ctx, secretName, strings.TrimSpace(req.WebhookURL)); err != nil {
		return err
	}
	uid := string(workload.UID)
	obj, err := h.dynamicClient.Resource(rlTrainingNotificationGVR).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		obj = &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "notifications.primus-safe.io/v1alpha1", "kind": "TrainingNotificationSubscription",
			"metadata": map[string]interface{}{"name": name, "labels": map[string]interface{}{rlNotificationLabel: workload.Name}},
		}}
		obj.Object["spec"] = rlNotificationSpec(workload, uid, secretName, req)
		_, err = h.dynamicClient.Resource(rlTrainingNotificationGVR).Create(ctx, obj, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	obj.Object["spec"] = rlNotificationSpec(workload, uid, secretName, req)
	_, err = h.dynamicClient.Resource(rlTrainingNotificationGVR).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func rlNotificationSpec(workload *v1.Workload, uid, secretName string, req *view.TrainingNotificationRequest) map[string]interface{} {
	return map[string]interface{}{
		"mode": "Active", "enabled": true, "enabledAt": time.Now().UTC().Format(time.RFC3339Nano),
		"intervalMinutes": int64(req.IntervalMinutes),
		"workload": map[string]interface{}{
			"name": workload.Name, "uid": uid, "workspace": workload.Spec.Workspace,
			"cluster": v1.GetClusterId(workload), "kind": workload.Spec.GroupVersionKind.Kind,
		},
		"channel": map[string]interface{}{
			"type": req.Type, "secretRef": map[string]interface{}{"namespace": rlNotificationNamespace, "name": secretName, "key": rlNotificationSecretKey},
		},
	}
}
