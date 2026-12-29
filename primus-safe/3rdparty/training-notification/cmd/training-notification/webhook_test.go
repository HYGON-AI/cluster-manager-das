package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubernetesfake "k8s.io/client-go/kubernetes/fake"
)

type notificationRoundTripper func(*http.Request) (*http.Response, error)

func (f notificationRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func webhookTestSubscription() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "notifications.primus-safe.io/v1alpha1",
		"kind":       "TrainingNotificationSubscription",
		"metadata":   map[string]interface{}{"name": "webhook-test"},
		"spec": map[string]interface{}{
			"mode": "Test", "enabled": true,
			"channel": map[string]interface{}{
				"type":      "webhook",
				"secretRef": map[string]interface{}{"namespace": "primus-safe", "name": "hook", "key": "webhookUrl"},
			},
		},
	}}
}

func webhookTestController(webhook, response string, sub *unstructured.Unstructured) *controller {
	return &controller{
		core: kubernetesfake.NewSimpleClientset(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: "primus-safe", Name: "hook"},
			Data:       map[string][]byte{"webhookUrl": []byte(webhook)},
		}),
		dynamic: dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), sub),
		http: &http.Client{Transport: notificationRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response)), Header: make(http.Header), Request: r}, nil
		})},
	}
}

func TestDeliverSelectsLanxinAndFeishuProtocols(t *testing.T) {
	for _, tc := range []struct {
		name, webhook, response string
		feishu                  bool
	}{
		{"lanxin", "https://lxim.hygon.cn:10443/open/apigw/v1/bot/hook/messages/create?hook_token=redacted", `{"errCode":0,"errMsg":"success"}`, false},
		{"feishu", "https://open.feishu.cn/open-apis/bot/v2/hook/redacted", `{"code":0,"msg":"success"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := webhookTestSubscription()
			c := webhookTestController(tc.webhook, tc.response, sub)
			requests := 0
			c.http.Transport = notificationRoundTripper(func(r *http.Request) (*http.Response, error) {
				requests++
				if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" || r.URL.String() != tc.webhook {
					t.Fatal("webhook endpoint, query, method or content type changed")
				}
				var payload map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if tc.feishu {
					var kind string
					var content struct {
						Text string `json:"text"`
					}
					if err := json.Unmarshal(payload["msg_type"], &kind); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(payload["content"], &content); err != nil {
						t.Fatal(err)
					}
					if kind != "text" || content.Text != "测试成功" || payload["msgData"] != nil {
						t.Fatalf("invalid Feishu payload: %s", payload)
					}
				} else {
					var kind string
					var data struct {
						Text struct {
							Content string `json:"content"`
						} `json:"text"`
					}
					if err := json.Unmarshal(payload["msgType"], &kind); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal(payload["msgData"], &data); err != nil {
						t.Fatal(err)
					}
					if kind != "text" || data.Text.Content != "测试成功" || payload["msg_type"] != nil {
						t.Fatalf("invalid Lanxin payload: %s", payload)
					}
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.response)), Header: make(http.Header), Request: r}, nil
			})
			if err := c.deliver(context.Background(), sub, "测试成功"); err != nil {
				t.Fatal(err)
			}
			if requests != 1 {
				t.Fatalf("requests=%d", requests)
			}
		})
	}
}

func TestReconcileLanxinTestReportsBusinessResult(t *testing.T) {
	for _, tc := range []struct{ name, response, phase string }{
		{"accepted", `{"errCode":0}`, "Succeeded"},
		{"rejected", `{"errCode":19001,"errMsg":"bad hook"}`, "Failed"},
		{"invalid response", `<html>proxy error</html>`, "Failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sub := webhookTestSubscription()
			c := webhookTestController("https://lxim.hygon.cn:10443/hook?hook_token=redacted", tc.response, sub)
			if err := c.reconcileTest(context.Background(), sub); err != nil {
				t.Fatal(err)
			}
			stored, err := c.dynamic.Resource(subscriptionGVR).Get(context.Background(), sub.GetName(), metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := nestedString(stored, "status", "phase"); got != tc.phase {
				t.Fatalf("phase=%s want=%s", got, tc.phase)
			}
			if tc.phase == "Failed" && nestedString(stored, "status", "lastDelivery") != "" {
				t.Fatal("rejected webhook recorded as delivered")
			}
		})
	}
}

func TestLifecycleDeliveryFailureIsNotOverwrittenByHealthyStatus(t *testing.T) {
	for _, phase := range []string{"Running", "Failed"} {
		t.Run(phase, func(t *testing.T) {
			sub := webhookTestSubscription()
			_ = unstructured.SetNestedField(sub.Object, "Active", "spec", "mode")
			_ = unstructured.SetNestedField(sub.Object, "job", "spec", "workload", "name")
			workload := &unstructured.Unstructured{Object: map[string]interface{}{
				"apiVersion": "hygon.com/v1", "kind": "Workload",
				"metadata": map[string]interface{}{"name": "job", "uid": "workload-uid"},
				"status":   map[string]interface{}{"phase": phase},
			}}
			c := webhookTestController("https://lxim.hygon.cn:10443/hook?hook_token=redacted", `{"errCode":19001,"errMsg":"bad hook"}`, sub)
			c.dynamic = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{sessionGVR: "TrainingAnalysisSessionList"}, sub, workload)
			if err := c.reconcileActive(context.Background(), sub); err == nil || !strings.Contains(err.Error(), "bad hook") {
				t.Fatalf("delivery failure was swallowed: %v", err)
			}
			stored, err := c.dynamic.Resource(subscriptionGVR).Get(context.Background(), sub.GetName(), metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(nestedString(stored, "status", "message"), "bad hook") {
				t.Fatal("failure status was overwritten")
			}
			if nestedString(stored, "status", "phase") == "Completed" || nestedString(stored, "status", "lastDelivery") != "" {
				t.Fatal("failed delivery was marked completed")
			}
		})
	}
}

func TestPostWebhookHTTPRetryClassification(t *testing.T) {
	for _, tc := range []struct {
		status    int
		retryable bool
	}{{400, false}, {429, true}, {503, true}} {
		c := &controller{http: &http.Client{Transport: notificationRoundTripper(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"errCode":1}`)), Request: r}, nil
		})}}
		err := c.postWebhook(context.Background(), "https://example.com/hook", "webhook", "test")
		var deliveryErr *deliveryError
		if !errors.As(err, &deliveryErr) || deliveryErr.retryable != tc.retryable {
			t.Fatalf("HTTP %d retry classification: %v", tc.status, err)
		}
	}
}

func TestPostWebhookRedactsTransportURL(t *testing.T) {
	webhook := "https://lxim.hygon.cn:10443/hook?hook_token=test-secret"
	c := &controller{http: &http.Client{Transport: notificationRoundTripper(func(*http.Request) (*http.Response, error) { return nil, errors.New("failed to connect") })}}
	err := c.postWebhook(context.Background(), webhook, "webhook", "test")
	if err == nil || strings.Contains(err.Error(), "test-secret") {
		t.Fatalf("transport URL was not redacted: %v", err)
	}
}

func TestDeliverRejectsInvalidWebhookBeforeTransport(t *testing.T) {
	for _, webhook := range []string{"ftp://example.com/hook", "https:///hook", "http://user:password@example.com/hook", "http://127.0.0.1/hook", "http://[::1]/hook", "http://169.254.169.254/hook"} {
		sub := webhookTestSubscription()
		c := webhookTestController(webhook, `{"errCode":0}`, sub)
		c.http.Transport = notificationRoundTripper(func(*http.Request) (*http.Response, error) {
			t.Error("invalid URL reached transport")
			return nil, errors.New("unexpected request")
		})
		if err := c.deliver(context.Background(), sub, "test"); err == nil {
			t.Fatalf("invalid webhook accepted: %s", webhook)
		}
	}
}
