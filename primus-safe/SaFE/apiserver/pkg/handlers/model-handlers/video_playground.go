/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package model_handlers

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
)

const (
	miniMaxShortEdge   = 768
	minVideoDuration   = 4.0
	maxVideoDuration   = 15.0
	videoResponseLimit = 8 << 20
)

var (
	videoIDPattern         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	videoHTTPClientFactory = newVideoHTTPClient
)

type sglangVideoCreateRequest struct {
	Prompt     string                 `json:"prompt"`
	Task       string                 `json:"task"`
	Conditions []sglangVideoCondition `json:"conditions"`
	Target     sglangVideoTarget      `json:"target"`
	Seed       *int64                 `json:"seed,omitempty"`
}

type sglangVideoTarget struct {
	ShortEdge       int     `json:"short_edge"`
	AspectRatio     string  `json:"aspect_ratio"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
}

type sglangVideoCondition struct {
	Type             string   `json:"type"`
	URI              string   `json:"uri"`
	Role             string   `json:"role"`
	FrameIndex       *int     `json:"frame_index,omitempty"`
	StartTimeSeconds *float64 `json:"start_time_seconds,omitempty"`
}

// CreateVideo validates and proxies a MiniMax-H3 video generation request to
// a running Workload associated with a visible Model.
func (h *Handler) CreateVideo(c *gin.Context) {
	req := &CreateVideoRequest{}
	if err := c.ShouldBindJSON(req); err != nil {
		writeVideoHandlerError(c, commonerrors.NewBadRequest("invalid request body: "+err.Error()))
		return
	}
	if err := validateCreateVideoRequest(req); err != nil {
		writeVideoHandlerError(c, commonerrors.NewBadRequest(err.Error()))
		return
	}

	baseURL, _, err := h.resolveVideoWorkload(c, req.ServiceId, req.ModelId)
	if err != nil {
		writeVideoHandlerError(c, err)
		return
	}

	upstream := sglangVideoCreateRequest{
		Prompt: req.Prompt,
		Task:   req.Task,
		Target: sglangVideoTarget{
			ShortEdge:       req.Target.ShortEdge,
			AspectRatio:     req.Target.AspectRatio,
			DurationSeconds: req.Target.DurationSeconds,
		},
		Seed: req.Seed,
	}
	for _, condition := range req.Conditions {
		upstream.Conditions = append(upstream.Conditions, sglangVideoCondition(condition))
	}
	if upstream.Conditions == nil {
		upstream.Conditions = []sglangVideoCondition{}
	}

	body, err := json.Marshal(upstream)
	if err != nil {
		writeVideoHandlerError(c, commonerrors.NewInternalError("failed to encode video request: "+err.Error()))
		return
	}
	klog.InfoS("Creating video through inference workload", "serviceId", req.ServiceId, "modelId", req.ModelId, "task", req.Task)
	proxyVideoResponse(c, http.MethodPost, strings.TrimRight(baseURL, "/")+"/v1/videos", body)
}

// ListVideos returns the jobs retained by the selected inference Workload.
// Resolving the Workload first applies the same workspace and model visibility
// checks as create, status and content requests.
func (h *Handler) ListVideos(c *gin.Context) {
	serviceID := strings.TrimSpace(c.Query("serviceId"))
	if serviceID == "" {
		writeVideoHandlerError(c, commonerrors.NewBadRequest("serviceId query parameter is required"))
		return
	}

	baseURL, _, err := h.resolveVideoWorkload(c, serviceID, strings.TrimSpace(c.Query("modelId")))
	if err != nil {
		writeVideoHandlerError(c, err)
		return
	}
	proxyVideoResponse(c, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/videos", nil)
}

// GetVideo returns the current generation status from the selected inference
// Workload. The serviceId query parameter is mandatory so authorization and
// routing are evaluated for every poll.
func (h *Handler) GetVideo(c *gin.Context) {
	videoID := c.Param("videoId")
	if !videoIDPattern.MatchString(videoID) {
		writeVideoHandlerError(c, commonerrors.NewBadRequest("invalid video id"))
		return
	}
	serviceID := strings.TrimSpace(c.Query("serviceId"))
	if serviceID == "" {
		writeVideoHandlerError(c, commonerrors.NewBadRequest("serviceId query parameter is required"))
		return
	}

	baseURL, _, err := h.resolveVideoWorkload(c, serviceID, strings.TrimSpace(c.Query("modelId")))
	if err != nil {
		writeVideoHandlerError(c, err)
		return
	}
	proxyVideoResponse(c, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/videos/"+url.PathEscape(videoID), nil)
}

// GetVideoContent streams an MP4 response without buffering the generated
// file in API Server memory. variant is forwarded only as a query value.
func (h *Handler) GetVideoContent(c *gin.Context) {
	videoID := c.Param("videoId")
	if !videoIDPattern.MatchString(videoID) {
		writeVideoHandlerError(c, commonerrors.NewBadRequest("invalid video id"))
		return
	}
	serviceID := strings.TrimSpace(c.Query("serviceId"))
	if serviceID == "" {
		writeVideoHandlerError(c, commonerrors.NewBadRequest("serviceId query parameter is required"))
		return
	}

	baseURL, _, err := h.resolveVideoWorkload(c, serviceID, strings.TrimSpace(c.Query("modelId")))
	if err != nil {
		writeVideoHandlerError(c, err)
		return
	}
	upstreamURL := strings.TrimRight(baseURL, "/") + "/v1/videos/" + url.PathEscape(videoID) + "/content"
	if variant := strings.TrimSpace(c.Query("variant")); variant != "" {
		upstreamURL += "?variant=" + url.QueryEscape(variant)
	}
	proxyVideoResponse(c, http.MethodGet, upstreamURL, nil)
}

func (h *Handler) resolveVideoWorkload(c *gin.Context, serviceID, requestedModelID string) (string, *v1.Workload, error) {
	userID := c.GetString(common.UserId)
	if userID == "" {
		return "", nil, commonerrors.NewUnauthorized("user not authenticated")
	}
	if serviceID = strings.TrimSpace(serviceID); serviceID == "" {
		return "", nil, commonerrors.NewBadRequest("serviceId is required")
	}

	ctx := c.Request.Context()
	workload := &v1.Workload{}
	if err := h.k8sClient.Get(ctx, ctrlclient.ObjectKey{Name: serviceID}, workload); err != nil {
		if apierrors.IsNotFound(err) {
			return "", nil, commonerrors.NewNotFound("workload", serviceID)
		}
		return "", nil, commonerrors.NewInternalError("failed to get workload: " + err.Error())
	}
	user := h.readVisibilityUser(ctx, userID)
	if !canAccessWorkspace(user, workload.Spec.Workspace) {
		return "", nil, commonerrors.NewForbidden("you are not allowed to access this workload")
	}
	if workload.Status.Phase != v1.WorkloadRunning {
		return "", nil, commonerrors.NewBadRequest(fmt.Sprintf("workload is not running, current phase: %s", workload.Status.Phase))
	}
	if workload.Spec.Kind != "" && workload.Spec.Kind != common.DeploymentKind && workload.Spec.Kind != common.StatefulSetKind {
		return "", nil, commonerrors.NewBadRequest("video generation requires a Deployment or StatefulSet workload")
	}

	sourceModelID := strings.TrimSpace(workload.GetEnv("PRIMUS_SOURCE_MODEL"))
	if sourceModelID == "" {
		return "", nil, commonerrors.NewBadRequest("workload is not associated with a source model")
	}
	if requestedModelID != "" && requestedModelID != sourceModelID {
		return "", nil, commonerrors.NewBadRequest("modelId does not match the workload source model")
	}
	sourceModel := &v1.Model{}
	if err := h.k8sClient.Get(ctx, ctrlclient.ObjectKey{Name: sourceModelID}, sourceModel); err != nil {
		if apierrors.IsNotFound(err) {
			return "", nil, commonerrors.NewNotFound("model", sourceModelID)
		}
		return "", nil, commonerrors.NewInternalError("failed to get source model: " + err.Error())
	}
	if !canViewModel(user, v1.GetUserId(sourceModel), sourceModel.Spec.Workspace) {
		return "", nil, commonerrors.NewForbidden("you are not allowed to access the source model")
	}

	if workload.Spec.Service == nil {
		return "", nil, commonerrors.NewBadRequest("workload has no inference Service configuration")
	}
	port := workload.Spec.Service.Port
	if port <= 0 {
		port = workload.Spec.Service.TargetPort
	}
	if port <= 0 || port > 65535 {
		return "", nil, commonerrors.NewBadRequest("workload has no valid inference Service port")
	}

	if commonconfig.GetIngress() == common.HigressClassname && commonconfig.GetSystemHost() != "" {
		clusterID := v1.GetClusterId(workload)
		return fmt.Sprintf("https://%s/%s/%s/%s", commonconfig.GetSystemHost(), clusterID, workload.Spec.Workspace, workload.Name), workload, nil
	}
	return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", workload.Name, workload.Spec.Workspace, port), workload, nil
}

func validateCreateVideoRequest(req *CreateVideoRequest) error {
	req.ServiceId = strings.TrimSpace(req.ServiceId)
	req.ModelId = strings.TrimSpace(req.ModelId)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.Task = strings.ToLower(strings.TrimSpace(req.Task))
	req.Target.AspectRatio = strings.TrimSpace(req.Target.AspectRatio)
	if req.ServiceId == "" || req.Prompt == "" {
		return fmt.Errorf("serviceId and prompt are required")
	}
	if req.Target.ShortEdge != miniMaxShortEdge {
		return fmt.Errorf("target.shortEdge must be %d", miniMaxShortEdge)
	}
	allowedRatios := map[string]bool{"auto": true, "21:9": true, "16:9": true, "4:3": true, "1:1": true, "3:4": true, "9:16": true}
	if !allowedRatios[req.Target.AspectRatio] {
		return fmt.Errorf("target.aspectRatio must be one of auto, 21:9, 16:9, 4:3, 1:1, 3:4, 9:16")
	}

	switch req.Task {
	case "t2va":
		if len(req.Conditions) != 0 {
			return fmt.Errorf("t2va does not accept reference conditions")
		}
		if err := validateVideoDuration(req.Target.DurationSeconds); err != nil {
			return err
		}
	case "fl2va":
		if err := validateVideoDuration(req.Target.DurationSeconds); err != nil {
			return err
		}
		if len(req.Conditions) < 1 || len(req.Conditions) > 2 {
			return fmt.Errorf("fl2va requires one or two image keyframes")
		}
		indices := make([]int, 0, len(req.Conditions))
		for i := range req.Conditions {
			condition := &req.Conditions[i]
			normalizeVideoCondition(condition)
			if condition.Type != "image" || condition.Role != "keyframe" || condition.URI == "" || condition.FrameIndex == nil {
				return fmt.Errorf("fl2va conditions must be image keyframes with uri and frameIndex")
			}
			if *condition.FrameIndex != 0 && *condition.FrameIndex != -1 {
				return fmt.Errorf("fl2va frameIndex must be 0 or -1")
			}
			indices = append(indices, *condition.FrameIndex)
		}
		sort.Ints(indices)
		if len(indices) == 2 && (indices[0] != -1 || indices[1] != 0) {
			return fmt.Errorf("two fl2va keyframes must use frameIndex 0 and -1")
		}
	case "ref2va":
		if len(req.Conditions) == 0 {
			return fmt.Errorf("ref2va requires reference conditions")
		}
		hasVisual := false
		audioBearing := 0
		for i := range req.Conditions {
			condition := &req.Conditions[i]
			normalizeVideoCondition(condition)
			if condition.URI == "" || condition.Role != "reference" {
				return fmt.Errorf("ref2va conditions require uri and role=reference")
			}
			switch condition.Type {
			case "image", "video":
				hasVisual = true
			case "video_audio":
				hasVisual = true
				audioBearing++
			case "audio":
				audioBearing++
			default:
				return fmt.Errorf("ref2va condition type must be image, video, video_audio, or audio")
			}
		}
		if !hasVisual {
			return fmt.Errorf("ref2va requires at least one image or video reference")
		}
		if req.Target.DurationSeconds == 0 {
			if audioBearing != 1 {
				return fmt.Errorf("target.durationSeconds is required unless exactly one audio-bearing reference is provided")
			}
		} else if err := validateVideoDuration(req.Target.DurationSeconds); err != nil {
			return err
		}
	default:
		return fmt.Errorf("task must be t2va, fl2va, or ref2va")
	}
	return nil
}

func validateVideoDuration(duration float64) error {
	if duration < minVideoDuration || duration > maxVideoDuration {
		return fmt.Errorf("target.durationSeconds must be between %.0f and %.0f", minVideoDuration, maxVideoDuration)
	}
	return nil
}

func normalizeVideoCondition(condition *VideoCondition) {
	condition.Type = strings.ToLower(strings.TrimSpace(condition.Type))
	condition.URI = strings.TrimSpace(condition.URI)
	condition.Role = strings.ToLower(strings.TrimSpace(condition.Role))
}

func newVideoHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = 60 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: !commonconfig.IsOutboundTLSVerifyEnabled()} //nolint:gosec // opt-in strict verification via tls.verify_outbound
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func proxyVideoResponse(c *gin.Context, method, upstreamURL string, body []byte) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), method, upstreamURL, reader)
	if err != nil {
		writeVideoHandlerError(c, commonerrors.NewInternalError("failed to create upstream request: "+err.Error()))
		return
	}
	req.Header.Set("Accept", "application/json, video/mp4")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := videoHTTPClientFactory().Do(req)
	if err != nil {
		writeVideoHandlerError(c, commonerrors.NewInternalError("video inference service is unavailable: "+err.Error()))
		return
	}
	defer resp.Body.Close()

	copyVideoResponseHeaders(c.Writer.Header(), resp.Header)
	c.Status(resp.StatusCode)
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "video/") {
		if _, err := io.Copy(c.Writer, resp.Body); err != nil {
			klog.ErrorS(err, "Failed to stream video response")
		}
		return
	}
	if _, err := io.Copy(c.Writer, io.LimitReader(resp.Body, videoResponseLimit)); err != nil {
		klog.ErrorS(err, "Failed to proxy video API response")
	}
}

func copyVideoResponseHeaders(dst, src http.Header) {
	for _, name := range []string{"Content-Type", "Content-Length", "Content-Disposition", "Cache-Control", "ETag", "Last-Modified"} {
		if value := src.Get(name); value != "" {
			dst.Set(name, value)
		}
	}
}

func writeVideoHandlerError(c *gin.Context, err error) {
	klog.ErrorS(err, "Video playground handler error", "path", c.Request.URL.Path)
	c.JSON(getHTTPStatusCode(err), gin.H{"error": err.Error()})
}
