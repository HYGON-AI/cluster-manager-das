/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/authority"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
)

const (
	primusBenchImageEnv      = "PRIMUSBENCH_HCU_IMAGE"
	primusBenchCatalogEnv    = "PRIMUSBENCH_MODEL_CATALOG_FILE"
	primusBenchCatalogSHAEnv = "PRIMUSBENCH_MODEL_CATALOG_SHA256"
	primusBenchEntrypoint    = "/opt/primusbench/hcu/run.sh"
	primusBenchProtocol      = "primusbench.execution"
	primusBenchProtocolKey   = "primus-safe.io/primusbench-protocol"
	primusBenchV2EnabledEnv  = "PRIMUSBENCH_V2_CREATE_ENABLED"
)

var primusBenchSuites = map[string]struct{}{
	"health": {}, "compute": {}, "network": {}, "storage": {}, "model": {},
}

var supportedPrimusBenchModelCases = map[string]struct{}{
	"gemma3/train_gemma3_1B":             {},
	"gemma3/train_gemma3vl_4B":           {},
	"GLM/train_glm5_300B":                {},
	"gpt3/train_gpt_567B_1nodes":         {},
	"gpt3/train_gpt_567B_4nodes":         {},
	"llama3/train_llama3_8B":             {},
	"llama3/train_llama3_70B":            {},
	"mixtral/train_mixtral_8x22B_1nodes": {},
	"mixtral/train_mixtral_8x7B_1nodes":  {},
	"qwen3/train_qwen3_8B":               {},
	"qwen3/train_qwen3_14B":              {},
	"qwen3.5/train_qwen35_4B":            {},
}

func (h *Handler) CreateGuidedPrimusBench(c *gin.Context) {
	handle(c, h.createGuidedPrimusBench)
}

func (h *Handler) ListPrimusBenchModels(c *gin.Context) {
	handle(c, h.listPrimusBenchModels)
}

func (h *Handler) createGuidedPrimusBench(c *gin.Context) (interface{}, error) {
	req := &view.CreatePrimusBenchRequest{}
	if err := c.ShouldBindJSON(req); err != nil {
		return nil, commonerrors.NewBadRequest("invalid PrimusBench request: " + err.Error())
	}
	suites, err := validatePrimusBenchRequest(req)
	if err != nil {
		return nil, err
	}
	// Keep the browser-selected set before the generic preflight resolver
	// blanks busy/tail nodes in-place. Manual grouping must report those names
	// atomically, while automatic grouping is recomputed from the final set.
	selectedNodes := primusBenchRequestedNodeNames(req.Inputs)
	image := strings.TrimSpace(os.Getenv(primusBenchImageEnv))
	if err := validatePrimusBenchImageReference(image); err != nil {
		return nil, err
	}
	requestUser, err := h.getAndSetUsername(c)
	if err != nil {
		return nil, err
	}
	if err = h.accessController.Authorize(authority.AccessInput{
		Context: c.Request.Context(), ResourceKind: authority.PrimusBenchKind,
		Verb: v1.CreateVerb, Workspaces: []string{req.WorkspaceId}, User: requestUser,
	}); err != nil {
		return nil, err
	}
	workspace, err := h.getAdminWorkspace(c.Request.Context(), req.WorkspaceId)
	if err != nil {
		return nil, err
	}
	projectionFingerprint, err := validatePrimusBenchWorkspacePaths(req, workspace, suites)
	if err != nil {
		return nil, err
	}
	base := &view.BaseOpsJobRequest{
		Name: req.Name, Type: v1.OpsJobPreflightType, Inputs: req.Inputs,
		TimeoutSecond: req.TimeoutSecond, SecurityOperation: true,
	}
	job := genDefaultOpsJob(base, requestUser)
	job.Spec.Resource = &req.Resource
	job.Spec.Image = &image
	entrypoint := base64.StdEncoding.EncodeToString([]byte(primusBenchEntrypoint))
	job.Spec.EntryPoint = &entrypoint
	job.Spec.IsTolerateAll = false
	job.Spec.Hostpath = nil
	job.Spec.Env = buildPrimusBenchEnv(req, suites)
	job.Spec.Env["PRIMUSBENCH_EXECUTION_PROTOCOL"] = primusBenchProtocol
	job.Spec.Env["PRIMUSBENCH_WORKSPACE_PROJECTION_SHA256"] = projectionFingerprint
	v1.SetLabel(job, v1.WorkspaceIdLabel, req.WorkspaceId)
	v1.SetAnnotation(job, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
	v1.SetAnnotation(job, primusBenchProtocolKey, primusBenchProtocol)
	// Health/compute/network/storage receive only the dedicated result HostPath.
	// Model inputs are the sole reason to expose registered workspace volumes.
	if primusBenchModelSuiteEffective(suites, req.Model) {
		v1.SetAnnotation(job, v1.UseWorkspaceStorageAnnotation, v1.TrueStr)
	} else {
		v1.SetAnnotation(job, v1.UseWorkspaceStorageAnnotation, "false")
	}
	preflight := &view.CreatePreflightRequest{
		BaseOpsJobRequest: *base, Resource: &req.Resource, WorkspaceId: req.WorkspaceId,
	}
	if err = h.generatePreflightNodesInput(c.Request.Context(), job, preflight); err != nil {
		return nil, err
	}
	usableNodes := compactPrimusBenchNodeInputs(job)
	if len(usableNodes) == 0 {
		return nil, commonerrors.NewBadRequest("no healthy idle nodes remain in the requested scope")
	}
	// Replica is server-derived from the filtered node set; it is never trusted
	// from a browser field.  The per-Pod device count is the admitted scheduler
	// request and is checked again against the runtime-visible device set.
	job.Spec.Resource.Replica = len(usableNodes)
	if primusBenchModelSuiteEffective(suites, req.Model) {
		if _, err = applyPrimusBenchGroupingPlan(req, suites, selectedNodes, usableNodes, job.Spec.Env); err != nil {
			return nil, commonerrors.NewBadRequest(err.Error())
		}
	}
	job.Spec.Env["PRIMUSBENCH_ASSIGNED_HCU_COUNT"] = job.Spec.Resource.GPU
	job.Spec.Env["PRIMUSBENCH_ALLOCATION_PROOF"] = "scheduler-request-plus-device-cgroup"
	if err = h.Create(c.Request.Context(), job); err != nil {
		return nil, err
	}
	return &view.CreateOpsJobResponse{JobId: job.Name}, nil
}

func validatePrimusBenchWorkspacePaths(req *view.CreatePrimusBenchRequest, workspace *v1.Workspace, suitesArg ...[]string) (string, error) {
	suites := req.Suites
	if len(suitesArg) > 0 {
		suites = suitesArg[0]
	}
	if !primusBenchModelSuiteEffective(suites, req.Model) {
		return "", nil
	}
	type projectedVolume struct {
		root string
		raw  string
	}
	volumes := make([]projectedVolume, 0, len(workspace.Spec.Volumes))
	for _, volume := range workspace.Spec.Volumes {
		root := path.Clean(volume.MountPath)
		if strings.HasPrefix(root, "/") && root != "/" {
			raw, marshalErr := json.Marshal(volume)
			if marshalErr != nil {
				return "", commonerrors.NewBadRequest("failed to fingerprint workspace volumes")
			}
			volumes = append(volumes, projectedVolume{root: root, raw: string(raw)})
		}
	}
	inputs := map[string]string{
		"datasetPath":    req.Model.DatasetPath,
		"tokenizerPath":  req.Model.TokenizerPath,
		"checkpointPath": req.Model.CheckpointPath,
	}
	if req.Model.Source == "script" {
		inputs["scriptPath"] = req.Model.ScriptPath
	}
	selected := make(map[string]struct{})
	for name, value := range inputs {
		best := -1
		matches := make([]projectedVolume, 0, 1)
		for _, volume := range volumes {
			if value != volume.root && !strings.HasPrefix(value, volume.root+"/") {
				continue
			}
			if len(volume.root) > best {
				best = len(volume.root)
				matches = []projectedVolume{volume}
			} else if len(volume.root) == best {
				matches = append(matches, volume)
			}
		}
		if len(matches) == 0 {
			return "", commonerrors.NewBadRequest(name + " must be beneath a registered workspace volume mount")
		}
		for _, match := range matches[1:] {
			if match.raw != matches[0].raw {
				return "", commonerrors.NewBadRequest(name + " has an ambiguous workspace volume mapping")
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

func validatePrimusBenchRequest(req *view.CreatePrimusBenchRequest) ([]string, error) {
	if req == nil {
		return nil, commonerrors.NewBadRequest("PrimusBench request is empty")
	}
	if len(req.Suites) == 0 {
		return nil, commonerrors.NewBadRequest("at least one suite is required")
	}
	if req.TimeoutSecond > 86400 {
		return nil, commonerrors.NewBadRequest("timeoutSecond must not exceed 86400")
	}
	if req.Stress != nil && req.Stress.Enabled && (req.Stress.Minutes < 0 || req.Stress.Minutes > 60) {
		return nil, commonerrors.NewBadRequest("stress minutes must be 1..60, or 0 for the 10 minute default")
	}
	nodes := make(map[string]struct{}, len(req.Inputs))
	for _, input := range req.Inputs {
		if input.Name != v1.ParameterNode || input.Value == "" || strings.TrimSpace(input.Value) != input.Value || len(input.Value) > 253 {
			return nil, commonerrors.NewBadRequest("guided PrimusBench accepts explicit node inputs only")
		}
		if _, exists := nodes[input.Value]; exists {
			return nil, commonerrors.NewBadRequest("duplicate node inputs are not allowed")
		}
		nodes[input.Value] = struct{}{}
	}
	seen := make(map[string]struct{}, len(req.Suites))
	for i := range req.Suites {
		req.Suites[i] = strings.ToLower(strings.TrimSpace(req.Suites[i]))
		if _, duplicate := seen[req.Suites[i]]; duplicate {
			return nil, commonerrors.NewBadRequest("duplicate PrimusBench suites are not allowed")
		}
		seen[req.Suites[i]] = struct{}{}
	}
	if _, full := seen["full"]; full {
		if len(seen) != 1 {
			return nil, commonerrors.NewBadRequest("full must be selected alone")
		}
		// Keep the literal full suite when no model inputs are supplied.  This
		// preserves the legacy one-workload path, whose runtime records model as
		// SKIPPED.  A full request with model inputs is split by the controller
		// using the same grouping plan as an explicit model selection.
		if err := validatePrimusBenchModel(req, req.Model != nil); err != nil {
			return nil, err
		}
		if err := validatePrimusBenchGroupingOptions(req, []string{"full"}); err != nil {
			return nil, err
		}
		if err := validatePrimusBenchTimeout(req, []string{"full"}); err != nil {
			return nil, err
		}
		return []string{"full"}, nil
	}
	for suite := range seen {
		if _, valid := primusBenchSuites[suite]; !valid {
			return nil, commonerrors.NewBadRequest("unsupported PrimusBench suite: " + suite)
		}
	}
	modelSelected := hasKey(seen, "model")
	if err := validatePrimusBenchModel(req, modelSelected); err != nil {
		return nil, err
	}
	values := make([]string, 0, len(seen))
	for suite := range seen {
		values = append(values, suite)
	}
	sort.Strings(values)
	if err := validatePrimusBenchGroupingOptions(req, values); err != nil {
		return nil, err
	}
	if err := validatePrimusBenchTimeout(req, values); err != nil {
		return nil, err
	}
	return values, nil
}

// validatePrimusBenchTimeout validates per-suite deadlines. The legacy total
// timeout is checked separately and is not derived from the sum of stage limits.
// In particular, a zero total remains disabled instead of being auto-filled.
func validatePrimusBenchTimeout(req *view.CreatePrimusBenchRequest, suites []string) error {
	if req == nil {
		return commonerrors.NewBadRequest("PrimusBench request is empty")
	}
	values := map[string]int{"health": req.HealthTimeoutSecond, "network": req.NetworkTimeoutSecond, "compute": req.ComputeTimeoutSecond, "storage": req.StorageTimeoutSecond, "model": req.ModelTimeoutSecond}
	for _, suite := range suites {
		if suite == "full" || suite == "stress" {
			continue
		}
		if values[suite] < 0 || values[suite] > 86400 {
			return commonerrors.NewBadRequest(suite + " timeout must be between 0 and 86400 seconds")
		}
	}
	return nil
}

func validatePrimusBenchGroupingOptions(req *view.CreatePrimusBenchRequest, suites []string) error {
	if req == nil || req.Model == nil || !primusBenchModelSuiteEffective(suites, req.Model) {
		return nil
	}
	// Validate shape before querying the cluster.  The final plan is rebuilt
	// after busy/unavailable-node filtering, so this pass only establishes that
	// the request can be normalized at all.
	selected := primusBenchRequestedNodeNames(req.Inputs)
	if len(selected) == 0 {
		return commonerrors.NewBadRequest("at least one node is required for model grouping")
	}
	if _, err := commonprimusbench.BuildPlan(
		req.Model.NodesPerGroup, req.Model.NodeGroupMode, req.Model.NodeGroups,
		selected, selected, 1,
	); err != nil {
		return commonerrors.NewBadRequest(err.Error())
	}
	return nil
}

func validatePrimusBenchModel(req *view.CreatePrimusBenchRequest, modelSelected bool) error {
	if !modelSelected {
		return nil
	}
	if req.Model == nil {
		return commonerrors.NewBadRequest("model configuration is required when the model suite is selected")
	}
	req.Model.Source = strings.ToLower(strings.TrimSpace(req.Model.Source))
	if req.Model.Source == "" && strings.TrimSpace(req.Model.CaseId) != "" {
		req.Model.Source = "case"
	}
	if req.Model.Source != "case" && req.Model.Source != "script" {
		return commonerrors.NewBadRequest("model source must be case or script")
	}
	if req.Model.Source == "case" {
		if strings.TrimSpace(req.Model.CaseId) == "" || strings.TrimSpace(req.Model.ScriptPath) != "" {
			return commonerrors.NewBadRequest("case source requires caseId and forbids scriptPath")
		}
		if !catalogContainsCase(req.Model.CaseId) {
			return commonerrors.NewBadRequest("model case is not present in the server catalog")
		}
	} else {
		req.Model.ScriptPath = strings.TrimSpace(req.Model.ScriptPath)
		if strings.TrimSpace(req.Model.CaseId) != "" || !validPrimusBenchLogicalPath(req.Model.ScriptPath) || !strings.HasSuffix(req.Model.ScriptPath, ".sh") {
			return commonerrors.NewBadRequest("script source requires a clean absolute .sh scriptPath and forbids caseId")
		}
	}
	req.Model.Image = strings.TrimSpace(req.Model.Image)
	if req.Model.Image != "" {
		if err := validatePrimusBenchImageReference(req.Model.Image); err != nil {
			return err
		}
	}
	for name, value := range map[string]string{
		"datasetPath": req.Model.DatasetPath, "tokenizerPath": req.Model.TokenizerPath,
		"checkpointPath": req.Model.CheckpointPath,
	} {
		if !validPrimusBenchLogicalPath(value) {
			return commonerrors.NewBadRequest(name + " must be a clean absolute logical path")
		}
		for _, forbidden := range []string{"/proc", "/sys", "/dev", "/etc"} {
			if value == forbidden || strings.HasPrefix(value, forbidden+"/") {
				return commonerrors.NewBadRequest(name + " points to a forbidden system path")
			}
		}
	}
	return nil
}

func validPrimusBenchLogicalPath(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && strings.IndexFunc(value, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) < 0 && strings.HasPrefix(value, "/") && path.Clean(value) == value && value != "/"
}

func buildPrimusBenchEnv(req *view.CreatePrimusBenchRequest, suites []string) map[string]string {
	env := map[string]string{
		"PRIMUSBENCH_SUITES": strings.Join(suites, ","), "PRIMUSBENCH_WORKSPACE": req.WorkspaceId,
		"PRIMUSBENCH_EXPECT_SHCA": "true", "PRIMUSBENCH_REQUESTED_HCU_COUNT": req.Resource.GPU,
		"ENABLE_STRESS": "false",
		// Phase-1 parses this output only as an unverified pointer and never
		// promotes a baseline from it. Remove when per-job artifact HMAC keys are
		// provisioned by the extraction controller.
		"PRIMUSBENCH_ALLOW_UNSIGNED": "true",
	}
	for key, value := range map[string]int{"PRIMUSBENCH_HEALTH_TIMEOUT_SECONDS": req.HealthTimeoutSecond, "PRIMUSBENCH_NETWORK_TIMEOUT_SECONDS": req.NetworkTimeoutSecond, "PRIMUSBENCH_COMPUTE_TIMEOUT_SECONDS": req.ComputeTimeoutSecond, "PRIMUSBENCH_STORAGE_TIMEOUT_SECONDS": req.StorageTimeoutSecond, "PRIMUSBENCH_MODEL_TIMEOUT_SECONDS": req.ModelTimeoutSecond} {
		if value > 0 {
			env[key] = strconv.Itoa(value)
		}
	}
	if req.Stress != nil && req.Stress.Enabled {
		env["ENABLE_STRESS"] = "true"
		minutes := req.Stress.Minutes
		if minutes == 0 {
			minutes = 10
		}
		env["STRESS_MINUTES"] = strconv.Itoa(minutes)
	}
	if primusBenchModelSuiteEffective(suites, req.Model) {
		env["MODEL_SOURCE"] = req.Model.Source
		env["MODEL_CASE"] = req.Model.CaseId
		env["MODEL_SCRIPT_PATH"] = req.Model.ScriptPath
		env["PRIMUSBENCH_MODEL_IMAGE"] = req.Model.Image
		env["MODEL_DATASET_PATH"] = req.Model.DatasetPath
		env["MODEL_TOKENIZER_PATH"] = req.Model.TokenizerPath
		env["MODEL_CHECKPOINT_PATH"] = req.Model.CheckpointPath
		env["MODEL_ENABLE_CHECKPOINT"] = strconv.FormatBool(req.Model.EnableLoad)
		env["MODEL_ENABLE_SAVE"] = strconv.FormatBool(req.Model.EnableSave)
		env["MODEL_TRAIN_ITERS"] = "20"
		env["MODEL_WARMUP_ITERS"] = "5"
		if len(req.Model.NodeGroups) > 0 {
			if data, err := json.Marshal(req.Model.NodeGroups); err == nil {
				env["PRIMUSBENCH_MODEL_NODE_GROUPS"] = string(data)
			}
		}
	}
	return env
}

func (h *Handler) listPrimusBenchModels(c *gin.Context) (interface{}, error) {
	requestUser, err := h.getAndSetUsername(c)
	if err != nil {
		return nil, err
	}
	workspace := c.Query("workspaceId")
	if workspace == "" {
		return nil, commonerrors.NewBadRequest("workspaceId is required")
	}
	if err = h.accessController.Authorize(authority.AccessInput{
		Context: c.Request.Context(), ResourceKind: authority.PrimusBenchKind,
		Verb: v1.GetVerb, Workspaces: []string{workspace}, User: requestUser,
	}); err != nil {
		return nil, err
	}
	catalog, err := readPrimusBenchCatalog()
	if err != nil {
		return nil, err
	}
	filtered := make([]view.PrimusBenchModelCase, 0, len(supportedPrimusBenchModelCases))
	for _, item := range catalog.Cases {
		if _, ok := supportedPrimusBenchModelCases[item.Id]; ok {
			filtered = append(filtered, item)
		}
	}
	catalog.Cases = filtered
	return catalog, nil
}

func readPrimusBenchCatalog() (*view.PrimusBenchModelCatalog, error) {
	filename := strings.TrimSpace(os.Getenv(primusBenchCatalogEnv))
	if filename == "" {
		return nil, commonerrors.NewInternalError(primusBenchCatalogEnv + " is not configured")
	}
	info, err := os.Stat(filename)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024*1024 {
		return nil, commonerrors.NewInternalError("PrimusBench model catalog is unavailable or invalid")
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	catalog := &view.PrimusBenchModelCatalog{}
	if err = json.Unmarshal(data, catalog); err != nil {
		return nil, commonerrors.NewInternalError("failed to decode PrimusBench model catalog")
	}
	if catalog.SchemaVersion != "primusbench.model-catalog/v1" {
		return nil, commonerrors.NewInternalError("unsupported PrimusBench model catalog schema")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	expected := strings.ToLower(strings.TrimSpace(os.Getenv(primusBenchCatalogSHAEnv)))
	if expected == "" || expected != digest {
		return nil, commonerrors.NewInternalError("PrimusBench model catalog checksum does not match the deployed release")
	}
	image := strings.TrimSpace(os.Getenv(primusBenchImageEnv))
	if err = validatePrimusBenchImageReference(image); err != nil {
		return nil, err
	}
	catalog.CatalogSha256 = digest
	catalog.ImageDigest = image
	return catalog, nil
}

// validatePrimusBenchImageReference accepts either an immutable digest or an
// explicit release tag. Explicit tags are required for registry-free clusters,
// where the same locally built image is preloaded on every schedulable node.
// Empty references, untagged references, and the mutable "latest" tag remain
// rejected so a guided benchmark cannot silently select an unintended image.
func validatePrimusBenchImageReference(image string) error {
	image = strings.TrimSpace(image)
	if image == "" {
		return commonerrors.NewInternalError(primusBenchImageEnv + " is not configured")
	}
	if strings.Contains(image, "@sha256:") {
		return nil
	}
	lastSlash := strings.LastIndex(image, "/")
	lastColon := strings.LastIndex(image, ":")
	if lastColon <= lastSlash || lastColon == len(image)-1 || strings.EqualFold(image[lastColon+1:], "latest") {
		return commonerrors.NewInternalError(primusBenchImageEnv + " must use a sha256 digest or an explicit non-latest release tag")
	}
	return nil
}

func catalogContainsCase(caseId string) bool {
	if _, ok := supportedPrimusBenchModelCases[caseId]; !ok {
		return false
	}
	catalog, err := readPrimusBenchCatalog()
	if err != nil {
		return false
	}
	for _, item := range catalog.Cases {
		if item.Id == caseId {
			return true
		}
	}
	return false
}

func hasKey(values map[string]struct{}, key string) bool {
	_, ok := values[key]
	return ok
}

func primusBenchModelSuiteEffective(suites []string, model *view.PrimusBenchModel) bool {
	if model == nil {
		return false
	}
	for _, suite := range suites {
		if suite == "model" || suite == "full" {
			return true
		}
	}
	return false
}

func primusBenchRequestedNodeNames(inputs []v1.Parameter) []string {
	seen := make(map[string]struct{}, len(inputs))
	result := make([]string, 0, len(inputs))
	for _, input := range inputs {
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
	sort.Strings(result)
	return result
}

// compactPrimusBenchNodeInputs removes the empty placeholders used by the
// generic preflight scope/busy-node filter and emits one sorted node parameter
// per final usable node. Guided requests accept node inputs only, but retaining
// non-node parameters here keeps this helper defensive for old stored objects.
func compactPrimusBenchNodeInputs(job *v1.OpsJob) []string {
	if job == nil {
		return nil
	}
	nodeSet := make(map[string]struct{})
	for _, input := range job.Spec.Inputs {
		if input.Name != v1.ParameterNode {
			continue
		}
		node := strings.TrimSpace(input.Value)
		if node != "" {
			nodeSet[node] = struct{}{}
		}
	}
	nodes := make([]string, 0, len(nodeSet))
	for node := range nodeSet {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)

	next := make([]v1.Parameter, 0, len(job.Spec.Inputs))
	for _, input := range job.Spec.Inputs {
		if input.Name != v1.ParameterNode {
			next = append(next, input)
		}
	}
	for _, node := range nodes {
		next = append(next, v1.Parameter{Name: v1.ParameterNode, Value: node})
	}
	job.Spec.Inputs = next
	return nodes
}

func applyPrimusBenchGroupingPlan(req *view.CreatePrimusBenchRequest, suites, selected, usable []string, env map[string]string) (commonprimusbench.Plan, error) {
	if req == nil || req.Model == nil || !primusBenchModelSuiteEffective(suites, req.Model) {
		return commonprimusbench.Plan{}, nil
	}
	if env == nil {
		return commonprimusbench.Plan{}, fmt.Errorf("PrimusBench environment is empty")
	}
	devices := primusBenchDeviceCount(req.Resource.GPU)
	if devices <= 0 {
		return commonprimusbench.Plan{}, fmt.Errorf("resource.gpu must be a positive integer for model grouping")
	}
	plan, err := commonprimusbench.BuildPlan(
		req.Model.NodesPerGroup, req.Model.NodeGroupMode, req.Model.NodeGroups,
		selected, usable, devices,
	)
	if err != nil {
		return commonprimusbench.Plan{}, err
	}
	encodedPlan, err := commonprimusbench.MarshalPlan(plan)
	if err != nil {
		return commonprimusbench.Plan{}, err
	}
	groupsJSON, err := commonprimusbench.MarshalBoundedJSON(plan.NodeGroups(), "node groups")
	if err != nil {
		return commonprimusbench.Plan{}, err
	}
	skippedJSON, err := commonprimusbench.MarshalBoundedJSON(plan.SkippedNodes, "skipped nodes")
	if err != nil {
		return commonprimusbench.Plan{}, err
	}
	requestedJSON, err := commonprimusbench.MarshalBoundedJSON(selected, "requested nodes")
	if err != nil {
		return commonprimusbench.Plan{}, err
	}
	env[commonprimusbench.EnvGroupPlan] = encodedPlan
	env[commonprimusbench.EnvNodesPerGroup] = plan.NodesPerGroup
	env[commonprimusbench.EnvNodeGroupMode] = plan.Mode
	env[commonprimusbench.EnvNodeGroups] = groupsJSON
	env[commonprimusbench.EnvSkippedNodes] = skippedJSON
	env[commonprimusbench.EnvRequestedNodes] = requestedJSON

	// Keep the normalized values available to callers that clone the request or
	// log its effective configuration. They are never trusted as server input.
	req.Model.NodesPerGroup = plan.NodesPerGroup
	req.Model.NodeGroupMode = plan.Mode
	req.Model.NodeGroups = plan.NodeGroups()
	return plan, nil
}

func primusBenchDeviceCount(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 || value > 128 {
		return 0
	}
	return value
}
