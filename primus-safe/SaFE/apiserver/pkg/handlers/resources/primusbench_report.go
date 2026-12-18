package resources

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	dbclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client"
	dbutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/utils"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
)

const (
	primusBenchReportKeyEnv = "PRIMUSBENCH_REPORT_HMAC_KEY_FILE"
)

var errPrimusBenchReportOversize = errors.New("PrimusBench report exceeds 64 KiB")

func isSupportedPrimusBenchResultSchema(value string) bool {
	return strings.HasPrefix(value, "primusbench.result")
}

type primusBenchPointer struct {
	SchemaVersion      string `json:"schemaVersion"`
	JobUID             string `json:"jobUID"`
	AttemptID          string `json:"attemptID"`
	RunEpoch           string `json:"runEpoch"`
	VerifiedJobUID     string `json:"verifiedJobUID"`
	VerifiedAttemptID  string `json:"verifiedAttemptID"`
	VerifiedRunEpoch   string `json:"verifiedRunEpoch"`
	VerifiedReportPath string `json:"verifiedReportPath"`
	Status             string `json:"status"`
	ReportPath         string `json:"reportPath"`
	FinishedAt         string `json:"finishedAt"`
	Trust              string `json:"trust"`
	SignaturePresent   bool   `json:"signaturePresent"`
}

type primusBenchRawStage struct {
	Name    string                 `json:"name"`
	Status  string                 `json:"status"`
	Results []primusBenchRawResult `json:"results"`
}

type primusBenchStageView struct {
	Name    string                  `json:"name"`
	Status  string                  `json:"status"`
	Results []primusBenchResultView `json:"results"`
}

type primusBenchRawReport struct {
	SchemaVersion      string                `json:"schemaVersion"`
	Workspace          string                `json:"workspace"`
	JobUID             string                `json:"jobUID"`
	AttemptID          string                `json:"attemptID"`
	ExecutionAttemptID string                `json:"executionAttemptID"`
	RunEpoch           string                `json:"runEpoch"`
	Status             string                `json:"status"`
	StartedAt          string                `json:"startedAt"`
	FinishedAt         string                `json:"finishedAt"`
	Nodes              []primusBenchRawNode  `json:"nodes"`
	Stages             []primusBenchRawStage `json:"stages"`
	Signature          json.RawMessage       `json:"signature"`
}

// primusBenchAggregateRaw is the bounded parent-task sentinel. It deliberately
// contains group summaries only; full child reports remain in their controlled
// artifact paths and are never read by resource-manager.
type primusBenchAggregateRaw struct {
	SchemaVersion    string                         `json:"schemaVersion"`
	JobUID           string                         `json:"jobUID"`
	AttemptID        string                         `json:"attemptID"`
	Status           string                         `json:"status"`
	Trust            string                         `json:"trust"`
	ReportPath       string                         `json:"reportPath"`
	FinishedAt       string                         `json:"finishedAt"`
	SignaturePresent bool                           `json:"signaturePresent"`
	SkippedNodes     []string                       `json:"skippedNodes"`
	Groups           []primusBenchAggregateGroupRaw `json:"groups"`
	Model            map[string]any                 `json:"model"`
	Nodes            []primusBenchRawNode           `json:"nodes"`
}

type primusBenchAggregateGroupRaw struct {
	ID                 string   `json:"groupId"`
	Role               string   `json:"role"`
	Nodes              []string `json:"nodes"`
	ExpectedNodes      []string `json:"expectedNodes"`
	ActualNodes        []string `json:"actualNodes"`
	WorldSize          int      `json:"worldSize"`
	Status             string   `json:"status"`
	Error              string   `json:"error"`
	Errors             []string `json:"errors"`
	MissingNodes       []string `json:"missingNodes"`
	ExitNodes          []string `json:"exitNodes"`
	AttemptID          string   `json:"attemptID"`
	RunEpoch           string   `json:"runEpoch"`
	VerifiedJobUID     string   `json:"verifiedJobUID"`
	VerifiedAttemptID  string   `json:"verifiedAttemptID"`
	VerifiedRunEpoch   string   `json:"verifiedRunEpoch"`
	ReportPath         string   `json:"reportPath"`
	VerifiedReportPath string   `json:"verifiedReportPath"`
	FinishedAt         string   `json:"finishedAt"`
	Trust              string   `json:"trust"`
	SignaturePresent   bool     `json:"signaturePresent"`
	Throughput         any      `json:"throughput"`
	Unit               string   `json:"unit"`
	DurationSeconds    any      `json:"durationSeconds"`
}

type primusBenchRawNode struct {
	NodeRank int                    `json:"nodeRank"`
	NodeName string                 `json:"nodeName"`
	Status   string                 `json:"status"`
	Error    string                 `json:"error"`
	Results  []primusBenchRawResult `json:"results"`
}

type primusBenchRawResult struct {
	Name       string          `json:"name"`
	Suite      string          `json:"suite"`
	Status     string          `json:"status"`
	Summary    string          `json:"summary"`
	Metrics    json.RawMessage `json:"metrics"`
	LogPath    string          `json:"log_path"`
	StartedAt  string          `json:"started_at"`
	FinishedAt string          `json:"finished_at"`
}

type primusBenchReportView struct {
	SchemaVersion string                 `json:"schemaVersion"`
	Status        string                 `json:"status"`
	ReportPath    string                 `json:"reportPath"`
	StartedAt     string                 `json:"startedAt,omitempty"`
	FinishedAt    string                 `json:"finishedAt,omitempty"`
	Trust         string                 `json:"trust"`
	Nodes         []primusBenchNodeView  `json:"nodes"`
	Stages        []primusBenchStageView `json:"stages,omitempty"`
	Model         map[string]any         `json:"model,omitempty"`
}

type primusBenchNodeView struct {
	NodeRank int                     `json:"nodeRank"`
	NodeName string                  `json:"nodeName,omitempty"`
	Status   string                  `json:"status"`
	Error    string                  `json:"error,omitempty"`
	Results  []primusBenchResultView `json:"results"`
}

type primusBenchResultView struct {
	Name       string         `json:"name"`
	Suite      string         `json:"suite"`
	Status     string         `json:"status"`
	Summary    string         `json:"summary,omitempty"`
	Metrics    map[string]any `json:"metrics,omitempty"`
	LogPath    string         `json:"logPath,omitempty"`
	StartedAt  string         `json:"startedAt,omitempty"`
	FinishedAt string         `json:"finishedAt,omitempty"`
}

func (h *Handler) GetPrimusBenchReport(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	handle(c, h.getPrimusBenchReport)
}

func (h *Handler) getPrimusBenchReport(c *gin.Context) (interface{}, error) {
	dbJob, err := h.getOpsJobFromDB(c)
	if err != nil {
		return nil, err
	}
	workspace := dbutils.ParseNullString(dbJob.Workspace)
	if err = h.authGetOpsJob(c, workspace, dbJob.Type); err != nil {
		return nil, err
	}
	if dbJob.Type != string(v1.OpsJobPreflightType) {
		return nil, commonerrors.NewNotFoundWithMessage("the opsjob is not a PrimusBench preflight")
	}
	env := decodePrimusBenchEnv(dbJob)
	requested, guided := requestedPrimusBenchSuites(env)
	if !guided {
		return nil, commonerrors.NewNotFoundWithMessage("the opsjob is not a guided PrimusBench job")
	}
	stressRequested := strings.EqualFold(env["ENABLE_STRESS"], "true")
	dbPointer, dbHasPointer := pointerFromDBJob(dbJob)
	dbAggregate, dbHasAggregate := aggregateFromDBJob(dbJob)

	live := &v1.OpsJob{}
	liveErr := h.Get(c.Request.Context(), client.ObjectKey{Name: dbJob.JobId}, live)
	if liveErr == nil {
		liveAggregate, liveHasAggregate := aggregateFromParameters(live.Status.Outputs)
		livePointer, liveHasPointer := pointerFromParameters(live.Status.Outputs)
		if !live.IsEnd() {
			c.Status(http.StatusAccepted)
			return primusBenchState("pending", requested, stressRequested), nil
		}
		if liveHasAggregate {
			// Do not expose a live sentinel until the parent DB row has the same
			// durable aggregate. This also keeps child cleanup from racing report reads.
			if !dbHasAggregate || !sameAggregateIdentity(liveAggregate, dbAggregate) {
				c.Status(http.StatusAccepted)
				return primusBenchState("pending", requested, stressRequested), nil
			}
			return h.servePrimusBenchAggregate(liveAggregate, requested, stressRequested, string(live.UID), workspace)
		}
		if liveHasPointer && livePointer.Trust == "controller-verified-identity" {
			if !dbHasPointer || !sameVerifiedPointer(livePointer, dbPointer) {
				c.Status(http.StatusAccepted)
				return primusBenchState("pending", requested, stressRequested), nil
			}
			return h.servePrimusBenchReport(dbPointer, workspace, requested, stressRequested)
		}
		if liveHasPointer && livePointer.Trust == "legacy-complete" {
			if !dbHasPointer || dbPointer.Trust != "legacy-complete" || dbPointer.ReportPath != livePointer.ReportPath {
				c.Status(http.StatusAccepted)
				return primusBenchState("pending", requested, stressRequested), nil
			}
			return h.servePrimusBenchReport(dbPointer, workspace, requested, stressRequested)
		}
		return primusBenchMissing(requested, stressRequested), nil
	}
	if !apierrors.IsNotFound(liveErr) {
		return nil, liveErr
	}
	if !dbOpsJobTerminal(dbJob) {
		return nil, commonerrors.NewNotFoundWithMessage("running OpsJob CR is unavailable")
	}
	if dbHasAggregate {
		return h.servePrimusBenchAggregate(dbAggregate, requested, stressRequested, "", workspace)
	}
	if dbHasPointer && dbPointer.Trust == "controller-verified-identity" {
		return h.servePrimusBenchReport(dbPointer, workspace, requested, stressRequested)
	}
	if dbHasPointer && dbPointer.Trust == "legacy-complete" {
		return h.servePrimusBenchReport(dbPointer, workspace, requested, stressRequested)
	}
	return primusBenchMissing(requested, stressRequested), nil
}

func primusBenchState(state string, suites []string, stress bool) map[string]any {
	return map[string]any{"state": state, "requestedSuites": suites, "stressRequested": stress}
}

func primusBenchMissing(suites []string, stress bool) map[string]any {
	value := primusBenchState("missing", suites, stress)
	value["reason"] = "terminal-attempt-produced-no-verified-report"
	return value
}

func primusBenchLegacy(pointer primusBenchPointer, suites []string, stress bool) map[string]any {
	value := primusBenchState("legacy", suites, stress)
	value["legacyOutput"] = pointer
	return value
}

func (h *Handler) servePrimusBenchReport(pointer primusBenchPointer, workspace string, suites []string, stress bool) (interface{}, error) {
	legacy := pointer.Trust == "legacy-complete"
	var expected string
	var segments []string
	if legacy {
		if !validPrimusBenchPathSegment(workspace) || !validPrimusBenchPathSegment(pointer.JobUID) ||
			!validPrimusBenchPathSegment(pointer.AttemptID) {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid legacy PrimusBench report identity")
		}
		expected = fmt.Sprintf("%s/%s/%s/%s/report.json", commonprimusbench.ResultsRoot(), workspace, pointer.JobUID, pointer.AttemptID)
		if pointer.ReportPath != expected {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "legacy PrimusBench report path does not match its identity")
		}
		segments = []string{workspace, pointer.JobUID, pointer.AttemptID, "report.json"}
	} else {
		if !validPrimusBenchPathSegment(workspace) || !validPrimusBenchPathSegment(pointer.VerifiedJobUID) ||
			!validPrimusBenchPathSegment(pointer.VerifiedAttemptID) || !validPrimusBenchPathSegment(pointer.VerifiedRunEpoch) {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench report identity")
		}
		expected = fmt.Sprintf("%s/%s/%s/%s/runs/%s/report.json", commonprimusbench.ResultsRoot(), workspace,
			pointer.VerifiedJobUID, pointer.VerifiedAttemptID, pointer.VerifiedRunEpoch)
		if pointer.VerifiedReportPath != expected || pointer.ReportPath != expected {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench report path does not match its verified identity")
		}
		segments = []string{workspace, pointer.VerifiedJobUID, pointer.VerifiedAttemptID, "runs", pointer.VerifiedRunEpoch, "report.json"}
	}
	payload, err := readPrimusBenchReportAnchored(commonprimusbench.ResultsRoot(), segments)
	if err != nil {
		if errors.Is(err, errPrimusBenchReportOversize) {
			return nil, commonerrors.NewRequestEntityTooLargeError(err.Error())
		}
		return nil, commonerrors.NewInternalError("failed to read the anchored PrimusBench report")
	}
	var report *primusBenchRawReport
	var trust string
	if legacy {
		report, err = decodeLegacyPrimusBenchReport(payload, pointer)
		trust = "legacy-complete"
	} else {
		report, trust, err = decodePrimusBenchReport(payload, pointer, workspace)
	}
	if err != nil {
		return nil, err
	}
	view := primusBenchReportView{
		SchemaVersion: report.SchemaVersion, Status: report.Status, ReportPath: expected,
		StartedAt: report.StartedAt, FinishedAt: report.FinishedAt, Trust: trust,
	}
	logRoot := strings.TrimSuffix(expected, "/report.json") + "/"
	for _, stage := range report.Stages {
		stageView := primusBenchStageView{Name: boundedString(stage.Name, 64), Status: boundedString(stage.Status, 32)}
		for _, result := range stage.Results {
			metrics, metricsErr := boundedPrimusBenchMetrics(result.Metrics)
			if metricsErr != nil {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, metricsErr.Error())
			}
			stageView.Results = append(stageView.Results, primusBenchResultView{Name: boundedString(result.Name, 128), Suite: boundedString(result.Suite, 32), Status: boundedString(result.Status, 32), Summary: boundedString(result.Summary, 2048), Metrics: metrics, LogPath: result.LogPath, StartedAt: boundedString(result.StartedAt, 64), FinishedAt: boundedString(result.FinishedAt, 64)})
		}
		view.Stages = append(view.Stages, stageView)
	}

	for _, node := range report.Nodes {
		if len(view.Nodes) >= 256 {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench report has too many nodes")
		}
		nodeView := primusBenchNodeView{NodeRank: node.NodeRank, NodeName: boundedString(node.NodeName, 253), Status: boundedString(node.Status, 32), Error: boundedString(node.Error, 1024)}
		for _, result := range node.Results {
			if len(nodeView.Results) >= 256 {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench report has too many results")
			}
			if result.LogPath != "" && (!strings.HasPrefix(result.LogPath, logRoot) || strings.Contains(result.LogPath, "..")) {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench result log path escapes the verified run")
			}
			metrics, metricsErr := boundedPrimusBenchMetrics(result.Metrics)
			if metricsErr != nil {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, metricsErr.Error())
			}
			nodeView.Results = append(nodeView.Results, primusBenchResultView{
				Name: boundedString(result.Name, 128), Suite: boundedString(result.Suite, 32), Status: boundedString(result.Status, 32),
				Summary: boundedString(result.Summary, 2048), Metrics: metrics, LogPath: result.LogPath,
				StartedAt: boundedString(result.StartedAt, 64), FinishedAt: boundedString(result.FinishedAt, 64),
			})
		}
		view.Nodes = append(view.Nodes, nodeView)
	}
	return map[string]any{"state": "ready", "requestedSuites": suites, "stressRequested": stress, "report": view}, nil
}

func (h *Handler) servePrimusBenchAggregate(raw map[string]any, suites []string, stress bool, parentUID, workspace string) (interface{}, error) {
	if err := h.hydratePrimusBenchAggregate(raw, workspace, parentUID); err != nil {
		return nil, err
	}
	report, err := normalizePrimusBenchAggregate(raw, suites, parentUID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"state": "ready", "requestedSuites": suites, "stressRequested": stress, "report": report}, nil
}

// hydratePrimusBenchAggregate reads only the check-child reports. The
// resource-manager persists bounded sentinel summaries, while the apiserver is
// the component authorized to read the controlled report paths and expose the
// node-level check details alongside model group summaries.
func (h *Handler) hydratePrimusBenchAggregate(raw map[string]any, workspace, parentUID string) error {
	if raw == nil || workspace == "" {
		return nil
	}
	if parentUID == "" {
		parentUID = stringAggregateValue(raw["jobUID"])
	}
	if !validPrimusBenchPathSegment(workspace) || !validPrimusBenchPathSegment(parentUID) {
		return primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench aggregate identity")
	}
	var nodes []primusBenchRawNode
	var stages []primusBenchRawStage
	for _, group := range aggregateGroupValues(raw["groups"]) {
		role := strings.ToLower(strings.TrimSpace(stringAggregateValue(group["role"])))
		report, err := h.readPrimusBenchAggregateChildReport(group, workspace, parentUID, stringAggregateValue(raw["schemaVersion"]))
		if err != nil || report == nil {
			// A missing child artifact must not hide the bounded group failure
			// summary; the report UI will still show the group's status/path.
			continue
		}
		if role == "model" {
			// Keep the parent report compact while exposing a bounded node index
			// and details for the UI's second-level expansion.
			modelNodes := report.Nodes
			if len(modelNodes) > 64 {
				modelNodes = modelNodes[:64]
			}
			encoded, marshalErr := json.Marshal(compactPrimusBenchRawNodes(modelNodes))
			if marshalErr != nil {
				continue
			}
			var genericNodes []any
			if json.Unmarshal(encoded, &genericNodes) == nil {
				group["nodeResults"] = genericNodes
			}
			continue
		}
		if role == "checks" {
			stages = append(stages, report.Stages...)
		}
		if len(nodes)+len(report.Nodes) > 256 {
			nodes = nodes[:256-len(nodes)]
			break
		}
		nodes = append(nodes, report.Nodes...)
	}
	if len(stages) > 0 {
		if len(stages) > 64 {
			stages = stages[:64]
		}
		encoded, err := json.Marshal(compactPrimusBenchRawStages(stages))
		if err != nil {
			return primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate stage results")
		}
		var genericStages []any
		if err := json.Unmarshal(encoded, &genericStages); err != nil {
			return primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate stage results")
		}
		raw["stages"] = genericStages
	}
	if len(nodes) > 0 {
		// Keep the aggregate in the same JSON-compatible representation used by
		// aggregateFromParameters. The recursive sanitizer intentionally accepts
		// only generic JSON values; storing []primusBenchRawNode here would make
		// an otherwise valid completed report fail with "unsupported ... value".
		encoded, err := json.Marshal(compactPrimusBenchRawNodes(nodes))
		if err != nil {
			return primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate node results")
		}
		var genericNodes []any
		if err := json.Unmarshal(encoded, &genericNodes); err != nil {
			return primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate node results")
		}
		raw["nodes"] = genericNodes
	}
	return nil
}

func compactPrimusBenchRawStages(stages []primusBenchRawStage) []map[string]any {
	result := make([]map[string]any, 0, len(stages))
	for _, stage := range stages {
		entry := map[string]any{"name": stage.Name, "status": stage.Status, "results": make([]any, 0, len(stage.Results))}
		results := entry["results"].([]any)
		for _, item := range stage.Results {
			value := map[string]any{"name": item.Name, "suite": item.Suite, "status": item.Status, "summary": item.Summary}
			if item.LogPath != "" {
				value["log_path"] = item.LogPath
			}
			if item.StartedAt != "" {
				value["started_at"] = item.StartedAt
			}
			if item.FinishedAt != "" {
				value["finished_at"] = item.FinishedAt
			}
			if metrics := compactPrimusBenchScalarMetrics(item.Metrics); len(metrics) > 0 {
				value["metrics"] = metrics
			}
			results = append(results, value)
		}
		entry["results"] = results
		result = append(result, entry)
	}
	return result
}

func compactPrimusBenchNodeIndex(nodes []primusBenchRawNode) []map[string]any {
	if len(nodes) > 64 {
		nodes = nodes[:64]
	}
	result := make([]map[string]any, 0, len(nodes))
	for _, node := range nodes {
		value := map[string]any{
			"nodeRank": node.NodeRank,
			"nodeName": boundedString(node.NodeName, 253),
			"status":   boundedString(node.Status, 32),
		}
		if node.Error != "" {
			value["error"] = boundedString(node.Error, 1024)
		}
		if len(node.Results) > 0 {
			first := node.Results[0]
			if first.LogPath != "" {
				value["logPath"] = boundedString(first.LogPath, 2048)
			}
			if first.Summary != "" {
				value["summary"] = boundedString(first.Summary, 2048)
			}
		}
		result = append(result, value)
	}
	return result
}

func compactPrimusBenchRawNodes(nodes []primusBenchRawNode) []map[string]any {
	result := make([]map[string]any, 0, len(nodes))
	for _, node := range nodes {
		compact := map[string]any{
			"nodeRank": node.NodeRank,
			"status":   node.Status,
			"results":  make([]any, 0, len(node.Results)),
		}
		if node.NodeName != "" {
			compact["nodeName"] = node.NodeName
		}
		if node.Error != "" {
			compact["error"] = node.Error
		}
		results := compact["results"].([]any)
		for _, item := range node.Results {
			entry := map[string]any{
				"name":    item.Name,
				"suite":   item.Suite,
				"status":  item.Status,
				"summary": item.Summary,
			}
			if item.LogPath != "" {
				entry["log_path"] = item.LogPath
			}
			if item.StartedAt != "" {
				entry["started_at"] = item.StartedAt
			}
			if item.FinishedAt != "" {
				entry["finished_at"] = item.FinishedAt
			}
			if metrics := compactPrimusBenchScalarMetrics(item.Metrics); len(metrics) > 0 {
				entry["metrics"] = metrics
			}
			results = append(results, entry)
		}
		compact["results"] = results
		result = append(result, compact)
	}
	return result
}

func compactPrimusBenchScalarMetrics(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var values map[string]any
	if decoder.Decode(&values) != nil {
		return nil
	}
	result := make(map[string]any)
	for key, value := range values {
		switch value.(type) {
		case string, bool, json.Number:
			result[key] = value
		}
	}
	return result
}

func (h *Handler) readPrimusBenchAggregateChildReport(group map[string]any, workspace, parentUID, schema string) (*primusBenchRawReport, error) {
	groupID := stringAggregateValue(group["groupId"])
	attemptID := stringAggregateValue(group["verifiedAttemptID"])
	if attemptID == "" {
		attemptID = stringAggregateValue(group["attemptID"])
	}
	runEpoch := stringAggregateValue(group["verifiedRunEpoch"])
	if runEpoch == "" {
		runEpoch = stringAggregateValue(group["runEpoch"])
	}
	jobUID := stringAggregateValue(group["verifiedJobUID"])
	if jobUID == "" {
		jobUID = parentUID
	}
	reportPath := stringAggregateValue(group["verifiedReportPath"])
	if reportPath == "" {
		reportPath = stringAggregateValue(group["reportPath"])
	}
	if jobUID != parentUID || !validPrimusBenchPathSegment(jobUID) || !validPrimusBenchPathSegment(attemptID) {
		return nil, fmt.Errorf("invalid aggregate child identity")
	}
	standardPath := fmt.Sprintf("%s/%s/%s/%s/runs/%s/report.json", commonprimusbench.ResultsRoot(), workspace, jobUID, attemptID, runEpoch)
	groupPath := ""
	if groupID != "" && validPrimusBenchPathSegment(groupID) {
		groupPath = fmt.Sprintf("%s/%s/%s/groups/%s/%s/runs/%s/report.json", commonprimusbench.ResultsRoot(), workspace, jobUID, groupID, attemptID, runEpoch)
	}
	legacyPath := fmt.Sprintf("%s/%s/%s/%s/report.json", commonprimusbench.ResultsRoot(), workspace, jobUID, attemptID)
	if reportPath == "" {
		reportPath = legacyPath
	}
	legacy := reportPath == legacyPath
	if !legacy && !validPrimusBenchPathSegment(runEpoch) {
		return nil, fmt.Errorf("invalid aggregate child run identity")
	}
	if !legacy && reportPath != standardPath && (groupPath == "" || reportPath != groupPath) {
		return nil, fmt.Errorf("aggregate child report path does not match identity")
	}
	segments := strings.Split(strings.TrimPrefix(reportPath, commonprimusbench.ResultsRoot()+"/"), "/")
	for _, segment := range segments {
		if !validPrimusBenchPathSegment(segment) {
			return nil, fmt.Errorf("aggregate child report path contains an invalid segment")
		}
	}
	payload, err := readPrimusBenchReportAnchored(commonprimusbench.ResultsRoot(), segments)
	if err != nil {
		return nil, err
	}
	pointerSchema := schema
	if legacy {
		pointerSchema = "primusbench.result"
	}
	pointer := primusBenchPointer{
		SchemaVersion: pointerSchema, JobUID: jobUID, AttemptID: attemptID,
		RunEpoch: runEpoch, VerifiedJobUID: jobUID, VerifiedAttemptID: attemptID,
		VerifiedRunEpoch: runEpoch, VerifiedReportPath: reportPath, ReportPath: reportPath,
	}
	if legacy {
		report, err := decodeLegacyPrimusBenchReport(payload, pointer)
		return report, err
	}
	report, _, err := decodePrimusBenchReport(payload, pointer, workspace)
	return report, err
}
func normalizePrimusBenchAggregate(raw map[string]any, suites []string, parentUID string) (primusBenchReportView, error) {
	if raw == nil || !isSupportedPrimusBenchResultSchema(stringAggregateValue(raw["schemaVersion"])) {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench aggregate schema")
	}
	if jobUID := stringAggregateValue(raw["jobUID"]); parentUID != "" && jobUID != "" && jobUID != parentUID {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench aggregate identity mismatch")
	}
	groups := aggregateGroupValues(raw["groups"])
	model, _ := raw["model"].(map[string]any)
	if model == nil {
		model = map[string]any{}
	}
	modelGroups := aggregateGroupValues(model["groups"])
	if len(modelGroups) == 0 {
		for _, group := range groups {
			role := strings.ToLower(strings.TrimSpace(stringAggregateValue(group["role"])))
			if role == "" || role == "model" {
				modelGroups = append(modelGroups, group)
			}
		}
	}
	modelRequested := false
	for _, suite := range suites {
		if suite == "model" {
			modelRequested = true
			break
		}
	}
	if len(modelGroups) == 0 && modelRequested {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench aggregate has no model groups")
	}
	if len(modelGroups) > 0 {
		model["groups"] = modelGroups
		if _, ok := model["skippedNodes"]; !ok {
			if skipped, exists := raw["skippedNodes"]; exists {
				model["skippedNodes"] = skipped
			}
		}
		if _, ok := model["completeGroupCount"]; !ok {
			// Values decoded from persisted aggregates use json.Number. Keep
			// controller-derived numeric fields in the same JSON-compatible type;
			// a native int is rejected by the bounded recursive sanitizer.
			model["completeGroupCount"] = json.Number(fmt.Sprintf("%d", len(modelGroups)))
		}
		// Group outcomes are authoritative. A stale or claimed successful model
		// summary must not hide a failed child group.
		model["status"] = aggregateModelStatus(model)
		if _, ok := model["requestedNodesPerGroup"]; !ok {
			if requested := stringAggregateValue(raw["nodesPerGroup"]); requested != "" {
				model["requestedNodesPerGroup"] = requested
			}
		}
		if _, ok := model["requestedNodesPerGroup"]; !ok {
			if inferred := inferAggregateNodesPerGroup(modelGroups); inferred != "" {
				model["requestedNodesPerGroup"] = inferred
			}
		}
		if _, ok := model["mode"]; !ok {
			if mode := stringAggregateValue(raw["nodeGroupMode"]); mode != "" {
				model["mode"] = mode
			}
		}
	}

	// Keep only the bounded fields consumed by the report view. The recursive
	// sanitizer caps depth, collection sizes, string lengths, and artifact paths.
	viewValue := map[string]any{
		"schemaVersion": stringAggregateValue(raw["schemaVersion"]),
		"status":        stringAggregateValue(raw["status"]),
		"reportPath":    stringAggregateValue(raw["reportPath"]),
		"finishedAt":    stringAggregateValue(raw["finishedAt"]),
	}
	if len(modelGroups) > 0 {
		viewValue["model"] = model
	}
	if startedAt := stringAggregateValue(raw["startedAt"]); startedAt != "" {
		viewValue["startedAt"] = startedAt
	}
	if nodes, ok := raw["nodes"]; ok {
		viewValue["nodes"] = nodes
	}
	// Preserve stage-level check results from the aggregate sentinel. Child
	// reports may have no useful node results (for example when a stage timed
	// out before node aggregation), but their bounded stage summaries still
	// contain the generated result/log information needed by the UI.
	if stages, ok := raw["stages"]; ok {
		viewValue["stages"] = stages
	}
	// The aggregate starts as generic JSON, but the controller-derived view
	// above also contains Go-native values such as []map[string]any. Canonicalize
	// the bounded view back through JSON before applying the recursive policy so
	// every container and number has the same representation as persisted data.
	canonicalPayload, err := json.Marshal(viewValue)
	if err != nil || len(canonicalPayload) > 64*1024 {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench aggregate exceeds 64 KiB")
	}
	canonicalDecoder := json.NewDecoder(bytes.NewReader(canonicalPayload))
	canonicalDecoder.UseNumber()
	var canonicalValue map[string]any
	if canonicalDecoder.Decode(&canonicalValue) != nil || canonicalDecoder.Decode(&struct{}{}) != io.EOF {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench aggregate")
	}
	sanitized, err := sanitizePrimusBenchAggregateValue(canonicalValue, 0, "")
	if err != nil {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, err.Error())
	}
	sanitizedMap, ok := sanitized.(map[string]any)
	if !ok {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench aggregate")
	}
	encoded, err := json.Marshal(sanitizedMap)
	if err != nil || len(encoded) > 64*1024 {
		return primusBenchReportView{}, primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench aggregate exceeds 64 KiB")
	}

	view := primusBenchReportView{
		SchemaVersion: stringAggregateValue(sanitizedMap["schemaVersion"]),
		Status:        boundedString(stringAggregateValue(sanitizedMap["status"]), 32),
		ReportPath:    boundedString(stringAggregateValue(sanitizedMap["reportPath"]), 2048),
		FinishedAt:    boundedString(stringAggregateValue(sanitizedMap["finishedAt"]), 64),
		Trust:         "controller-aggregate",
		Model:         mapAggregateValue(sanitizedMap["model"]),
	}
	if view.Status == "" {
		view.Status = aggregateModelStatus(view.Model)
	}
	if startedAt := stringAggregateValue(sanitizedMap["startedAt"]); startedAt != "" {
		view.StartedAt = boundedString(startedAt, 64)
	}
	if nodes, ok := sanitizedMap["nodes"]; ok {
		view.Nodes, err = decodeAggregateNodes(nodes)
		if err != nil {
			return primusBenchReportView{}, err
		}
	}
	if stages, ok := sanitizedMap["stages"]; ok {
		view.Stages, err = decodeAggregateStages(stages)
		if err != nil {
			return primusBenchReportView{}, err
		}
	}
	return view, nil
}

func decodeAggregateStages(value any) ([]primusBenchStageView, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate stage results")
	}
	var stages []primusBenchRawStage
	if err = json.Unmarshal(payload, &stages); err != nil || len(stages) > 64 {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate stage results")
	}
	result := make([]primusBenchStageView, 0, len(stages))
	for _, stage := range stages {
		if len(stage.Results) > 256 {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "aggregate stage has too many results")
		}
		view := primusBenchStageView{Name: boundedString(stage.Name, 64), Status: boundedString(stage.Status, 32)}
		for _, item := range stage.Results {
			metrics, metricsErr := boundedPrimusBenchMetrics(item.Metrics)
			if metricsErr != nil {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, metricsErr.Error())
			}
			if item.LogPath != "" && (strings.Contains(item.LogPath, "..") || !strings.HasPrefix(item.LogPath, commonprimusbench.ResultsRoot()+"/")) {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "aggregate stage result log path is invalid")
			}
			view.Results = append(view.Results, primusBenchResultView{
				Name: boundedString(item.Name, 128), Suite: boundedString(item.Suite, 32), Status: boundedString(item.Status, 32),
				Summary: boundedString(item.Summary, 2048), Metrics: metrics, LogPath: boundedString(item.LogPath, 2048),
				StartedAt: boundedString(item.StartedAt, 64), FinishedAt: boundedString(item.FinishedAt, 64),
			})
		}
		result = append(result, view)
	}
	return result, nil
}

func decodeAggregateNodes(value any) ([]primusBenchNodeView, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate node results")
	}
	var nodes []primusBenchRawNode
	if err = json.Unmarshal(payload, &nodes); err != nil || len(nodes) > 256 {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid aggregate node results")
	}
	result := make([]primusBenchNodeView, 0, len(nodes))
	for _, node := range nodes {
		view := primusBenchNodeView{
			NodeRank: node.NodeRank,
			NodeName: boundedString(node.NodeName, 253),
			Status:   boundedString(node.Status, 32),
			Error:    boundedString(node.Error, 1024),
		}
		if len(node.Results) > 256 {
			return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "aggregate node has too many results")
		}
		for _, item := range node.Results {
			metrics, metricsErr := boundedPrimusBenchMetrics(item.Metrics)
			if metricsErr != nil {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, metricsErr.Error())
			}
			if item.LogPath != "" && (strings.Contains(item.LogPath, "..") || !strings.HasPrefix(item.LogPath, commonprimusbench.ResultsRoot()+"/")) {
				return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "aggregate result log path is invalid")
			}
			view.Results = append(view.Results, primusBenchResultView{
				Name: boundedString(item.Name, 128), Suite: boundedString(item.Suite, 32), Status: boundedString(item.Status, 32),
				Summary: boundedString(item.Summary, 2048), Metrics: metrics, LogPath: boundedString(item.LogPath, 2048),
				StartedAt: boundedString(item.StartedAt, 64), FinishedAt: boundedString(item.FinishedAt, 64),
			})
		}
		result = append(result, view)
	}
	return result, nil
}

func aggregateGroupValues(value any) []map[string]any {
	// Normalization builds this typed slice in memory, while JSON decoding
	// produces []any. Both represent the same group list.
	if groups, ok := value.([]map[string]any); ok {
		return groups
	}
	items, ok := value.([]any)
	if !ok {
		return nil
	}
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if group, ok := item.(map[string]any); ok {
			result = append(result, group)
		}
	}
	return result
}

func mapAggregateValue(value any) map[string]any {
	result, _ := value.(map[string]any)
	return result
}

func stringAggregateValue(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case json.Number:
		return typed.String()
	default:
		return ""
	}
}

func inferAggregateNodesPerGroup(groups []map[string]any) string {
	if len(groups) == 0 {
		return ""
	}
	count := 0
	for index, group := range groups {
		nodes := group["nodes"]
		if nodes == nil {
			nodes = group["expectedNodes"]
		}
		items, ok := nodes.([]any)
		if !ok || len(items) == 0 {
			return ""
		}
		if index == 0 {
			count = len(items)
		} else if count != len(items) {
			return ""
		}
	}
	if count == 1 || count == 2 || count == 4 {
		return fmt.Sprintf("%d", count)
	}
	return "all"
}

func aggregateModelStatus(model map[string]any) string {
	groups := aggregateGroupValues(model["groups"])
	worst := "HEALTHY"
	worstSeverity := 0
	for _, group := range groups {
		status := strings.ToUpper(strings.TrimSpace(stringAggregateValue(group["status"])))
		if status == "" {
			status = "FAILED"
		}
		severity := 5
		switch status {
		case "SUCCESS", "HEALTHY":
			severity = 0
		case "SKIPPED":
			severity = 0
		case "UNRATED":
			severity = 2
		case "WARNING":
			severity = 3
		case "NOT_PRODUCED":
			severity = 4
		}
		if severity > worstSeverity {
			worstSeverity = severity
			worst = status
		}
	}
	return worst
}

func sanitizePrimusBenchAggregateValue(value any, depth int, key string) (any, error) {
	if depth > 9 {
		return nil, fmt.Errorf("PrimusBench aggregate is too deeply nested")
	}
	switch typed := value.(type) {
	case nil, bool, json.Number:
		return typed, nil
	case string:
		if len(typed) > 2048 {
			return nil, fmt.Errorf("PrimusBench aggregate string is too long")
		}
		lowerKey := strings.ToLower(key)
		if typed != "" && strings.Contains(lowerKey, "path") &&
			(!strings.HasPrefix(typed, commonprimusbench.ResultsRoot()+"/") || strings.Contains(typed, "..")) {
			return nil, fmt.Errorf("PrimusBench aggregate path is invalid")
		}
		return typed, nil
	case []any:
		if len(typed) > 256 {
			return nil, fmt.Errorf("PrimusBench aggregate array is too large")
		}
		for index, item := range typed {
			if _, err := sanitizePrimusBenchAggregateValue(item, depth+1, fmt.Sprintf("%s[%d]", key, index)); err != nil {
				return nil, err
			}
		}
		return typed, nil
	case map[string]any:
		if len(typed) > 64 {
			return nil, fmt.Errorf("PrimusBench aggregate object is too large")
		}
		for itemKey, item := range typed {
			if len(itemKey) > 128 {
				return nil, fmt.Errorf("PrimusBench aggregate key is too long")
			}
			if _, err := sanitizePrimusBenchAggregateValue(item, depth+1, itemKey); err != nil {
				return nil, err
			}
		}
		return typed, nil
	default:
		return nil, fmt.Errorf("unsupported PrimusBench aggregate value")
	}
}

func decodeLegacyPrimusBenchReport(payload []byte, pointer primusBenchPointer) (*primusBenchRawReport, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	report := &primusBenchRawReport{}
	if err := decoder.Decode(report); err != nil {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "failed to decode legacy PrimusBench report")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "legacy PrimusBench report contains trailing JSON")
	}
	if report.SchemaVersion != "primusbench.result" || report.SchemaVersion != pointer.SchemaVersion ||
		report.JobUID != pointer.JobUID || report.AttemptID != pointer.AttemptID {
		return nil, primusBenchArtifactError(http.StatusUnprocessableEntity, "legacy PrimusBench report identity mismatch")
	}
	return report, nil
}

func decodePrimusBenchReport(payload []byte, pointer primusBenchPointer, workspace string) (*primusBenchRawReport, string, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	report := &primusBenchRawReport{}
	if err := decoder.Decode(report); err != nil {
		return nil, "", primusBenchArtifactError(http.StatusUnprocessableEntity, "failed to decode PrimusBench report")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, "", primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench report contains trailing JSON")
	}
	if !isSupportedPrimusBenchResultSchema(report.SchemaVersion) || report.SchemaVersion != pointer.SchemaVersion || report.Workspace != workspace || report.JobUID != pointer.VerifiedJobUID ||
		report.ExecutionAttemptID != pointer.VerifiedAttemptID || report.RunEpoch != pointer.VerifiedRunEpoch {
		return nil, "", primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench report identity mismatch")
	}
	trust, err := verifyPrimusBenchSignature(payload, report.Signature)
	if err != nil {
		return nil, "", err
	}
	return report, trust, nil
}

func verifyPrimusBenchSignature(payload, rawSignature []byte) (string, error) {
	if len(bytes.TrimSpace(rawSignature)) == 0 || bytes.Equal(bytes.TrimSpace(rawSignature), []byte("null")) {
		return "unsigned", nil
	}
	var signature struct{ Algorithm, Value string }
	if json.Unmarshal(rawSignature, &signature) != nil || signature.Algorithm != "HMAC-SHA256" || len(signature.Value) != sha256.Size*2 {
		return "", primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench report signature")
	}
	keyPath := strings.TrimSpace(os.Getenv(primusBenchReportKeyEnv))
	if keyPath == "" {
		return "unverified-signature", nil
	}
	key, err := os.ReadFile(keyPath)
	if err != nil || len(key) < 32 {
		return "", commonerrors.NewInternalError("PrimusBench report verification key is unavailable")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var canonical map[string]any
	if err = decoder.Decode(&canonical); err != nil {
		return "", primusBenchArtifactError(http.StatusUnprocessableEntity, "invalid PrimusBench report")
	}
	delete(canonical, "signature")
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err = encoder.Encode(canonical); err != nil {
		return "", err
	}
	expected := hmac.New(sha256.New, key)
	expected.Write(bytes.TrimSuffix(buffer.Bytes(), []byte("\n")))
	actual, err := hex.DecodeString(signature.Value)
	if err != nil || !hmac.Equal(actual, expected.Sum(nil)) {
		return "", primusBenchArtifactError(http.StatusUnprocessableEntity, "PrimusBench report signature verification failed")
	}
	return "verified", nil
}

func boundedPrimusBenchMetrics(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	if len(raw) > 8*1024 {
		return nil, fmt.Errorf("PrimusBench metrics exceed 8 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil || len(value) > 64 {
		return nil, fmt.Errorf("PrimusBench metrics are invalid")
	}
	if _, err := sanitizePrimusBenchMetric(value, 0); err != nil {
		return nil, err
	}
	return value, nil
}

func sanitizePrimusBenchMetric(value any, depth int) (any, error) {
	if depth > 3 {
		return nil, fmt.Errorf("PrimusBench metrics are too deeply nested")
	}
	switch typed := value.(type) {
	case nil, bool, json.Number:
		return typed, nil
	case string:
		if len(typed) > 256 {
			return nil, fmt.Errorf("PrimusBench metric string is too long")
		}
		return typed, nil
	case []any:
		if len(typed) > 64 {
			return nil, fmt.Errorf("PrimusBench metric array is too large")
		}
		for _, item := range typed {
			if _, err := sanitizePrimusBenchMetric(item, depth+1); err != nil {
				return nil, err
			}
		}
		return typed, nil
	case map[string]any:
		if len(typed) > 64 {
			return nil, fmt.Errorf("PrimusBench metric object is too large")
		}
		for key, item := range typed {
			if len(key) > 128 {
				return nil, fmt.Errorf("PrimusBench metric key is too long")
			}
			if _, err := sanitizePrimusBenchMetric(item, depth+1); err != nil {
				return nil, err
			}
		}
		return typed, nil
	default:
		return nil, fmt.Errorf("PrimusBench metric type is unsupported")
	}
}

func decodePrimusBenchEnv(job *dbclient.OpsJob) map[string]string {
	result := map[string]string{}
	_ = json.Unmarshal([]byte(dbutils.ParseNullString(job.Env)), &result)
	return result
}

func requestedPrimusBenchSuites(env map[string]string) ([]string, bool) {
	raw, ok := env["PRIMUSBENCH_SUITES"]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	set := map[string]bool{}
	for _, suite := range strings.Split(raw, ",") {
		suite = strings.ToLower(strings.TrimSpace(suite))
		if suite == "full" {
			for _, item := range []string{"health", "compute", "network", "storage"} {
				set[item] = true
			}
			if strings.TrimSpace(env["MODEL_CASE"]) != "" {
				set["model"] = true
			}
			continue
		}
		if _, valid := primusBenchSuites[suite]; valid {
			set[suite] = true
		}
	}
	order := []string{"health", "compute", "network", "storage", "model"}
	result := make([]string, 0, len(set))
	for _, suite := range order {
		if set[suite] {
			result = append(result, suite)
		}
	}
	return result, len(result) > 0
}

func pointerFromDBJob(job *dbclient.OpsJob) (primusBenchPointer, bool) {
	var outputs []v1.Parameter
	if json.Unmarshal([]byte(dbutils.ParseNullString(job.Outputs)), &outputs) != nil {
		return primusBenchPointer{}, false
	}
	return pointerFromParameters(outputs)
}

func aggregateFromDBJob(job *dbclient.OpsJob) (map[string]any, bool) {
	var outputs []v1.Parameter
	if json.Unmarshal([]byte(dbutils.ParseNullString(job.Outputs)), &outputs) != nil {
		return nil, false
	}
	return aggregateFromParameters(outputs)
}

func aggregateFromParameters(outputs []v1.Parameter) (map[string]any, bool) {
	for _, output := range outputs {
		if output.Name != "result" || len(output.Value) > 64*1024 {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(output.Value))
		decoder.UseNumber()
		var value map[string]any
		if decoder.Decode(&value) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			continue
		}
		if !isSupportedPrimusBenchResultSchema(stringAggregateValue(value["schemaVersion"])) {
			continue
		}
		if len(aggregateGroupValues(value["groups"])) == 0 {
			if model, ok := value["model"].(map[string]any); !ok || len(aggregateGroupValues(model["groups"])) == 0 {
				continue
			}
		}
		return value, true
	}
	return nil, false
}

func sameAggregateIdentity(left, right map[string]any) bool {
	for _, key := range []string{"jobUID", "attemptID"} {
		leftValue, rightValue := stringAggregateValue(left[key]), stringAggregateValue(right[key])
		if leftValue != "" && rightValue != "" && leftValue != rightValue {
			return false
		}
	}
	return true
}

func pointerFromParameters(outputs []v1.Parameter) (primusBenchPointer, bool) {
	for _, output := range outputs {
		if output.Name != "result" {
			continue
		}
		var pointer primusBenchPointer
		if json.Unmarshal([]byte(output.Value), &pointer) == nil && isSupportedPrimusBenchResultSchema(pointer.SchemaVersion) &&
			((pointer.Trust == "controller-verified-identity" && pointer.VerifiedJobUID != "" && pointer.VerifiedReportPath != "") ||
				(pointer.Trust == "legacy-complete" && pointer.ReportPath != "")) {
			return pointer, true
		}
	}
	return primusBenchPointer{}, false
}

func sameVerifiedPointer(left, right primusBenchPointer) bool {
	return left.VerifiedJobUID == right.VerifiedJobUID && left.VerifiedAttemptID == right.VerifiedAttemptID &&
		left.VerifiedRunEpoch == right.VerifiedRunEpoch && left.VerifiedReportPath == right.VerifiedReportPath
}

func dbOpsJobTerminal(job *dbclient.OpsJob) bool {
	phase := dbutils.ParseNullString(job.Phase)
	return phase == string(v1.OpsJobSucceeded) || phase == string(v1.OpsJobFailed)
}

func boundedString(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func validPrimusBenchPathSegment(value string) bool {
	if value == "" || len(value) > 128 || value == "." || value == ".." {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '-' || char == '.' {
			continue
		}
		return false
	}
	return true
}

func primusBenchArtifactError(code int, message string) error {
	reason := metav1.StatusReason("InvalidPrimusBenchReport")
	return &apierrors.StatusError{ErrStatus: metav1.Status{
		Status: metav1.StatusFailure, Code: int32(code), Reason: reason, Message: message,
		Details: &metav1.StatusDetails{Group: "hygon.com", Kind: "PrimusBenchReport"},
	}}
}

// Stable ordering is useful to callers that render arbitrary metric keys.
func sortedPrimusBenchMetricKeys(metrics map[string]any) []string {
	keys := make([]string, 0, len(metrics))
	for key := range metrics {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
