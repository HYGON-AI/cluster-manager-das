package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func noticeSample() map[string]interface{} {
	return map[string]interface{}{
		"epoch": int64(1), "rule": "python-traceback", "severity": "Error", "category": "PythonException", "occurrences": int64(1),
		"firstSeen": "2026-11-19T01:20:00Z",
		"samples": []interface{}{map[string]interface{}{
			"pod": "failed-submitter", "podUid": "failed-attempt-uid", "node": "node-a", "eventTime": "2026-11-19T01:20:18Z",
			"message": "Traceback (most recent call last): " + strings.Repeat("File frame.py line 123 ", 1000),
		}},
	}
}

func TestFaultNoticeUsesOriginalSampleAndOmitsStack(t *testing.T) {
	text := committedEventText(noticeSample())
	for _, want := range []string{"Python 异常", "failed-submitter", "failed-attempt-uid", "node-a", "2026-11-19 09:20:18 +08:00"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, "File frame.py") || len([]rune(text)) > 400 {
		t.Fatalf("stack leaked into notice: %s", text)
	}
	empty := committedEventText(map[string]interface{}{"rule": "log-hang", "firstSeen": "2026-11-19T01:20:18Z"})
	if !strings.Contains(empty, "2026-11-19 09:20:18 +08:00") || strings.Contains(empty, "Pod：") {
		t.Fatal(empty)
	}
}

func TestWorkloadDetailsURLs(t *testing.T) {
	for _, tc := range []struct{ kind, path string }{{"RayJob", "/safe/rayjob/detail"}, {"PyTorchJob", "/safe/training/detail"}} {
		sub := &unstructured.Unstructured{Object: map[string]interface{}{"spec": map[string]interface{}{"workload": map[string]interface{}{"kind": tc.kind, "name": "job&a=1"}}}}
		raw := workloadDetailsURL("http://42.228.13.157:40937/safe/", sub)
		u, err := url.Parse(raw)
		if err != nil || u.Path != tc.path || u.Query().Get("id") != "job&a=1" || len(u.Query()) != 1 {
			t.Fatalf("bad details URL %q", raw)
		}
		if got := workloadDetailsURL("", sub); got != "" {
			t.Fatalf("unconfigured URL: %q", got)
		}
		_ = unstructured.SetNestedField(sub.Object, "UnknownJob", "spec", "workload", "kind")
		if got := workloadDetailsURL("https://safe.example", sub); got != "" {
			t.Fatalf("wrong kind URL: %q", got)
		}
	}
	for _, raw := range []string{"javascript:alert(1)", "https://user:pass@example.com", "https://example.com?token=x", "https://example.com/#hash", "//example.com"} {
		if _, err := validateWebBaseURL(raw); err == nil {
			t.Fatalf("accepted invalid base URL %q", raw)
		}
	}
}

// Both event delivery paths must contain the same original Pod context and
// details link. This sends only to httptest, never to a real webhook.
func TestFaultNoticeDeliveryPaths(t *testing.T) {
	for _, mode := range []string{"single", "batch"} {
		t.Run(mode, func(t *testing.T) {
			sub, _ := verlTestObjects(nil)
			sub.SetUID(types.UID("sub-uid"))
			_ = unstructured.SetNestedField(sub.Object, "RayJob", "spec", "workload", "kind")
			var messages []string
			c := verlTestController(t, sub, func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					Content struct {
						Text string `json:"text"`
					} `json:"content"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				messages = append(messages, payload.Content.Text)
				_, _ = w.Write([]byte(`{"code":0}`))
			})
			c.webBaseURL = "http://42.228.13.157:40937"
			secret, _ := c.core.CoreV1().Secrets("test").Get(context.Background(), "hook", metav1.GetOptions{})
			secret.Data["url"] = []byte("https://open.feishu.cn/open-apis/bot/v2/hook/unit-test")
			_, _ = c.core.CoreV1().Secrets("test").Update(context.Background(), secret, metav1.UpdateOptions{})
			event := &unstructured.Unstructured{Object: map[string]interface{}{"metadata": map[string]interface{}{"name": "event", "uid": "event-uid"}, "spec": map[string]interface{}{"workloadUID": "wl-uid", "dispatch": "1", "sessionRef": "session-old"}}}
			if mode == "single" {
				if err := c.deliverCommittedEvent(context.Background(), sub, event, noticeSample()); err != nil {
					t.Fatal(err)
				}
			} else {
				c.flushBatch(context.Background(), "batch", &workloadBatch{items: []batchItem{{sub: sub, event: event, current: noticeSample()}}})
			}
			if len(messages) != 1 {
				t.Fatalf("messages=%v", messages)
			}
			text := messages[0]
			for _, want := range []string{"failed-submitter", "failed-attempt-uid", "2026-11-19 09:20:18 +08:00", "http://42.228.13.157:40937/rayjob/detail?id=verl-job"} {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %q in %s", want, text)
				}
			}
			if strings.Count(text, "训练详情 / 日志入口") != 1 || strings.Contains(text, "File frame.py") {
				t.Fatal(text)
			}
		})
	}
}
