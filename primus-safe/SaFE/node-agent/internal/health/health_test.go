package health

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type testMetricSource struct{ panicNow bool }

func (s testMetricSource) Name() string { return "host" }
func (s testMetricSource) Gather() ([]byte, error) {
	if s.panicNow {
		panic("boom")
	}
	return nil, errors.New("unavailable")
}

func TestHealthAndBoundedMetrics(t *testing.T) {
	registry := New([]string{"001"})
	registry.ObserveResult("001", "fault")
	registry.ObserveResult("not-allowed", "fault")
	for _, component := range []string{"configuration", "fencing", "node_api", "state"} {
		registry.SetReady(component, true)
	}
	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)
	body := response.Body.String()
	if !strings.Contains(body, `monitor_id="001"`) || strings.Contains(body, "not-allowed") {
		t.Fatalf("unexpected metrics body: %s", body)
	}
	ready := httptest.NewRecorder()
	registry.Handler().ServeHTTP(ready, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if ready.Code != http.StatusOK {
		t.Fatalf("ready status %d", ready.Code)
	}
}

func TestMetricSourceFailureIsIsolated(t *testing.T) {
	for _, source := range []MetricSource{testMetricSource{}, testMetricSource{panicNow: true}} {
		registry := New(nil)
		registry.AddMetricSource(source)
		response := httptest.NewRecorder()
		registry.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "primus_node_host_metrics_scrape_success 0") || !strings.Contains(response.Body.String(), "primus_node_agent_ready") {
			t.Fatalf("source failure affected base metrics: code=%d body=%s", response.Code, response.Body.String())
		}
	}
}

func TestIndependentStateIssuesCannotMaskEachOther(t *testing.T) {
	registry := New(nil)
	for _, component := range []string{"configuration", "fencing", "node_api", "state"} {
		registry.SetReady(component, true)
	}
	registry.SetIssue("state", "fsm_001", true)
	registry.SetIssue("state", "fsm_002", true)
	registry.SetIssue("state", "fsm_002", false)
	if ready, missing := registry.Ready(); ready || len(missing) != 1 || missing[0] != "state:fsm_001" {
		t.Fatalf("success for monitor B masked monitor A failure: ready=%t missing=%v", ready, missing)
	}
	registry.SetIssue("state", "fsm_001", false)
	if ready, missing := registry.Ready(); !ready || len(missing) != 0 {
		t.Fatalf("readiness did not recover after the owning issue cleared: ready=%t missing=%v", ready, missing)
	}
}
