//go:build linux

package resources

import (
	"encoding/json"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
	"os"
	"path/filepath"
	"testing"
)

func TestReadPrimusBenchReportAnchoredRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "ws", "uid", "attempt", "runs", "epoch"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(outside, []byte(`{"schemaVersion":"primusbench.result/v2"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "ws", "uid", "attempt", "runs", "epoch", "report.json")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readPrimusBenchReportAnchored(root, []string{"ws", "uid", "attempt", "runs", "epoch", "report.json"}); err == nil {
		t.Fatal("expected O_NOFOLLOW to reject the report symlink")
	}
}

func TestDecodePrimusBenchReportIdentityAndUnsignedTrust(t *testing.T) {
	payload := []byte(`{
  "schemaVersion":"primusbench.result/v2",
  "workspace":"ws",
  "jobUID":"uid",
  "executionAttemptID":"attempt",
  "runEpoch":"epoch",
  "status":"HEALTHY",
  "nodes":[],
  "signature":null
}`)
	pointer := primusBenchPointer{SchemaVersion: "primusbench.result/v2", VerifiedJobUID: "uid", VerifiedAttemptID: "attempt", VerifiedRunEpoch: "epoch"}
	report, trust, err := decodePrimusBenchReport(payload, pointer, "ws")
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "HEALTHY" || trust != "unsigned" {
		t.Fatalf("unexpected report/trust: %#v %q", report, trust)
	}
	pointer.VerifiedRunEpoch = "other"
	if _, _, err = decodePrimusBenchReport(payload, pointer, "ws"); err == nil {
		t.Fatal("expected identity mismatch")
	}
}

func TestDecodeLegacyPrimusBenchReportIdentity(t *testing.T) {
	payload := []byte(`{
  "schemaVersion":"primusbench.result",
  "jobUID":"uid",
  "attemptID":"attempt",
  "status":"FAILED",
  "nodes":[{"nodeRank":0,"nodeName":"node-0","status":"FAILED","results":[{"name":"health.run_nhc","suite":"health","status":"FAILED"}]}]
}`)
	pointer := primusBenchPointer{
		SchemaVersion: "primusbench.result",
		JobUID:        "uid",
		AttemptID:     "attempt",
		Trust:         "legacy-complete",
	}
	report, err := decodeLegacyPrimusBenchReport(payload, pointer)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Nodes) != 1 || len(report.Nodes[0].Results) != 1 || report.Nodes[0].Results[0].Name != "health.run_nhc" {
		t.Fatalf("unexpected legacy report: %#v", report)
	}
	pointer.AttemptID = "other"
	if _, err = decodeLegacyPrimusBenchReport(payload, pointer); err == nil {
		t.Fatal("expected legacy identity mismatch")
	}
}

func TestBoundedPrimusBenchMetrics(t *testing.T) {
	metrics, err := boundedPrimusBenchMetrics(json.RawMessage(`{"throughput":12.5,"dimensions":{"nodes":3}}`))
	if err != nil || metrics["throughput"] == nil {
		t.Fatalf("unexpected metrics: %#v err=%v", metrics, err)
	}
	tooDeep := json.RawMessage(`{"a":{"b":{"c":{"d":{"e":1}}}}}`)
	if _, err = boundedPrimusBenchMetrics(tooDeep); err == nil {
		t.Fatal("expected deeply nested metrics to be rejected")
	}
}

func TestNormalizePrimusBenchAggregateAcceptsGeneratedModelFields(t *testing.T) {
	raw := map[string]any{
		"schemaVersion": "primusbench.result/v2",
		"status":        "HEALTHY",
		"groups": []any{map[string]any{
			"groupId": "group-1",
			"role":    "model",
			"nodes":   []any{"node-0"},
			"status":  "HEALTHY",
		}},
	}
	view, err := normalizePrimusBenchAggregate(raw, []string{"model"}, "")
	if err != nil {
		t.Fatalf("generated model fields must normalize as JSON: %v", err)
	}
	if view.Model["completeGroupCount"] != json.Number("1") {
		t.Fatalf("unexpected completeGroupCount: %#v", view.Model["completeGroupCount"])
	}
}
func TestNormalizePrimusBenchAggregatePreservesStages(t *testing.T) {
	raw := map[string]any{
		"schemaVersion": "primusbench.result/v2",
		"status":        "FAILED",
		"stages": []any{map[string]any{
			"name": "health", "status": "FAILED",
			"results": []any{map[string]any{
				"name": "health.run_nhc", "suite": "health", "status": "FAILED",
				"summary":  "fault",
				"log_path": commonprimusbench.ResultsRoot() + "/ws/uid/attempt/logs/rank-0/health/run_nhc.log",
			}},
		}},
	}
	view, err := normalizePrimusBenchAggregate(raw, []string{"health"}, "")
	if err != nil {
		t.Fatalf("stage fields must normalize as JSON: %v", err)
	}
	if len(view.Stages) != 1 || len(view.Stages[0].Results) != 1 {
		t.Fatalf("expected one stage result, got %#v", view.Stages)
	}
	if got := view.Stages[0].Results[0].LogPath; got == "" {
		t.Fatal("expected stage result log path to be preserved")
	}
}

// Regression: normalizePrimusBenchAggregate stores []map[string]any, not []any.
// Ignoring that slice made every generated model summary appear HEALTHY.
func TestNormalizePrimusBenchAggregateModelUsesChildFailures(t *testing.T) {
	for _, declared := range []string{"", "HEALTHY", "SUCCESS"} {
		t.Run("declared_"+declared, func(t *testing.T) {
			group := map[string]any{"groupId": "group-1", "role": "model", "status": "FAILED"}
			raw := map[string]any{"schemaVersion": "primusbench.result/v2", "status": "FAILED", "groups": []any{group}}
			if declared != "" {
				raw["model"] = map[string]any{"status": declared, "groups": []any{group}}
			}
			view, err := normalizePrimusBenchAggregate(raw, []string{"model"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := view.Model["status"]; got != "FAILED" {
				t.Fatalf("failed child must make model FAILED, got %v", got)
			}
		})
	}
}

func TestAggregateModelStatusTypedGroups(t *testing.T) {
	for _, groups := range []any{
		[]map[string]any{{"status": "HEALTHY"}, {"status": "FAILED"}},
		[]any{map[string]any{"status": "HEALTHY"}, map[string]any{"status": "FAILED"}},
	} {
		if got := aggregateModelStatus(map[string]any{"groups": groups}); got != "FAILED" {
			t.Fatalf("expected FAILED for %T, got %s", groups, got)
		}
	}
}
