package ops_job

import (
	"context"
	"encoding/json"
	"fmt"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
)

// flatPrimusBenchResult is the node artifact written by the benchmark runtime.
// The controller preserves it in the aggregate report so the API can expose
// node details while stages are summarized separately.
type flatPrimusBenchResult struct {
	Name       string          `json:"name"`
	Suite      string          `json:"suite"`
	Status     string          `json:"status"`
	Summary    string          `json:"summary,omitempty"`
	Metrics    json.RawMessage `json:"metrics,omitempty"`
	LogPath    string          `json:"log_path,omitempty"`
	StartedAt  string          `json:"started_at,omitempty"`
	FinishedAt string          `json:"finished_at,omitempty"`
}
type flatPrimusBenchNode struct {
	NodeRank int                     `json:"nodeRank"`
	NodeName string                  `json:"nodeName,omitempty"`
	Status   string                  `json:"status"`
	Error    string                  `json:"error,omitempty"`
	Results  []flatPrimusBenchResult `json:"results"`
}
type flatPrimusBenchStage struct {
	Name    string                  `json:"name"`
	Status  string                  `json:"status"`
	Results []flatPrimusBenchResult `json:"results"`
}
type flatPrimusBenchReport struct {
	SchemaVersion string                 `json:"schemaVersion"`
	Workspace     string                 `json:"workspace,omitempty"`
	JobUID        string                 `json:"jobUID"`
	AttemptID     string                 `json:"attemptID,omitempty"`
	Status        string                 `json:"status"`
	StartedAt     string                 `json:"startedAt,omitempty"`
	FinishedAt    string                 `json:"finishedAt"`
	Nodes         []flatPrimusBenchNode  `json:"nodes"`
	Stages        []flatPrimusBenchStage `json:"stages"`
}

func flatPrimusBenchStatusSeverity(status string) int {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "FAILED":
		return 5
	case "TIMEOUT", "UNREACHABLE":
		return 4
	case "WARNING":
		return 3
	case "UNRATED":
		return 2
	case "SKIPPED":
		return 1
	default:
		return 0
	}
}
func flatPrimusBenchWorst(left, right string) string {
	if flatPrimusBenchStatusSeverity(right) > flatPrimusBenchStatusSeverity(left) {
		return strings.ToUpper(right)
	}
	if left == "" {
		return strings.ToUpper(right)
	}
	return strings.ToUpper(left)
}
func flatPrimusBenchStageName(result flatPrimusBenchResult) string {
	if s := strings.TrimSpace(result.Suite); s != "" {
		return strings.ToLower(s)
	}
	if i := strings.IndexByte(result.Name, '.'); i > 0 {
		return strings.ToLower(result.Name[:i])
	}
	return "unknown"
}
func flatPrimusBenchReportPath(workload *v1.Workload, message string) (string, string) {
	var sentinel primusBenchSentinel
	_ = json.Unmarshal([]byte(message), &sentinel)
	path := strings.TrimSpace(sentinel.ReportPath)
	owner := metav1.GetControllerOf(workload)
	uid := ""
	if owner != nil {
		uid = string(owner.UID)
	}
	attempt := strings.TrimSpace(workload.Spec.Env["PRIMUSBENCH_ATTEMPT_ID"])
	if attempt == "" {
		attempt = strings.TrimSpace(v1.GetAnnotation(workload, primusBenchAttemptAnnotation))
	}
	if path == "" && uid != "" && attempt != "" && validPrimusBenchPathSegment(workload.Spec.Workspace) {
		path = filepath.Join(commonprimusbench.ResultsRoot(), workload.Spec.Workspace, uid, attempt, "report.json")
	}
	return path, attempt
}

// aggregateFlatPrimusBenchReport is the terminal-path aggregator for the
// single guided PrimusBench workload. It never trusts rank-0: every rank file
// is read independently and absent ranks are represented explicitly.
func (r *PreflightJobReconciler) aggregateFlatPrimusBenchReport(ctx context.Context, workload *v1.Workload) error {
	if workload == nil || !isPreflightWorkload(workload) || v1.GetAnnotation(workload, v1.PrimusBenchGuidedAnnotation) != v1.TrueStr || !workload.IsEnd() {
		return nil
	}
	message := r.getWorkloadCompletionMessage(ctx, workload)
	reportPath, attempt := flatPrimusBenchReportPath(workload, message)
	if reportPath == "" || !strings.HasPrefix(filepath.Clean(reportPath), filepath.Clean(commonprimusbench.ResultsRoot())+string(os.PathSeparator)) {
		return fmt.Errorf("PrimusBench report path unavailable or outside result root")
	}
	reportDir := filepath.Dir(reportPath)
	nodesDir := filepath.Join(reportDir, "nodes")
	expected := commonworkload.GetSpecifiedNodes(workload)
	if len(expected) == 0 && workload.Spec.CustomerLabels != nil {
		expected = strings.Fields(workload.Spec.CustomerLabels[v1.K8sHostName])
	}
	nodes := make([]flatPrimusBenchNode, 0, len(expected))
	for rank, nodeName := range expected {
		node := flatPrimusBenchNode{NodeRank: rank, NodeName: nodeName, Status: "TIMEOUT", Results: []flatPrimusBenchResult{}}
		payload, err := os.ReadFile(filepath.Join(nodesDir, fmt.Sprintf("rank-%d.json", rank)))
		if err == nil {
			var parsed flatPrimusBenchNode
			if json.Unmarshal(payload, &parsed) == nil {
				parsed.NodeRank = rank
				if parsed.NodeName == "" {
					parsed.NodeName = nodeName
				}
				if parsed.Results == nil {
					parsed.Results = []flatPrimusBenchResult{}
				}
				if parsed.Status == "" {
					parsed.Status = "HEALTHY"
				}
				for _, result := range parsed.Results {
					parsed.Status = flatPrimusBenchWorst(parsed.Status, result.Status)
				}
				node = parsed
			}
		}
		if node.Status == "" {
			node.Status = "TIMEOUT"
		}
		if len(node.Results) == 0 && node.Status == "TIMEOUT" {
			node.Error = "node result timed out or was unreachable"
		}
		nodes = append(nodes, node)
	}
	stageMap := map[string]*flatPrimusBenchStage{}
	stageOrder := []string{}
	for _, raw := range strings.Split(workload.Spec.Env["PRIMUSBENCH_SUITES"], ",") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "full" {
			for _, expanded := range []string{"health", "compute", "network", "storage", "model"} {
				if _, ok := stageMap[expanded]; !ok {
					stageMap[expanded] = &flatPrimusBenchStage{Name: expanded, Status: "HEALTHY", Results: []flatPrimusBenchResult{}}
					stageOrder = append(stageOrder, expanded)
				}
			}
			continue
		}
		if name != "" {
			if _, ok := stageMap[name]; !ok {
				stageMap[name] = &flatPrimusBenchStage{Name: name, Status: "HEALTHY", Results: []flatPrimusBenchResult{}}
				stageOrder = append(stageOrder, name)
			}
		}
	}
	byCheck := map[string]map[string]int{}
	for _, node := range nodes {
		for _, result := range node.Results {
			name := flatPrimusBenchStageName(result)
			stage, ok := stageMap[name]
			if !ok {
				stage = &flatPrimusBenchStage{Name: name, Status: "HEALTHY", Results: []flatPrimusBenchResult{}}
				stageMap[name] = stage
				stageOrder = append(stageOrder, name)
			}
			stage.Status = flatPrimusBenchWorst(stage.Status, result.Status)
			if byCheck[name] == nil {
				byCheck[name] = map[string]int{}
			}
			if _, seen := byCheck[name][result.Name]; !seen {
				stage.Results = append(stage.Results, result)
				byCheck[name][result.Name] = len(stage.Results) - 1
			} else {
				i := byCheck[name][result.Name]
				stage.Results[i].Status = flatPrimusBenchWorst(stage.Results[i].Status, result.Status)
			}
		}
		if flatPrimusBenchStatusSeverity(node.Status) > 0 {
			for _, name := range stageOrder {
				stageMap[name].Status = flatPrimusBenchWorst(stageMap[name].Status, node.Status)
			}
		}
	}
	stages := make([]flatPrimusBenchStage, 0, len(stageOrder))
	overall := "HEALTHY"
	for _, name := range stageOrder {
		s := *stageMap[name]
		stages = append(stages, s)
		overall = flatPrimusBenchWorst(overall, s.Status)
	}
	if overall == "" {
		overall = "HEALTHY"
	}
	if workload.Status.Phase != v1.WorkloadSucceeded && flatPrimusBenchStatusSeverity(overall) < flatPrimusBenchStatusSeverity("TIMEOUT") {
		overall = "FAILED"
	}
	owner := metav1.GetControllerOf(workload)
	if owner == nil || owner.UID == "" {
		return fmt.Errorf("PrimusBench workload has no owning OpsJob")
	}
	report := flatPrimusBenchReport{SchemaVersion: "primusbench.result", Workspace: workload.Spec.Workspace, JobUID: string(owner.UID), AttemptID: attempt, Status: overall, FinishedAt: time.Now().UTC().Format(time.RFC3339Nano), Nodes: nodes, Stages: stages}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(reportDir, 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(reportDir, ".report.json.tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmpName, reportPath); err != nil {
		return err
	}
	job := &v1.OpsJob{}
	if err = r.Get(ctx, client.ObjectKey{Name: v1.GetOpsJobId(workload)}, job); err != nil {
		return err
	}
	pointer := map[string]any{"schemaVersion": report.SchemaVersion, "jobUID": report.JobUID, "attemptID": attempt, "status": report.Status, "reportPath": reportPath, "finishedAt": report.FinishedAt, "trust": "legacy-complete"}
	pointerBytes, _ := json.Marshal(pointer)
	phase := v1.OpsJobSucceeded
	if flatPrimusBenchStatusSeverity(report.Status) >= flatPrimusBenchStatusSeverity("TIMEOUT") {
		phase = v1.OpsJobFailed
	}
	return r.setJobCompleted(ctx, job, phase, fmt.Sprintf("PrimusBench completed: status=%s", report.Status), primusBenchOutputsWithResult(job, string(pointerBytes)))
}

// Keep imports used by generated code stable.
var _ = sort.Strings
