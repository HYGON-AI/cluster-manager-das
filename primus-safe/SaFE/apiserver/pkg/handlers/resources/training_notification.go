/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	apiutils "github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/utils"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
)

const (
	notificationNamespace = "primus-safe"
	notificationSecretKey = "webhookUrl"
	notificationLabel     = "notifications.primus-safe.io/workload"
)

var trainingNotificationGVR = schema.GroupVersionResource{
	Group: "notifications.primus-safe.io", Version: "v1alpha1", Resource: "trainingnotificationsubscriptions",
}

func (h *Handler) GetTrainingNotificationCapabilities(c *gin.Context) {
	handle(c, h.getTrainingNotificationCapabilities)
}

func (h *Handler) CreateTrainingNotificationTest(c *gin.Context) {
	handle(c, h.createTrainingNotificationTest)
}

func (h *Handler) GetTrainingNotificationTest(c *gin.Context) {
	handle(c, h.getTrainingNotificationTest)
}

func (h *Handler) GetTrainingNotification(c *gin.Context) {
	handle(c, h.getTrainingNotification)
}

func (h *Handler) PutTrainingNotification(c *gin.Context) {
	handle(c, h.putTrainingNotification)
}

func (h *Handler) DeleteTrainingNotification(c *gin.Context) {
	handle(c, h.deleteTrainingNotification)
}

func (h *Handler) notificationAvailable() bool {
	if h.discoveryClient == nil || h.dynamicClient == nil {
		return false
	}
	resources, err := h.discoveryClient.ServerResourcesForGroupVersion("notifications.primus-safe.io/v1alpha1")
	if err != nil {
		return false
	}
	for _, resource := range resources.APIResources {
		if resource.Name == trainingNotificationGVR.Resource {
			return true
		}
	}
	return false
}

func (h *Handler) getTrainingNotificationCapabilities(_ *gin.Context) (interface{}, error) {
	available := h.notificationAvailable()
	return gin.H{
		"available": available,
		"types":     []string{"webhook", "feishu"},
		"message":   map[bool]string{true: "支持 HTTP(S) Webhook", false: "通知插件尚未安装"}[available],
	}, nil
}

func validateNotificationRequest(req *view.TrainingNotificationRequest) error {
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

func notificationName(workload string) string {
	sum := sha256.Sum256([]byte(workload))
	return "tns-" + hex.EncodeToString(sum[:10])
}

func notificationSecretName(id string) string {
	name := "training-notification-" + id
	if len(name) > 63 {
		name = name[:63]
	}
	return strings.TrimRight(name, "-")
}

func (h *Handler) createTrainingNotificationTest(c *gin.Context) (interface{}, error) {
	if !h.notificationAvailable() {
		return nil, apierrors.NewServiceUnavailable("training notification plugin is unavailable")
	}
	req := &view.TrainingNotificationRequest{Enabled: true}
	if _, err := apiutils.ParseRequestBody(c.Request, req); err != nil {
		return nil, err
	}
	if err := validateNotificationRequest(req); err != nil {
		return nil, err
	}
	testID := fmt.Sprintf("test-%d", time.Now().UnixNano())
	secretName := notificationSecretName(testID)
	if err := h.putNotificationSecret(c.Request.Context(), secretName, req.WebhookURL); err != nil {
		return nil, err
	}
	obj := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "notifications.primus-safe.io/v1alpha1",
		"kind":       "TrainingNotificationSubscription",
		"metadata": map[string]interface{}{
			"name":   testID,
			"labels": map[string]interface{}{"notifications.primus-safe.io/mode": "test"},
		},
		"spec": map[string]interface{}{
			"mode": "Test", "enabled": true, "enabledAt": time.Now().UTC().Format(time.RFC3339Nano),
			"channel": map[string]interface{}{
				"type":      req.Type,
				"secretRef": map[string]interface{}{"namespace": notificationNamespace, "name": secretName, "key": notificationSecretKey},
			},
		},
	}}
	if _, err := h.dynamicClient.Resource(trainingNotificationGVR).Create(c.Request.Context(), obj, metav1.CreateOptions{}); err != nil {
		_ = h.clientSet.CoreV1().Secrets(notificationNamespace).Delete(c.Request.Context(), secretName, metav1.DeleteOptions{})
		return nil, err
	}
	c.Status(http.StatusAccepted)
	return &view.TrainingNotificationTestResponse{TestID: testID, Phase: "Pending"}, nil
}

func (h *Handler) getTrainingNotificationTest(c *gin.Context) (interface{}, error) {
	id := c.Param("id")
	if errs := validation.IsDNS1123Subdomain(id); len(errs) > 0 || !strings.HasPrefix(id, "test-") {
		return nil, commonerrors.NewBadRequest("invalid test id")
	}
	obj, err := h.dynamicClient.Resource(trainingNotificationGVR).Get(c.Request.Context(), id, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	message, _, _ := unstructured.NestedString(obj.Object, "status", "message")
	if phase == "" {
		phase = "Pending"
	}
	return gin.H{"testId": id, "phase": phase, "message": message}, nil
}

func (h *Handler) authorizeNotification(c *gin.Context, verb v1.RoleVerb) (*v1.Workload, error) {
	requestUser, err := h.getAndSetUsername(c)
	if err != nil {
		return nil, err
	}
	workload, err := h.getWorkloadForAuth(c.Request.Context(), c.GetString(common.Name))
	if err != nil {
		return nil, err
	}
	roles := h.accessController.GetRoles(c.Request.Context(), requestUser)
	if err := h.authWorkloadAction(c, workload, verb, v1.WorkloadKind, requestUser, roles); err != nil {
		return nil, err
	}
	return workload, nil
}

func (h *Handler) getTrainingNotification(c *gin.Context) (interface{}, error) {
	workload, err := h.authorizeNotification(c, v1.GetVerb)
	if err != nil {
		return nil, err
	}
	obj, err := h.dynamicClient.Resource(trainingNotificationGVR).Get(c.Request.Context(), notificationName(workload.Name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return &view.TrainingNotificationStatus{Available: h.notificationAvailable(), Editable: !workload.IsEnd()}, nil
	}
	if err != nil {
		return nil, err
	}
	return h.notificationStatus(c.Request.Context(), obj, workload.IsEnd()), nil
}

func (h *Handler) putTrainingNotification(c *gin.Context) (interface{}, error) {
	workload, err := h.authorizeNotification(c, v1.UpdateVerb)
	if err != nil {
		return nil, err
	}
	if workload.IsEnd() {
		return nil, commonerrors.NewBadRequest("notification is read-only after the workload reaches a terminal phase")
	}
	req := &view.TrainingNotificationRequest{}
	if _, err = apiutils.ParseRequestBody(c.Request, req); err != nil {
		return nil, err
	}
	if !req.Enabled {
		if err = h.deleteTrainingNotifications(c.Request.Context(), workload.Name); err != nil {
			return nil, err
		}
		return &view.TrainingNotificationStatus{Available: h.notificationAvailable(), Editable: true}, nil
	}
	if err = h.upsertTrainingNotification(c.Request.Context(), workload, req); err != nil {
		return nil, err
	}
	obj, err := h.dynamicClient.Resource(trainingNotificationGVR).Get(c.Request.Context(), notificationName(workload.Name), metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return h.notificationStatus(c.Request.Context(), obj, false), nil
}

func (h *Handler) deleteTrainingNotification(c *gin.Context) (interface{}, error) {
	workload, err := h.authorizeNotification(c, v1.UpdateVerb)
	if err != nil {
		return nil, err
	}
	if workload.IsEnd() {
		return nil, commonerrors.NewBadRequest("notification is read-only after the workload reaches a terminal phase")
	}
	if err := h.deleteTrainingNotifications(c.Request.Context(), workload.Name); err != nil {
		return nil, err
	}
	return &view.TrainingNotificationStatus{Available: h.notificationAvailable(), Editable: true}, nil
}

func (h *Handler) upsertTrainingNotification(ctx context.Context, workload *v1.Workload, req *view.TrainingNotificationRequest) error {
	if !h.notificationAvailable() {
		return fmt.Errorf("training notification plugin is unavailable")
	}
	if err := validateNotificationRequest(req); err != nil {
		return err
	}
	name := notificationName(workload.Name)
	secretName := notificationSecretName(name)
	if err := h.putNotificationSecret(ctx, secretName, strings.TrimSpace(req.WebhookURL)); err != nil {
		return err
	}
	uid := string(workload.UID)
	obj, err := h.dynamicClient.Resource(trainingNotificationGVR).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		obj = &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "notifications.primus-safe.io/v1alpha1", "kind": "TrainingNotificationSubscription",
			"metadata": map[string]interface{}{"name": name, "labels": map[string]interface{}{notificationLabel: workload.Name}},
		}}
		obj.Object["spec"] = notificationSpec(workload, uid, secretName, req)
		_, err = h.dynamicClient.Resource(trainingNotificationGVR).Create(ctx, obj, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	obj.Object["spec"] = notificationSpec(workload, uid, secretName, req)
	_, err = h.dynamicClient.Resource(trainingNotificationGVR).Update(ctx, obj, metav1.UpdateOptions{})
	return err
}

func notificationSpec(workload *v1.Workload, uid, secretName string, req *view.TrainingNotificationRequest) map[string]interface{} {
	return map[string]interface{}{
		"mode": "Active", "enabled": true, "enabledAt": time.Now().UTC().Format(time.RFC3339Nano),
		"intervalMinutes": int64(req.IntervalMinutes),
		"workload": map[string]interface{}{
			"name": workload.Name, "uid": uid, "workspace": workload.Spec.Workspace,
			"cluster": v1.GetClusterId(workload), "kind": workload.Spec.GroupVersionKind.Kind,
		},
		"channel": map[string]interface{}{
			"type": req.Type, "secretRef": map[string]interface{}{"namespace": notificationNamespace, "name": secretName, "key": notificationSecretKey},
		},
	}
}

func (h *Handler) putNotificationSecret(ctx context.Context, name, webhookURL string) error {
	secrets := h.clientSet.CoreV1().Secrets(notificationNamespace)
	existing, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		secret := coreSecret(name, webhookURL)
		_, err = secrets.Create(ctx, &secret, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if existing.Data == nil {
		existing.Data = map[string][]byte{}
	}
	existing.Data[notificationSecretKey] = []byte(webhookURL)
	_, err = secrets.Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func coreSecret(name, webhookURL string) corev1.Secret {
	return corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: notificationNamespace}, Data: map[string][]byte{notificationSecretKey: []byte(webhookURL)}}
}

func (h *Handler) notificationStatus(ctx context.Context, obj *unstructured.Unstructured, workloadEnded bool) *view.TrainingNotificationStatus {
	secretName, _, _ := unstructured.NestedString(obj.Object, "spec", "channel", "secretRef", "name")
	webhookURL := ""
	if secretName != "" {
		if secret, err := h.clientSet.CoreV1().Secrets(notificationNamespace).Get(ctx, secretName, metav1.GetOptions{}); err == nil {
			webhookURL = string(secret.Data[notificationSecretKey])
		}
	}
	interval, _, _ := unstructured.NestedInt64(obj.Object, "spec", "intervalMinutes")
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	message, _, _ := unstructured.NestedString(obj.Object, "status", "message")
	lastAt, _, _ := unstructured.NestedString(obj.Object, "status", "lastDeliveryAt")
	lastDelivery, _, _ := unstructured.NestedString(obj.Object, "status", "lastDelivery")
	enabled, _, _ := unstructured.NestedBool(obj.Object, "spec", "enabled")
	channelType, _, _ := unstructured.NestedString(obj.Object, "spec", "channel", "type")
	if channelType == "" {
		channelType = "webhook"
	}
	return &view.TrainingNotificationStatus{
		Available: h.notificationAvailable(), Enabled: enabled, Type: channelType, WebhookURL: webhookURL,
		IntervalMinutes: int(interval), Phase: phase, Message: message, LastDeliveryAt: lastAt,
		LastDelivery: lastDelivery, ResourceVersion: obj.GetResourceVersion(), Editable: !workloadEnded && phase != "Draining" && phase != "Completed",
	}
}

func (h *Handler) deleteTrainingNotifications(ctx context.Context, workload string) error {
	if h.dynamicClient == nil {
		return nil
	}
	obj, err := h.dynamicClient.Resource(trainingNotificationGVR).Get(ctx, notificationName(workload), metav1.GetOptions{})
	if apierrors.IsNotFound(err) || metaNoMatch(err) {
		return nil
	}
	if err != nil {
		return err
	}
	secretName, _, _ := unstructured.NestedString(obj.Object, "spec", "channel", "secretRef", "name")
	policy := metav1.DeletePropagationBackground
	if err := h.dynamicClient.Resource(trainingNotificationGVR).Delete(ctx, obj.GetName(), metav1.DeleteOptions{PropagationPolicy: &policy}); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if secretName != "" {
		if err := h.clientSet.CoreV1().Secrets(notificationNamespace).Delete(ctx, secretName, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func metaNoMatch(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "could not find the requested resource") || strings.Contains(err.Error(), "the server could not find"))
}
