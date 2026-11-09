package ops_job

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/utils/pointer"
	ctrlruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
)

const primusBenchDefaultModelImageEnv = "PRIMUSBENCH_DEFAULT_MODEL_IMAGE"

// The site default applies only to model groups; explicit user images win.
func primusBenchSelectedModelImage(job *v1.OpsJob) string {
	if custom := strings.TrimSpace(job.Spec.Env["PRIMUSBENCH_MODEL_IMAGE"]); custom != "" {
		return custom
	}
	return strings.TrimSpace(os.Getenv(primusBenchDefaultModelImageEnv))
}

func primusBenchWorkspaceProjectionFingerprint(job *v1.OpsJob, workspace *v1.Workspace) (string, error) {
	type projectedVolume struct{ root, raw string }
	volumes := make([]projectedVolume, 0, len(workspace.Spec.Volumes))
	for _, volume := range workspace.Spec.Volumes {
		root := path.Clean(volume.MountPath)
		if strings.HasPrefix(root, "/") && root != "/" {
			raw, err := json.Marshal(volume)
			if err != nil {
				return "", err
			}
			volumes = append(volumes, projectedVolume{root: root, raw: string(raw)})
		}
	}
	inputs := []string{job.Spec.Env["MODEL_DATASET_PATH"], job.Spec.Env["MODEL_TOKENIZER_PATH"], job.Spec.Env["MODEL_CHECKPOINT_PATH"]}
	if job.Spec.Env["MODEL_SOURCE"] == "script" {
		inputs = append(inputs, job.Spec.Env["MODEL_SCRIPT_PATH"])
	}
	selected := map[string]struct{}{}
	for _, value := range inputs {
		best := -1
		matches := make([]projectedVolume, 0, 1)
		for _, volume := range volumes {
			if value != volume.root && !strings.HasPrefix(value, volume.root+"/") {
				continue
			}
			if len(volume.root) > best {
				best, matches = len(volume.root), []projectedVolume{volume}
			} else if len(volume.root) == best {
				matches = append(matches, volume)
			}
		}
		if len(matches) == 0 {
			return "", fmt.Errorf("model path %q is no longer projected by the workspace", value)
		}
		for _, match := range matches[1:] {
			if match.raw != matches[0].raw {
				return "", fmt.Errorf("model path %q has an ambiguous workspace projection", value)
			}
		}
		selected[matches[0].root+"|"+matches[0].raw] = struct{}{}
	}
	identities := make([]string, 0, len(selected))
	for identity := range selected {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	digest := sha256.Sum256([]byte(strings.Join(identities, "\n")))
	return fmt.Sprintf("%x", digest[:]), nil
}

const (
	primusBenchGroupLabel             = "primus-safe.io/primusbench-group"
	primusBenchRoleLabel              = "primus-safe.io/primusbench-role"
	primusBenchGroupAttemptAnnotation = "primus-safe.io/primusbench-group-attempt"
	primusBenchGroupIDEnv             = "PRIMUSBENCH_GROUP_ID"
	primusBenchGroupRoleEnv           = "PRIMUSBENCH_GROUP_ROLE"
	primusBenchGroupNodesEnv          = "PRIMUSBENCH_GROUP_NODES"
	primusBenchWorldSizeEnv           = "PRIMUSBENCH_WORLD_SIZE"
	primusBenchGroupOutputEnv         = "PRIMUSBENCH_GROUP_OUTPUT_DIR"
	primusBenchResultRootSingularEnv  = "PRIMUSBENCH_RESULT_ROOT"
	primusBenchModelOutputEnv         = "MODEL_OUTPUT_PATH"
	primusBenchProtocolAnnotation     = "primus-safe.io/primusbench-protocol"
	primusBenchProtocol               = "primusbench.execution"
	primusBenchDispatchGenerationEnv  = "PRIMUSBENCH_DISPATCH_GENERATION"
	primusBenchDispatchTokenEnv       = "PRIMUSBENCH_DISPATCH_TOKEN"
)

type primusBenchWorkloadSpec struct {
	ID        string
	Role      string
	Nodes     []string
	WorldSize int
	Suites    []string
}

type primusBenchAggregateGroup struct {
	ID                 string   `json:"groupId"`
	Role               string   `json:"role"`
	Nodes              []string `json:"nodes"`
	WorldSize          int      `json:"worldSize"`
	Status             string   `json:"status"`
	Error              string   `json:"error,omitempty"`
	Errors             []string `json:"errors,omitempty"`
	MissingNodes       []string `json:"missingNodes,omitempty"`
	ExitNodes          []string `json:"exitNodes,omitempty"`
	Throughput         *float64 `json:"throughput,omitempty"`
	Unit               string   `json:"unit,omitempty"`
	DurationSeconds    *float64 `json:"durationSeconds,omitempty"`
	AttemptID          string   `json:"attemptID,omitempty"`
	RunEpoch           string   `json:"runEpoch,omitempty"`
	VerifiedJobUID     string   `json:"verifiedJobUID,omitempty"`
	VerifiedAttemptID  string   `json:"verifiedAttemptID,omitempty"`
	VerifiedRunEpoch   string   `json:"verifiedRunEpoch,omitempty"`
	ReportPath         string   `json:"reportPath,omitempty"`
	VerifiedReportPath string   `json:"verifiedReportPath,omitempty"`
	FinishedAt         string   `json:"finishedAt,omitempty"`
	Trust              string   `json:"trust,omitempty"`
	SignaturePresent   bool     `json:"signaturePresent,omitempty"`
}

type primusBenchAggregateResult struct {
	SchemaVersion    string                      `json:"schemaVersion"`
	JobUID           string                      `json:"jobUID"`
	AttemptID        string                      `json:"attemptID,omitempty"`
	Status           string                      `json:"status"`
	Trust            string                      `json:"trust"`
	ReportPath       string                      `json:"reportPath,omitempty"`
	FinishedAt       string                      `json:"finishedAt,omitempty"`
	SignaturePresent bool                        `json:"signaturePresent,omitempty"`
	SkippedNodes     []string                    `json:"skippedNodes,omitempty"`
	NodesPerGroup    string                      `json:"nodesPerGroup,omitempty"`
	NodeGroupMode    string                      `json:"nodeGroupMode,omitempty"`
	Groups           []primusBenchAggregateGroup `json:"groups"`
}

func isGuidedPrimusBenchJob(job *v1.OpsJob) bool {
	return job != nil && v1.GetAnnotation(job, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr
}

func isGuidedPrimusBenchWorkload(workload *v1.Workload) bool {
	return isPreflightWorkload(workload) &&
		v1.GetAnnotation(workload, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr
}

// Group orchestration is enabled for guided PrimusBench jobs that execute a
// model suite.  Checks-only jobs continue to use a single workload.
func isGroupedPrimusBenchJob(job *v1.OpsJob) bool {
	// A model request is orchestrated as one checks workload plus one model
	// workload per normalized group. The parent OpsJob remains the user-facing
	// lifecycle and aggregates all child workloads.
	return isGuidedPrimusBenchJob(job) && primusBenchModelRequested(job) &&
		len(primusBenchPlan(job).Groups) > 0
}

func isGroupedPrimusBenchWorkload(workload *v1.Workload) bool {
	return isGuidedPrimusBenchWorkload(workload) &&
		workload.Labels[primusBenchGroupLabel] != ""
}

func primusBenchModelRequested(job *v1.OpsJob) bool {
	if strings.TrimSpace(job.Spec.Env["MODEL_CASE"]) != "" || strings.TrimSpace(job.Spec.Env["MODEL_SCRIPT_PATH"]) != "" {
		return true
	}
	for _, raw := range strings.Split(job.Spec.Env["PRIMUSBENCH_SUITES"], ",") {
		if strings.EqualFold(strings.TrimSpace(raw), "model") {
			return true
		}
	}
	return false
}

func primusBenchJobNodes(job *v1.OpsJob) []string {
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, input := range job.Spec.Inputs {
		if input.Name != v1.ParameterNode {
			continue
		}
		node := strings.TrimSpace(input.Value)
		if node == "" {
			continue
		}
		if _, ok := seen[node]; ok {
			continue
		}
		seen[node] = struct{}{}
		result = append(result, node)
	}
	return result
}

func primusBenchPlan(job *v1.OpsJob) commonprimusbench.Plan {
	plan := commonprimusbench.Plan{
		SchemaVersion: commonprimusbench.GroupPlanSchemaVersion,
		NodesPerGroup: commonprimusbench.DefaultNodesPerGroup,
		Mode:          "auto",
	}
	if raw := strings.TrimSpace(job.Spec.Env[commonprimusbench.EnvGroupPlan]); raw != "" {
		if json.Unmarshal([]byte(raw), &plan) == nil && plan.SchemaVersion == commonprimusbench.GroupPlanSchemaVersion && len(plan.Groups) > 0 {
			return plan
		}
	}
	nodes := primusBenchJobNodes(job)
	sort.Strings(nodes)
	plan.Groups = []commonprimusbench.Group{{ID: "group-1", Nodes: nodes, WorldSize: len(nodes)}}
	if job.Spec.Resource != nil {
		if raw := strings.TrimSpace(job.Spec.Resource.GPU); raw != "" {
			if devices, err := strconv.Atoi(raw); err == nil && devices > 0 {
				plan.Groups[0].WorldSize = len(nodes) * devices
			}
		}
	}
	return plan
}

func primusBenchSuiteList(job *v1.OpsJob) []string {
	rawSuites := strings.Split(job.Spec.Env["PRIMUSBENCH_SUITES"], ",")
	hasFull := false
	for _, raw := range rawSuites {
		if strings.EqualFold(strings.TrimSpace(raw), "full") {
			hasFull = true
			break
		}
	}
	if hasFull && !primusBenchModelRequested(job) {
		return []string{"full"}
	}
	set := map[string]bool{}
	for _, raw := range rawSuites {
		suite := strings.ToLower(strings.TrimSpace(raw))
		if suite == "full" {
			for _, item := range []string{"health", "compute", "network", "storage"} {
				set[item] = true
			}
			if primusBenchModelRequested(job) {
				set["model"] = true
			}
			continue
		}
		if suite != "" {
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
	return result
}

func primusBenchWorkloadSpecs(job *v1.OpsJob) []primusBenchWorkloadSpec {
	nodes := primusBenchJobNodes(job)
	suites := primusBenchSuiteList(job)
	modelRequested := primusBenchModelRequested(job) || containsSuite(suites, "model")
	if !modelRequested {
		return []primusBenchWorkloadSpec{{ID: "all", Role: "checks", Nodes: nodes,
			WorldSize: primusBenchWorldSize(nodes, job), Suites: suites}}
	}

	// Checks run once across the selected nodes. Model execution is split into
	// independent Workloads below so each group receives local rank 0..N-1.
	checks := make([]string, 0, len(suites))
	for _, suite := range suites {
		if suite != "model" {
			checks = append(checks, suite)
		}
	}
	specs := make([]primusBenchWorkloadSpec, 0, len(primusBenchPlan(job).Groups)+1)
	if len(checks) > 0 {
		specs = append(specs, primusBenchWorkloadSpec{
			ID: "checks", Role: "checks", Nodes: nodes,
			WorldSize: primusBenchWorldSize(nodes, job), Suites: checks,
		})
	}
	for _, group := range primusBenchPlan(job).Groups {
		groupNodes := append([]string(nil), group.Nodes...)
		specs = append(specs, primusBenchWorkloadSpec{
			ID: group.ID, Role: "model", Nodes: groupNodes,
			WorldSize: group.WorldSize, Suites: []string{"model"},
		})
	}
	return specs
}

func containsSuite(suites []string, want string) bool {
	for _, suite := range suites {
		if strings.EqualFold(suite, want) {
			return true
		}
	}
	return false
}

func primusBenchWorldSize(nodes []string, job *v1.OpsJob) int {
	devices, err := strconv.Atoi(strings.TrimSpace(job.Spec.Resource.GPU))
	if err != nil || devices <= 0 {
		return len(nodes)
	}
	return len(nodes) * devices
}

func primusBenchWorkloadName(parent string, specs []primusBenchWorkloadSpec, index int) string {
	if len(specs) == 1 || index == 0 {
		return parent
	}
	suffix := strings.ToLower(specs[index].Role + "-" + strings.TrimPrefix(specs[index].ID, "group-"))
	base := strings.TrimSuffix(parent, "-")
	maxBase := 63 - len(suffix) - 1
	if maxBase < 1 {
		maxBase = 1
	}
	if len(base) > maxBase {
		base = strings.TrimSuffix(base[:maxBase], "-")
	}
	name := base + "-" + suffix
	if len(name) > 63 {
		name = name[:63]
	}
	return name
}

func copyStringMap(source map[string]string) map[string]string {
	if source == nil {
		return map[string]string{}
	}
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func primusBenchWorkloadTimeout(job *v1.OpsJob, spec primusBenchWorkloadSpec) int {
	fallback := 600
	if strings.EqualFold(spec.Role, "model") {
		fallback = 1200
	}
	keys := map[string]string{
		"health":  "PRIMUSBENCH_HEALTH_TIMEOUT_SECONDS",
		"network": "PRIMUSBENCH_NETWORK_TIMEOUT_SECONDS",
		"compute": "PRIMUSBENCH_COMPUTE_TIMEOUT_SECONDS",
		"storage": "PRIMUSBENCH_STORAGE_TIMEOUT_SECONDS",
		"model":   "PRIMUSBENCH_MODEL_TIMEOUT_SECONDS",
	}
	maxSeconds := 0
	for _, suite := range spec.Suites {
		key := keys[suite]
		value, err := strconv.Atoi(strings.TrimSpace(job.Spec.Env[key]))
		if err == nil && value > maxSeconds {
			maxSeconds = value
		}
	}
	if maxSeconds > 0 {
		return maxSeconds
	}
	return fallback
}

func (r *PreflightJobReconciler) buildPrimusBenchWorkload(ctx context.Context, job *v1.OpsJob, spec primusBenchWorkloadSpec, name string, multi bool) (*v1.Workload, error) {
	if spec.Role == "model" {
		workspace := &v1.Workspace{}
		if err := r.Get(ctx, client.ObjectKey{Name: v1.GetWorkspaceId(job)}, workspace); err != nil {
			return nil, err
		}
		fingerprint, err := primusBenchWorkspaceProjectionFingerprint(job, workspace)
		if err != nil {
			return nil, err
		}
		if fingerprint != job.Spec.Env["PRIMUSBENCH_WORKSPACE_PROJECTION_SHA256"] {
			return nil, fmt.Errorf("workspace projection changed after PrimusBench admission")
		}
	}
	executionJob := job.DeepCopy()
	if len(spec.Nodes) == 0 {
		return nil, fmt.Errorf("PrimusBench workload has no execution nodes")
	}
	executionJob.Spec.Inputs = make([]v1.Parameter, 0, len(spec.Nodes))
	for _, node := range spec.Nodes {
		executionJob.Spec.Inputs = append(executionJob.Spec.Inputs, v1.Parameter{Name: v1.ParameterNode, Value: node})
	}
	if executionJob.Spec.Resource == nil || executionJob.Spec.Image == nil || executionJob.Spec.EntryPoint == nil {
		return nil, fmt.Errorf("PrimusBench workload has incomplete execution shape")
	}
	resourceCopy := *executionJob.Spec.Resource
	resourceCopy.Replica = len(spec.Nodes)
	executionJob.Spec.Resource = &resourceCopy
	executionJob.Spec.Env = copyStringMap(job.Spec.Env)
	executionJob.Spec.Env["NNODES"] = strconv.Itoa(len(spec.Nodes))
	executionJob.Spec.Env["PRIMUSBENCH_MPI_HOSTS"] = strings.Join(spec.Nodes, ",")
	executionJob.Spec.Env["PRIMUSBENCH_MPI_LAUNCHER_HOST"] = spec.Nodes[0]
	executionJob.Spec.Env["PRIMUSBENCH_MPI_DEFAULT_SLOTS"] = "8"
	executionJob.Spec.Env["PRIMUSBENCH_HOST_SSH_USER"] = "zhaoyu"
	executionJob.Spec.Env["PRIMUSBENCH_HOST_SSH_SECRET"] = "primus-safe-ssh-proxy"
	executionJob.Spec.Hostpath = append([]string(nil), job.Spec.Hostpath...)
	if spec.Role == "model" {
		executionJob.Spec.Env["PRIMUSBENCH_SUITES"] = "model"
		executionJob.Spec.Env["ENABLE_STRESS"] = "false"
	} else {
		// Keep the model fields on the workload for the trusted owner projection;
		// the explicit suite list prevents the runtime from executing model work
		// in this all-node checks workload.
		executionJob.Spec.Env["PRIMUSBENCH_SUITES"] = strings.Join(spec.Suites, ",")
		executionJob.Spec.Env["ENABLE_STRESS"] = strconv.FormatBool(spec.ID == "stress")
	}
	v1.SetAnnotation(executionJob, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
	workload, err := r.generatePreflightWorkload(ctx, executionJob)
	if err != nil {
		return nil, err
	}
	v1.SetAnnotation(workload, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
	workload.Name = name
	// Every guided PrimusBench workload carries its role. The single
	// workload checks path (health/network/storage/compute without model)
	// is still the host-check container and must retain privileged/host PID
	// security just like the multi-group checks workload.
	if workload.Labels == nil {
		workload.Labels = map[string]string{}
	}
	workload.Labels[primusBenchRoleLabel] = spec.Role
	if multi {
		workload.Labels[primusBenchGroupLabel] = spec.ID
	}
	if workload.Annotations == nil {
		workload.Annotations = map[string]string{}
	}
	workload.Annotations[primusBenchProtocolAnnotation] = primusBenchProtocol
	if multi {
		workload.Annotations[primusBenchGroupAttemptAnnotation] = spec.ID
	}
	baseAttempt := workload.Spec.Env["PRIMUSBENCH_ATTEMPT_ID"]
	executionAttempt := baseAttempt
	if multi && spec.Role == "model" {
		executionAttempt = baseAttempt + "-" + spec.ID
	}
	workload.Annotations[primusBenchAttemptAnnotation] = executionAttempt
	workload.Spec.Env = copyStringMap(workload.Spec.Env)
	workload.Spec.Env["PRIMUSBENCH_EXECUTION_PROTOCOL"] = primusBenchProtocol
	workload.Spec.Env[primusBenchDispatchGenerationEnv] = "1"
	workload.Spec.Env[primusBenchDispatchTokenEnv] = fmt.Sprintf("%s-%s-1", job.UID, spec.ID)
	workload.Spec.Env["PRIMUSBENCH_RUNTIME_IMAGE"] = *job.Spec.Image
	workload.Spec.Env["PRIMUSBENCH_ATTEMPT_ID"] = executionAttempt
	if multi && spec.Role == "model" {
		workload.Spec.Env[primusBenchGroupIDEnv] = spec.ID
		workload.Spec.Env[primusBenchGroupRoleEnv] = spec.Role
		nodeJSON, _ := json.Marshal(spec.Nodes)
		workload.Spec.Env[primusBenchGroupNodesEnv] = string(nodeJSON)
		// The runtime report is scoped to this Workload. Keep its model-group
		// view as a nested one-group list; the parent controller owns the full
		// multi-group aggregate.
		if modelGroups, marshalErr := json.Marshal([][]string{append([]string(nil), spec.Nodes...)}); marshalErr == nil {
			workload.Spec.Env["PRIMUSBENCH_MODEL_NODE_GROUPS"] = string(modelGroups)
		}
		workload.Spec.Env[primusBenchWorldSizeEnv] = strconv.Itoa(spec.WorldSize)
		// Some released benchmark images use the singular spelling while the
		// controller's canonical contract uses the plural spelling.
		workload.Spec.Env[primusBenchResultRootSingularEnv] = primusBenchResultsRoot
	}
	workload.Spec.Env["NNODES"] = strconv.Itoa(len(spec.Nodes))
	workload.Spec.Env["PRIMUSBENCH_MPI_HOSTS"] = strings.Join(spec.Nodes, ",")
	workload.Spec.Env["PRIMUSBENCH_MPI_LAUNCHER_HOST"] = spec.Nodes[0]
	if multi && spec.Role == "model" {
		port := primusBenchPortBase + int(crc32.ChecksumIEEE([]byte(string(job.UID)+":"+spec.ID))%primusBenchPortCount)
		workload.Spec.Env["PRIMUSBENCH_PERFTEST_PORT"] = strconv.Itoa(port)
	}
	if containsSuite(spec.Suites, "model") {
		if customImage := primusBenchSelectedModelImage(job); customImage != "" {
			for index := range workload.Spec.Images {
				workload.Spec.Images[index] = customImage
			}
			workload.Spec.Env["PRIMUSBENCH_CUSTOM_MODEL_IMAGE"] = "true"
			workload.Spec.Env["PRIMUSBENCH_MODEL_IMAGE"] = customImage
		}
		groupDir := fmt.Sprintf("%s/%s/%s/groups/%s/%s", primusBenchResultsRoot, workload.Spec.Workspace, job.UID, spec.ID, executionAttempt)
		workload.Spec.Env[primusBenchGroupOutputEnv] = groupDir
		workload.Spec.Env[primusBenchModelOutputEnv] = groupDir + "/checkpoints"
		v1.SetAnnotation(workload, v1.RequireNodeSpreadAnnotation, v1.TrueStr)
	}
	workload.Spec.Timeout = pointer.Int(primusBenchWorkloadTimeout(job, spec))
	return workload, nil
}

func primusBenchStatusSeverity(status string) int {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "FAILED":
		return 7
	case "TIMEOUT":
		return 6
	case "STOPPED":
		return 5
	case "WARNING":
		return 3
	case "UNRATED":
		return 2
	case "SKIPPED":
		// Automatic grouping may leave a short tail intentionally untrained;
		// skipped nodes must not worsen the parent task status.
		return 0
	case "SUCCESS", "HEALTHY":
		return 0
	default:
		return 5
	}
}

func primusBenchAggregateStatus(groups []primusBenchAggregateGroup) string {
	worst := "SUCCESS"
	severity := 0
	for _, group := range groups {
		if current := primusBenchStatusSeverity(group.Status); current > severity {
			severity = current
			worst = strings.ToUpper(group.Status)
		}
	}
	if worst == "SUCCESS" {
		return "HEALTHY"
	}
	return worst
}

func (r *PreflightJobReconciler) summarizePrimusBenchWorkload(ctx context.Context, workload *v1.Workload, spec primusBenchWorkloadSpec, forceFailed bool) primusBenchAggregateGroup {
	group := primusBenchAggregateGroup{ID: spec.ID, Role: spec.Role, Nodes: append([]string(nil), spec.Nodes...), WorldSize: spec.WorldSize}
	expectedNodes := append([]string(nil), commonworkload.GetSpecifiedNodes(workload)...)
	sort.Strings(expectedNodes)
	message := r.getWorkloadCompletionMessage(ctx, workload)
	if message != "" {
		var raw struct {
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
			GroupID            string   `json:"groupId"`
			GroupNodes         []string `json:"groupNodes"`
			WorldSize          int      `json:"worldSize"`
			Throughput         *float64 `json:"throughput"`
			Unit               string   `json:"unit"`
			DurationSeconds    *float64 `json:"durationSeconds"`
		}
		if json.Unmarshal([]byte(message), &raw) == nil {
			rawNodes := append([]string(nil), raw.GroupNodes...)
			sort.Strings(rawNodes)
			if raw.GroupID != "" && raw.GroupID != spec.ID {
				group.Error = "sentinel group identity mismatch"
				group.Status = "FAILED"
			} else if len(rawNodes) > 0 && !samePrimusBenchNodes(rawNodes, expectedNodes) {
				group.Error = "sentinel group node identity mismatch"
				group.Status = "FAILED"
			} else if raw.WorldSize > 0 && raw.WorldSize != spec.WorldSize {
				group.Error = "sentinel world size mismatch"
				group.Status = "FAILED"
			} else {
				group.Status, group.Error, group.Errors = raw.Status, raw.Error, boundedPrimusBenchErrors(raw.Errors)
				group.MissingNodes, group.ExitNodes = boundedPrimusBenchNodes(raw.MissingNodes), boundedPrimusBenchNodes(raw.ExitNodes)
				group.AttemptID, group.RunEpoch = raw.AttemptID, raw.RunEpoch
				group.VerifiedJobUID, group.VerifiedAttemptID, group.VerifiedRunEpoch = raw.VerifiedJobUID, raw.VerifiedAttemptID, raw.VerifiedRunEpoch
				group.ReportPath, group.VerifiedReportPath, group.FinishedAt = raw.ReportPath, raw.VerifiedReportPath, raw.FinishedAt
				group.Trust, group.SignaturePresent = raw.Trust, raw.SignaturePresent
				group.Throughput, group.Unit, group.DurationSeconds = raw.Throughput, boundedPrimusBenchString(raw.Unit, 64), raw.DurationSeconds
			}
		}
	}
	if group.Status == "" {
		if forceFailed || workload.Status.Phase != v1.WorkloadSucceeded {
			group.Status = "FAILED"
			if workload.Status.Message != "" {
				group.Error = workload.Status.Message
			} else {
				group.Error = "workload ended without a PrimusBench sentinel"
			}
		} else {
			group.Status = "HEALTHY"
		}
	}
	if group.Status == "FAILED" && len(group.MissingNodes) == 0 && strings.TrimSpace(group.ReportPath) == "" {
		// A failed workload may still have a complete per-node report (for
		// example a health check failure). Only mark nodes missing when no
		// report artifact was produced at all.
		group.MissingNodes = append([]string(nil), spec.Nodes...)
	}
	return group
}

func samePrimusBenchNodes(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func boundedPrimusBenchErrors(values []string) []string {
	if len(values) > 32 {
		values = values[:32]
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, boundedPrimusBenchString(value, 512))
	}
	return result
}

func boundedPrimusBenchNodes(values []string) []string {
	if len(values) > 64 {
		values = values[:64]
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, boundedPrimusBenchString(value, 253))
	}
	return result
}

func primusBenchOutputsWithResult(job *v1.OpsJob, result string) []v1.Parameter {
	outputs := make([]v1.Parameter, 0, len(job.Status.Outputs)+1)
	for _, output := range job.Status.Outputs {
		if output.Name == "result" {
			continue
		}
		outputs = append(outputs, output)
	}
	outputs = append(outputs, v1.Parameter{Name: "result", Value: result})
	return outputs
}

func (r *PreflightJobReconciler) aggregatePrimusBenchWorkloads(ctx context.Context, job *v1.OpsJob, forceFailed bool) (bool, error) {
	specs := primusBenchWorkloadSpecs(job)
	var list v1.WorkloadList
	if err := r.List(ctx, &list, &client.ListOptions{LabelSelector: labels.SelectorFromSet(map[string]string{v1.OpsJobIdLabel: job.Name})}); err != nil {
		return false, err
	}
	byID := make(map[string]*v1.Workload)
	for i := range list.Items {
		workload := &list.Items[i]
		if !isGroupedPrimusBenchWorkload(workload) {
			continue
		}
		owner := metav1.GetControllerOf(workload)
		if owner == nil || owner.Kind != v1.OpsJobKind || owner.Name != job.Name || owner.UID != job.UID {
			continue
		}
		id := workload.Labels[primusBenchGroupLabel]
		if id == "" && len(specs) == 1 {
			id = specs[0].ID
		}
		byID[id] = workload
	}
	allTerminal := true
	groups := make([]primusBenchAggregateGroup, 0, len(specs))
	for _, spec := range specs {
		workload := byID[spec.ID]
		if workload == nil {
			allTerminal = false
			if forceFailed {
				groups = append(groups, primusBenchAggregateGroup{ID: spec.ID, Role: spec.Role, Nodes: spec.Nodes, WorldSize: spec.WorldSize, Status: "FAILED", Error: "group workload was never created", MissingNodes: append([]string(nil), spec.Nodes...)})
			}
			continue
		}
		if !workload.IsEnd() {
			allTerminal = false
		}
		if forceFailed || workload.IsEnd() {
			group := r.summarizePrimusBenchWorkload(ctx, workload, spec, forceFailed && !workload.IsEnd())
			groups = append(groups, group)
		}
	}
	if !allTerminal && !forceFailed {
		return false, nil
	}
	if len(groups) != len(specs) {
		return false, fmt.Errorf("PrimusBench aggregate is incomplete: %d/%d groups", len(groups), len(specs))
	}
	aggregate := primusBenchAggregateResult{
		SchemaVersion: "primusbench.result/v2", JobUID: string(job.UID), AttemptID: primusBenchAttemptID(job),
		Status: primusBenchAggregateStatus(groups), Trust: "controller-verified-identity", Groups: groups,
		SkippedNodes:  append([]string(nil), primusBenchPlan(job).SkippedNodes...),
		NodesPerGroup: primusBenchPlan(job).NodesPerGroup, NodeGroupMode: primusBenchPlan(job).Mode,
		FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	for _, group := range groups {
		if aggregate.ReportPath == "" {
			aggregate.ReportPath = group.ReportPath
		}
		if group.Trust != "controller-verified-identity" {
			aggregate.Trust = "unverified-signature"
		}
	}
	data, err := json.Marshal(aggregate)
	if err != nil {
		return false, err
	}
	if len(data) > 60*1024 {
		return false, fmt.Errorf("PrimusBench aggregate exceeds 60 KiB")
	}
	phase := v1.OpsJobSucceeded
	if aggregate.Status == "FAILED" || aggregate.Status == "TIMEOUT" || aggregate.Status == "STOPPED" {
		phase = v1.OpsJobFailed
	}
	message := fmt.Sprintf("PrimusBench completed: %d group(s), status=%s", len(groups), aggregate.Status)
	if err := r.setJobCompleted(ctx, job, phase, message, primusBenchOutputsWithResult(job, string(data))); err != nil {
		return false, err
	}
	return true, nil
}

func primusBenchAttemptID(job *v1.OpsJob) string {
	for _, output := range job.Status.Outputs {
		if output.Name != primusBenchIdentityOutput {
			continue
		}
		var identity primusBenchExecutionIdentity
		if json.Unmarshal([]byte(output.Value), &identity) == nil {
			return identity.AttemptID
		}
	}
	return ""
}

func (r *PreflightJobReconciler) updatePrimusBenchProgress(ctx context.Context, job *v1.OpsJob, specs []primusBenchWorkloadSpec, byID map[string]*v1.Workload) error {
	progress := &v1.PrimusBenchProgress{Protocol: primusBenchProtocol, TotalUnits: len(specs), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	for _, spec := range specs {
		workload := byID[spec.ID]
		if workload == nil {
			if progress.CurrentStage == "" {
				progress.CurrentStage = spec.ID
			}
			continue
		}
		if workload.IsEnd() {
			progress.CompletedUnits++
			if workload.Status.Phase == v1.WorkloadFailed || workload.Status.Phase == v1.WorkloadStopped {
				progress.FailedUnits++
			}
			continue
		}
		progress.RunningUnits++
		if progress.CurrentStage == "" {
			progress.CurrentStage = spec.ID
		}
	}
	current := job.Status.PrimusBench
	if current != nil && current.Protocol == progress.Protocol && current.CurrentStage == progress.CurrentStage &&
		current.TotalUnits == progress.TotalUnits && current.CompletedUnits == progress.CompletedUnits &&
		current.RunningUnits == progress.RunningUnits && current.FailedUnits == progress.FailedUnits {
		return nil
	}
	original := job.DeepCopy()
	job.Status.PrimusBench = progress
	return r.Status().Patch(ctx, job, client.MergeFrom(original))
}

func (r *PreflightJobReconciler) reconcileGuidedPrimusBench(ctx context.Context, job *v1.OpsJob) (ctrlruntime.Result, error) {
	if _, err := r.ensurePrimusBenchAttempt(ctx, job); err != nil {
		return ctrlruntime.Result{}, err
	}
	specs := primusBenchWorkloadSpecs(job)
	if len(specs) == 0 {
		return ctrlruntime.Result{}, fmt.Errorf("PrimusBench has no executable groups")
	}
	var list v1.WorkloadList
	if err := r.List(ctx, &list, &client.ListOptions{LabelSelector: labels.SelectorFromSet(map[string]string{v1.OpsJobIdLabel: job.Name})}); err != nil {
		return ctrlruntime.Result{}, err
	}
	byID := make(map[string]*v1.Workload)
	for i := range list.Items {
		workload := &list.Items[i]
		if isGroupedPrimusBenchWorkload(workload) || (len(specs) == 1 && workload.Name == job.Name) {
			owner := metav1.GetControllerOf(workload)
			if owner != nil && (owner.Name != job.Name || owner.UID != job.UID) {
				continue
			}
			id := workload.Labels[primusBenchGroupLabel]
			if id == "" && len(specs) == 1 {
				id = specs[0].ID
			}
			byID[id] = workload
		}
	}
	if err := r.updatePrimusBenchProgress(ctx, job, specs, byID); err != nil {
		return ctrlruntime.Result{}, err
	}
	// Non-model stages are deliberately isolated and serial. This avoids
	// overlapping HCU/RDMA/storage pressure and makes each stage own a separate
	// Kubernetes timeout and port lease. Model groups start together only after
	// all preceding stages have completed.
	for index, spec := range specs {
		if spec.Role == "model" {
			break
		}
		stage := byID[spec.ID]
		if stage == nil {
			workload, err := r.buildPrimusBenchWorkload(ctx, job, spec, primusBenchWorkloadName(job.Name, specs, index), len(specs) > 1)
			if err != nil {
				return ctrlruntime.Result{}, err
			}
			if err = r.Create(ctx, workload); client.IgnoreAlreadyExists(err) != nil {
				return ctrlruntime.Result{}, err
			}
			return ctrlruntime.Result{RequeueAfter: 2 * time.Second}, nil
		}
		if !stage.IsEnd() {
			return ctrlruntime.Result{RequeueAfter: 2 * time.Second}, nil
		}
		if spec.Role == "checks" {
			group := r.summarizePrimusBenchWorkload(ctx, stage, spec, false)
			if group.Status == "FAILED" || group.Status == "TIMEOUT" || group.Status == "STOPPED" {
				// A failed check is recorded in the parent report, but it must not
				// prevent the requested model groups from running. Each selected
				// suite is independently observable and the final aggregate status
				// will remain FAILED when any check or model group fails.
			}
		}
	}
	for index, spec := range specs {
		if spec.Role != "model" {
			continue
		}
		if _, ok := byID[spec.ID]; ok {
			continue
		}
		workload, err := r.buildPrimusBenchWorkload(ctx, job, spec, primusBenchWorkloadName(job.Name, specs, index), len(specs) > 1)
		if err != nil {
			return ctrlruntime.Result{}, err
		}
		if err = r.Create(ctx, workload); client.IgnoreAlreadyExists(err) != nil {
			return ctrlruntime.Result{}, err
		}
	}
	if len(byID) == 0 {
		return ctrlruntime.Result{RequeueAfter: 2 * time.Second}, nil
	}
	if _, err := r.aggregatePrimusBenchWorkloads(ctx, job, false); err != nil {
		return ctrlruntime.Result{}, err
	}
	if job.Status.Phase == v1.OpsJobPending {
		if err := r.setJobPhase(ctx, job, v1.OpsJobRunning); err != nil {
			return ctrlruntime.Result{}, err
		}
	}
	return ctrlruntime.Result{RequeueAfter: 2 * time.Second}, nil
}

func (r *PreflightJobReconciler) timeoutPrimusBench(ctx context.Context, job *v1.OpsJob) error {
	if !isGroupedPrimusBenchJob(job) {
		return r.OpsJobBaseReconciler.timeout(ctx, job)
	}
	completed, err := r.aggregatePrimusBenchWorkloads(ctx, job, true)
	if err != nil {
		return err
	}
	if completed {
		return r.stopPrimusBenchWorkloadren(ctx, job)
	}
	return r.OpsJobBaseReconciler.timeout(ctx, job)
}

func (r *PreflightJobReconciler) stopPrimusBenchWorkloadren(ctx context.Context, job *v1.OpsJob) error {
	var list v1.WorkloadList
	if err := r.List(ctx, &list, &client.ListOptions{LabelSelector: labels.SelectorFromSet(map[string]string{v1.OpsJobIdLabel: job.Name})}); err != nil {
		return err
	}
	for i := range list.Items {
		workload := &list.Items[i]
		if !isGroupedPrimusBenchWorkload(workload) || workload.IsEnd() {
			continue
		}
		owner := metav1.GetControllerOf(workload)
		if owner == nil || owner.Name != job.Name || owner.UID != job.UID {
			continue
		}
		if err := r.Delete(ctx, workload); err != nil && client.IgnoreNotFound(err) != nil {
			return err
		}
	}
	return nil
}
