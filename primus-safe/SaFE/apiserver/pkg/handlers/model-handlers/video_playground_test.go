/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package model_handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apis/pkg/client/clientset/versioned/scheme"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
)

type videoRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn videoRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestValidateCreateVideoRequest(t *testing.T) {
	frameZero, frameLast := 0, -1
	tests := []struct {
		name    string
		req     CreateVideoRequest
		wantErr string
	}{
		{
			name: "valid t2va",
			req: CreateVideoRequest{
				ServiceId: "video-workload", Prompt: "a cat", Task: "t2va",
				Target: VideoTarget{ShortEdge: 768, AspectRatio: "16:9", DurationSeconds: 5},
			},
		},
		{
			name: "valid fl2va",
			req: CreateVideoRequest{
				ServiceId: "video-workload", Prompt: "animate", Task: "fl2va",
				Target: VideoTarget{ShortEdge: 768, AspectRatio: "16:9", DurationSeconds: 5},
				Conditions: []VideoCondition{
					{Type: "image", URI: "https://example.com/first.png", Role: "keyframe", FrameIndex: &frameZero},
					{Type: "image", URI: "https://example.com/last.png", Role: "keyframe", FrameIndex: &frameLast},
				},
			},
		},
		{
			name: "invalid short edge",
			req: CreateVideoRequest{
				ServiceId: "video-workload", Prompt: "a cat", Task: "t2va",
				Target: VideoTarget{ShortEdge: 512, AspectRatio: "16:9", DurationSeconds: 5},
			},
			wantErr: "shortEdge must be 768",
		},
		{
			name: "t2va rejects references",
			req: CreateVideoRequest{
				ServiceId: "video-workload", Prompt: "a cat", Task: "t2va",
				Target:     VideoTarget{ShortEdge: 768, AspectRatio: "16:9", DurationSeconds: 5},
				Conditions: []VideoCondition{{Type: "image", URI: "https://example.com/a.png", Role: "reference"}},
			},
			wantErr: "does not accept reference",
		},
		{
			name: "invalid duration",
			req: CreateVideoRequest{
				ServiceId: "video-workload", Prompt: "a cat", Task: "t2va",
				Target: VideoTarget{ShortEdge: 768, AspectRatio: "16:9", DurationSeconds: 3},
			},
			wantErr: "between 4 and 15",
		},
		{
			name: "invalid task",
			req: CreateVideoRequest{
				ServiceId: "video-workload", Prompt: "a cat", Task: "unknown",
				Target: VideoTarget{ShortEdge: 768, AspectRatio: "16:9", DurationSeconds: 5},
			},
			wantErr: "task must be",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCreateVideoRequest(&tt.req)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestCreateVideoResolvesWorkloadAndForwardsSafePayload(t *testing.T) {
	h := newVideoTestHandler(t, v1.WorkloadRunning)
	var gotURL string
	var gotBody map[string]interface{}
	installVideoRoundTripper(t, func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "application/json", req.Header.Get("Content-Type"))
		require.NoError(t, json.NewDecoder(req.Body).Decode(&gotBody))
		return videoTestResponse(http.StatusOK, "application/json", `{"id":"video-1","status":"queued"}`), nil
	})

	body := `{
		"serviceId":"video-workload",
		"modelId":"source-model-id",
		"prompt":"a cat running",
		"task":"t2va",
		"conditions":[],
		"target":{"shortEdge":768,"aspectRatio":"16:9","durationSeconds":5},
		"seed":1234
	}`
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/playground/videos", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	context.Set(common.UserId, adminModelUserID)

	h.CreateVideo(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"id":"video-1","status":"queued"}`, recorder.Body.String())
	require.Equal(t, "http://video-workload.ws1.svc.cluster.local:31100/v1/videos", gotURL)
	require.Equal(t, "t2va", gotBody["task"])
	require.NotContains(t, gotBody, "serviceId")
	require.NotContains(t, gotBody, "modelId")
	target := gotBody["target"].(map[string]interface{})
	require.Equal(t, float64(768), target["short_edge"])
	require.Equal(t, "16:9", target["aspect_ratio"])
}

func TestCreateVideoRejectsModelMismatchBeforeProxy(t *testing.T) {
	h := newVideoTestHandler(t, v1.WorkloadRunning)
	called := false
	installVideoRoundTripper(t, func(req *http.Request) (*http.Response, error) {
		called = true
		return videoTestResponse(http.StatusOK, "application/json", `{}`), nil
	})

	body := `{"serviceId":"video-workload","modelId":"another-model","prompt":"cat","task":"t2va","target":{"shortEdge":768,"aspectRatio":"16:9","durationSeconds":5}}`
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/playground/videos", strings.NewReader(body))
	context.Request.Header.Set("Content-Type", "application/json")
	context.Set(common.UserId, adminModelUserID)

	h.CreateVideo(context)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "does not match")
	require.False(t, called)
}

func TestGetVideoRejectsStoppedWorkload(t *testing.T) {
	h := newVideoTestHandler(t, v1.WorkloadStopped)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "videoId", Value: "video-1"}}
	context.Request = httptest.NewRequest(http.MethodGet, "/playground/videos/video-1?serviceId=video-workload", nil)
	context.Set(common.UserId, adminModelUserID)

	h.GetVideo(context)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "workload is not running")
}

func TestListVideosResolvesWorkloadAndProxiesRequest(t *testing.T) {
	h := newVideoTestHandler(t, v1.WorkloadRunning)
	var gotURL string
	installVideoRoundTripper(t, func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		require.Equal(t, http.MethodGet, req.Method)
		return videoTestResponse(http.StatusOK, "application/json", `{"object":"list","data":[{"id":"video-1","status":"queued"}]}`), nil
	})

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/playground/videos?serviceId=video-workload&modelId=source-model-id", nil)
	context.Set(common.UserId, adminModelUserID)

	h.ListVideos(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"object":"list","data":[{"id":"video-1","status":"queued"}]}`, recorder.Body.String())
	require.Equal(t, "http://video-workload.ws1.svc.cluster.local:31100/v1/videos", gotURL)
}

func TestGetVideoContentStreamsMP4AndForwardsVariant(t *testing.T) {
	h := newVideoTestHandler(t, v1.WorkloadRunning)
	var gotURL string
	installVideoRoundTripper(t, func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		return videoTestResponse(http.StatusOK, "video/mp4", "fake-mp4-bytes"), nil
	})

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Params = gin.Params{{Key: "videoId", Value: "video-1"}}
	context.Request = httptest.NewRequest(http.MethodGet, "/playground/videos/video-1/content?serviceId=video-workload&variant=pre_refine", nil)
	context.Set(common.UserId, adminModelUserID)

	h.GetVideoContent(context)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "video/mp4", recorder.Header().Get("Content-Type"))
	require.Equal(t, "fake-mp4-bytes", recorder.Body.String())
	require.Equal(t, "http://video-workload.ws1.svc.cluster.local:31100/v1/videos/video-1/content?variant=pre_refine", gotURL)
}

func newVideoTestHandler(t *testing.T, phase v1.WorkloadPhase) *Handler {
	t.Helper()
	workload := genMockRunningWorkload("video-workload", "ws1")
	workload.Spec.Service.Port = 31100
	workload.Spec.Service.TargetPort = 31100
	workload.Status.Phase = phase
	model := genMockLocalK8sModel("source-model-id", "ws1")
	model.ObjectMeta.Labels = map[string]string{v1.UserIdLabel: adminModelUserID}
	model.Status.Phase = v1.ModelPhaseReady
	k8sClient := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(workload, model).Build()
	return newMockModelHandler(k8sClient)
}

func installVideoRoundTripper(t *testing.T, fn videoRoundTripFunc) {
	t.Helper()
	original := videoHTTPClientFactory
	videoHTTPClientFactory = func() *http.Client { return &http.Client{Transport: fn} }
	t.Cleanup(func() { videoHTTPClientFactory = original })
}

func videoTestResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}
