// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package ops_job

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
	"hash/crc32"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	"github.com/google/uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"k8s.io/utils/pointer"
	ctrlruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	commonjob "github.com/HYGON-AI-DAS/SAFE/common/pkg/ops_job"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	"github.com/HYGON-AI-DAS/SAFE/utils/pkg/timeutil"
)

const (
	primusBenchPortBase          = 46000
	primusBenchPortCount         = 1000
	primusBenchAttemptAnnotation = "primus-safe.io/primusbench-attempt-id"
	primusBenchIdentityOutput    = "primusbench.identity"
)

var primusBenchRdmaResources = []string{
	"rdma/hca_shared_devices_0",
	"rdma/hca_shared_devices_1",
	"rdma/hca_shared_devices_2",
	"rdma/hca_shared_devices_3",
}

type PreflightJobReconciler struct {
	*OpsJobBaseReconciler
	sync.RWMutex
}

// SetupPreflightJobController initializes and registers the PreflightJobReconciler with the controller manager.
func SetupPreflightJobController(mgr manager.Manager) error {
	r := &PreflightJobReconciler{
		OpsJobBaseReconciler: &OpsJobBaseReconciler{
			Client:        mgr.GetClient(),
			clientManager: commonutils.NewObjectManagerSingleton(),
		},
	}
	if r.clientManager == nil {
		return fmt.Errorf("failed to new clientManager")
	}
	err := ctrlruntime.NewControllerManagedBy(mgr).
		For(&v1.OpsJob{}, builder.WithPredicates(predicate.Or(
			predicate.GenerationChangedPredicate{}, onFirstPhaseChangedPredicate()))).
		Watches(&v1.Workload{}, r.handleWorkloadEvent()).
		Complete(r)
	if err != nil {
		return err
	}
	klog.Infof("Setup Preflight Job Controller successfully")
	return nil
}

// handleWorkloadEvent creates an event handler that watches Workload resource events.
func (r *PreflightJobReconciler) handleWorkloadEvent() handler.EventHandler {
	return handler.Funcs{
		CreateFunc: func(ctx context.Context, evt event.CreateEvent, q v1.RequestWorkQueue) {
			workload, ok := evt.Object.(*v1.Workload)
			if !ok || !isPreflightWorkload(workload) {
				return
			}
			if isGroupedPrimusBenchWorkload(workload) {
				q.Add(reconcile.Request{NamespacedName: types.NamespacedName{Name: v1.GetOpsJobId(workload)}})
				return
			}
			if workload.IsEnd() && v1.GetAnnotation(workload, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr {
				if err := r.aggregateFlatPrimusBenchReport(ctx, workload); err != nil {
					klog.ErrorS(err, "failed to aggregate PrimusBench report", "workload", workload.Name)
					r.handleWorkloadEventImpl(ctx, workload)
				}
				q.AddAfter(reconcile.Request{NamespacedName: types.NamespacedName{Name: v1.GetOpsJobId(workload)}}, 20*time.Second)
				return
			}
			r.handleWorkloadEventImpl(ctx, workload)
		},
		UpdateFunc: func(ctx context.Context, evt event.UpdateEvent, q v1.RequestWorkQueue) {
			oldWorkload, ok1 := evt.ObjectOld.(*v1.Workload)
			newWorkload, ok2 := evt.ObjectNew.(*v1.Workload)
			if !ok1 || !ok2 || !isPreflightWorkload(newWorkload) {
				return
			}
			if (!oldWorkload.IsEnd() && newWorkload.IsEnd()) ||
				(!oldWorkload.IsRunning() && newWorkload.IsRunning()) {
				if isGroupedPrimusBenchWorkload(newWorkload) {
					q.Add(reconcile.Request{NamespacedName: types.NamespacedName{Name: v1.GetOpsJobId(newWorkload)}})
					return
				}
				if newWorkload.IsEnd() && v1.GetAnnotation(newWorkload, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr {
					if err := r.aggregateFlatPrimusBenchReport(ctx, newWorkload); err != nil {
						klog.ErrorS(err, "failed to aggregate PrimusBench report", "workload", newWorkload.Name)
						r.handleWorkloadEventImpl(ctx, newWorkload)
					}
					q.AddAfter(reconcile.Request{NamespacedName: types.NamespacedName{Name: v1.GetOpsJobId(newWorkload)}}, 20*time.Second)
					return
				}
				r.handleWorkloadEventImpl(ctx, newWorkload)
			}
		},
	}
}

// isPreflightWorkload checks if a workload is a preflight job workload.
func isPreflightWorkload(workload *v1.Workload) bool {
	if v1.GetOpsJobId(workload) != "" &&
		v1.GetOpsJobType(workload) == string(v1.OpsJobPreflightType) {
		return true
	}
	return false
}

// Reconcile is the main control loop for PreflightJob resources.
func (r *PreflightJobReconciler) Reconcile(ctx context.Context, req ctrlruntime.Request) (ctrlruntime.Result, error) {
	clearFuncs := []ClearFunc{r.cleanupJobRelatedInfo}
	// The common reconciler finalizes a timed-out job before component.handle.
	// Grouped PrimusBench needs one last bounded aggregation pass first so a
	// missing member is represented in the durable report.
	if job := new(v1.OpsJob); r.Get(ctx, req.NamespacedName, job) == nil &&
		job.GetDeletionTimestamp().IsZero() && v1.GetAnnotation(job, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr &&
		!isGroupedPrimusBenchJob(job) {
		workload := &v1.Workload{}
		if r.Get(ctx, client.ObjectKey{Name: job.Name}, workload) == nil && workload.IsEnd() {
			if err := r.aggregateFlatPrimusBenchReport(ctx, workload); err != nil {
				klog.ErrorS(err, "failed to refresh PrimusBench report", "workload", workload.Name)
			}
		}
	}
	if job := new(v1.OpsJob); r.Get(ctx, req.NamespacedName, job) == nil &&
		job.GetDeletionTimestamp().IsZero() && isGroupedPrimusBenchJob(job) && job.IsTimeout() {
		if err := r.timeoutPrimusBench(ctx, job); err != nil {
			return ctrlruntime.Result{}, err
		}
		return ctrlruntime.Result{}, nil
	}
	return r.OpsJobBaseReconciler.Reconcile(ctx, req, r, clearFuncs...)
}

// cleanupJobRelatedInfo cleans up job-related resources.
func (r *PreflightJobReconciler) cleanupJobRelatedInfo(ctx context.Context, job *v1.OpsJob) error {
	return commonjob.CleanupJobRelatedResource(ctx, r.Client, job.Name)
}

// observe the job status. Returns true if the expected state is met (no handling required), false otherwise.
func (r *PreflightJobReconciler) observe(ctx context.Context, job *v1.OpsJob) (bool, error) {
	if isGroupedPrimusBenchJob(job) && !job.IsEnd() {
		completed, err := r.aggregatePrimusBenchWorkloads(ctx, job, false)
		if err != nil {
			return false, err
		}
		if completed {
			return true, nil
		}
	}
	return job.IsEnd(), nil
}

// filter determines if the job should be processed by this preflight job reconciler.
func (r *PreflightJobReconciler) filter(_ context.Context, job *v1.OpsJob) bool {
	return job.Spec.Type != v1.OpsJobPreflightType
}

// handle processes the preflight job by creating a corresponding workload.
func (r *PreflightJobReconciler) handle(ctx context.Context, job *v1.OpsJob) (ctrlruntime.Result, error) {
	if job.Status.Phase == "" {
		originalJob := client.MergeFrom(job.DeepCopy())
		job.Status.Phase = v1.OpsJobPending
		if err := r.Status().Patch(ctx, job, originalJob); err != nil {
			return ctrlruntime.Result{}, err
		}
		// ensure that job will be reconciled when it is timeout
		return newRequeueAfterResult(job), nil
	}
	if isGroupedPrimusBenchJob(job) {
		return r.reconcileGuidedPrimusBench(ctx, job)
	}

	workload := &v1.Workload{}
	if r.Get(ctx, client.ObjectKey{Name: job.Name}, workload) == nil {
		return ctrlruntime.Result{}, nil
	}
	if v1.GetAnnotation(job, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr {
		if _, err := r.ensurePrimusBenchAttempt(ctx, job); err != nil {
			return ctrlruntime.Result{}, err
		}
	}
	var err error
	workload, err = r.generatePreflightWorkload(ctx, job)
	if err != nil {
		return ctrlruntime.Result{}, err
	}
	if err = r.Create(ctx, workload); err != nil {
		return ctrlruntime.Result{}, client.IgnoreAlreadyExists(err)
	}
	klog.Infof("Processing preflight job %s for workload %s", job.Name, workload.Name)
	return ctrlruntime.Result{}, nil
}

type primusBenchExecutionIdentity struct {
	State     string `json:"state"`
	JobUID    string `json:"jobUID"`
	AttemptID string `json:"attemptID"`
}

func (r *PreflightJobReconciler) ensurePrimusBenchAttempt(ctx context.Context, job *v1.OpsJob) (string, error) {
	for _, output := range job.Status.Outputs {
		if output.Name != primusBenchIdentityOutput {
			continue
		}
		var identity primusBenchExecutionIdentity
		if json.Unmarshal([]byte(output.Value), &identity) == nil && identity.JobUID == string(job.UID) && identity.AttemptID != "" {
			return identity.AttemptID, nil
		}
	}
	identity := primusBenchExecutionIdentity{
		State: "pending", JobUID: string(job.UID), AttemptID: uuid.NewString(),
	}
	payload, err := json.Marshal(identity)
	if err != nil {
		return "", err
	}
	original := client.MergeFrom(job.DeepCopy())
	outputs := make([]v1.Parameter, 0, len(job.Status.Outputs)+1)
	for _, output := range job.Status.Outputs {
		if output.Name != primusBenchIdentityOutput {
			outputs = append(outputs, output)
		}
	}
	job.Status.Outputs = append(outputs, v1.Parameter{Name: primusBenchIdentityOutput, Value: string(payload)})
	if err = r.Status().Patch(ctx, job, original); err != nil {
		return "", err
	}
	return identity.AttemptID, nil
}

// generatePreflightWorkload generates a preflight workload based on the job specification.
func (r *PreflightJobReconciler) generatePreflightWorkload(ctx context.Context, job *v1.OpsJob) (*v1.Workload, error) {
	if job.Spec.Resource == nil {
		return nil, commonerrors.NewBadRequest("resource is empty")
	}
	nodeParams := make([]*v1.Parameter, 0)
	for _, param := range job.GetParameters(v1.ParameterNode) {
		if param != nil && strings.TrimSpace(param.Value) != "" {
			nodeParams = append(nodeParams, param)
		}
	}
	if len(nodeParams) == 0 {
		return nil, commonerrors.NewBadRequest("node parameter is empty")
	}
	nodeNames := ""
	for i, param := range nodeParams {
		if i > 0 {
			nodeNames += " "
		}
		nodeNames += param.Value
	}
	node := &v1.Node{}
	if err := r.Get(ctx, client.ObjectKey{Name: nodeParams[0].Value}, node); err != nil {
		return nil, err
	}
	nodeFlavor := &v1.NodeFlavor{}
	if err := r.Get(ctx, client.ObjectKey{Name: v1.GetNodeFlavorId(node)}, nodeFlavor); err != nil {
		return nil, err
	}

	workload := &v1.Workload{
		ObjectMeta: metav1.ObjectMeta{
			Name: job.Name,
			Labels: map[string]string{
				v1.ClusterIdLabel:    v1.GetClusterId(job),
				v1.NodeFlavorIdLabel: nodeFlavor.Name,
				v1.UserIdLabel:       v1.GetUserId(job),
				v1.OpsJobIdLabel:     job.Name,
				v1.OpsJobTypeLabel:   string(job.Spec.Type),
				v1.DisplayNameLabel:  job.Name,
			},
			Annotations: map[string]string{
				v1.UserNameAnnotation: v1.GetUserName(job),
				// Dispatch the workload immediately, skipping the queue.
				v1.WorkloadScheduledAnnotation: timeutil.FormatRFC3339(time.Now().UTC()),
				v1.DescriptionAnnotation:       v1.OpsJobKind,
			},
		},
		Spec: v1.WorkloadSpec{
			GroupVersionKind: v1.GroupVersionKind{
				Version: common.DefaultVersion,
				Kind:    common.PytorchJobKind,
			},
			IsTolerateAll: job.Spec.IsTolerateAll,
			Priority:      common.HighPriorityInt,
			CustomerLabels: map[string]string{
				v1.K8sHostName: nodeNames,
			},
			Workspace:               v1.GetWorkspaceId(job),
			Env:                     copyStringMap(job.Spec.Env),
			Hostpath:                append([]string(nil), job.Spec.Hostpath...),
			TTLSecondsAfterFinished: nil,
		},
	}
	if v1.GetAnnotation(job, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr {
		v1.SetAnnotation(workload, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
		attemptID, err := r.ensurePrimusBenchAttempt(ctx, job)
		if err != nil {
			return nil, err
		}
		v1.SetAnnotation(workload, primusBenchAttemptAnnotation, attemptID)
		if workload.Spec.Env == nil {
			workload.Spec.Env = make(map[string]string)
		}
		modelRequested := false
		for _, suite := range strings.Split(workload.Spec.Env["PRIMUSBENCH_SUITES"], ",") {
			suite = strings.ToLower(strings.TrimSpace(suite))
			if suite == "model" || (suite == "full" && (strings.TrimSpace(workload.Spec.Env["MODEL_CASE"]) != "" || strings.TrimSpace(workload.Spec.Env["MODEL_SCRIPT_PATH"]) != "")) {
				modelRequested = true
				break
			}
		}
		if modelRequested {
			v1.SetAnnotation(workload, v1.UseWorkspaceStorageAnnotation, v1.TrueStr)
		} else {
			// The Workload webhook defaults an absent value to true, so the
			// non-model path must explicitly opt out of broad workspace mounts.
			v1.SetAnnotation(workload, v1.UseWorkspaceStorageAnnotation, "false")
		}
		workload.Spec.Env["PRIMUSBENCH_JOB_UID"] = string(job.UID)
		workload.Spec.Env["PRIMUSBENCH_ATTEMPT_ID"] = attemptID
		workload.Spec.Env["NNODES"] = strconv.Itoa(job.Spec.Resource.Replica)
		mpiHosts := make([]string, 0, len(nodeParams))
		for _, param := range nodeParams {
			mpiHosts = append(mpiHosts, param.Value)
		}
		workload.Spec.Env["PRIMUSBENCH_MPI_HOSTS"] = strings.Join(mpiHosts, ",")
		workload.Spec.Env["PRIMUSBENCH_MPI_LAUNCHER_HOST"] = mpiHosts[0]
		resultsRoot := commonprimusbench.ResultsRoot()
		workload.Spec.Env["PRIMUSBENCH_RESULTS_ROOT"] = resultsRoot
		workload.Spec.Env[primusBenchResultRootSingularEnv] = resultsRoot
		for _, suite := range strings.Split(workload.Spec.Env["PRIMUSBENCH_SUITES"], ",") {
			switch strings.ToLower(strings.TrimSpace(suite)) {
			case "health", "network", "compute", "storage", "full":
				v1.SetAnnotation(workload, v1.WorkloadPrivilegedAnnotation, v1.TrueStr)
			}
		}
		// Perftest uses a data port separate from the torchrun rendezvous port.
		// The owning OpsJob UID keeps retries stable while spreading concurrent
		// jobs over a dedicated range that does not overlap the dispatcher range.
		port := primusBenchPortBase + int(crc32.ChecksumIEEE([]byte(job.UID))%primusBenchPortCount)
		workload.Spec.Env["PRIMUSBENCH_PERFTEST_PORT"] = strconv.Itoa(port)
		workload.Spec.Hostpath = append(workload.Spec.Hostpath, resultsRoot, "/opt/hpc")
		// Health and network checks inspect every physical SHCA even for a
		// single-node job, so do not let generic cross-node inference disable
		// RDMA device injection.
		workload.Spec.Rdma = &v1.WorkloadRdma{
			SchemaVersion: v1.RdmaSchemaVersionV1,
			Mode:          v1.RdmaModeSelected,
			ResourceNames: append([]string(nil), primusBenchRdmaResources...),
		}
	} else {
		v1.SetAnnotation(workload, v1.WorkloadPrivilegedAnnotation, v1.TrueStr)
	}

	workload.Spec.Resources = commonworkload.ConvertResourceToList(*job.Spec.Resource, workload.SpecKind())
	for i := 0; i < len(workload.Spec.Resources); i++ {
		workload.Spec.EntryPoints = append(workload.Spec.EntryPoints, *job.Spec.EntryPoint)
		workload.Spec.Images = append(workload.Spec.Images, *job.Spec.Image)
	}
	if v1.GetAnnotation(job, v1.PrimusBenchGuidedAnnotation) == v1.TrueStr && primusBenchSelectedModelImage(job) != "" {
		workspace := &v1.Workspace{}
		if err := r.Get(ctx, client.ObjectKey{Name: workload.Spec.Workspace}, workspace); err != nil {
			return nil, err
		}
		for _, secret := range workspace.Spec.ImageSecrets {
			if strings.TrimSpace(secret.Name) != "" {
				workload.Spec.Secrets = append(workload.Spec.Secrets, v1.SecretEntity{Id: secret.Name, Type: v1.SecretImage})
			}
		}
	}
	if err := controllerutil.SetControllerReference(job, workload, r.Client.Scheme()); err != nil {
		return nil, err
	}

	if nodeFlavor.HasGpu() {
		if workload.Spec.Env == nil {
			workload.Spec.Env = make(map[string]string)
			workload.Spec.Env[common.GPU_PRODUCT] = string(nodeFlavor.Spec.Gpu.Product)
		} else if _, ok := workload.Spec.Env[common.GPU_PRODUCT]; !ok {
			workload.Spec.Env[common.GPU_PRODUCT] = string(nodeFlavor.Spec.Gpu.Product)
		}
	}
	if workload.Spec.Workspace == "" {
		workload.Spec.Workspace = corev1.NamespaceDefault
	}
	if job.Spec.TimeoutSecond > 0 && !isGuidedPrimusBenchJob(job) {
		workload.Spec.Timeout = pointer.Int(job.Spec.TimeoutSecond)
	}
	if isGuidedPrimusBenchJob(job) {
		workload.Spec.Timeout = nil
		workload.Spec.TTLSecondsAfterFinished = nil
	}
	if !isGuidedPrimusBenchJob(job) && job.Spec.TTLSecondsAfterFinished > 0 {
		workload.Spec.TTLSecondsAfterFinished = pointer.Int(job.Spec.TTLSecondsAfterFinished)
	}
	return workload, nil
}

// PreflightReport holds parsed PrimusBench Node Check Report results.
type PreflightReport struct {
	FailedNodes  []string
	HealthyNodes []string
}

// nodeLineRegex matches lines like "  hostname (ip)" or "  hostname (ip): details"
var nodeLineRegex = regexp.MustCompile(`^\s+(\S+)\s+\([^)]+\)`)

// parsePreflightReport parses PrimusBench Node Check Report from log data.
// Returns nil if the report format is not found.
func parsePreflightReport(data []byte) *PreflightReport {
	content := string(data)
	if !strings.Contains(content, "PrimusBench Node Check Report") {
		return nil
	}

	report := &PreflightReport{}
	scanner := bufio.NewScanner(bytes.NewReader(data))

	const (
		sectionNone = iota
		sectionFailedNodeCheck
		sectionFailedNetworkCheck
		sectionHealthy
	)
	section := sectionNone

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		// Detect section headers
		if strings.HasPrefix(trimmed, "Failed Nodes (Node Check)") {
			section = sectionFailedNodeCheck
			continue
		}
		if strings.HasPrefix(trimmed, "Failed Nodes (Network Check)") {
			section = sectionFailedNetworkCheck
			continue
		}
		if strings.HasPrefix(trimmed, "Healthy Nodes (Passed All Checks)") {
			section = sectionHealthy
			continue
		}

		// Skip separator lines (---) and empty lines
		if trimmed == "" || strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "==") {
			continue
		}

		// Skip other section headers (e.g. "Summary:")
		if strings.HasPrefix(trimmed, "Summary:") || strings.HasPrefix(trimmed, "Generated at:") {
			section = sectionNone
			continue
		}

		// Parse node line: "  hostname (ip)" or "  hostname (ip): ..."
		if section != sectionNone {
			if m := nodeLineRegex.FindStringSubmatch(line); len(m) >= 2 {
				nodeName := m[1]
				if section == sectionFailedNodeCheck || section == sectionFailedNetworkCheck {
					report.FailedNodes = append(report.FailedNodes, nodeName)
				} else if section == sectionHealthy {
					report.HealthyNodes = append(report.HealthyNodes, nodeName)
				}
			}
		}
	}
	return report
}
