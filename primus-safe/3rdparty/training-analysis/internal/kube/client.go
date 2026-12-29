package kube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"training-analysis/internal/model"
)

var (
	PyTorchJobGVR = schema.GroupVersionResource{Group: "kubeflow.org", Version: "v1", Resource: "pytorchjobs"}
	RayJobGVR     = schema.GroupVersionResource{Group: "ray.io", Version: "v1", Resource: "rayjobs"}
	SessionGVR    = schema.GroupVersionResource{Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysissessions"}
	EventGVR      = schema.GroupVersionResource{Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysisevents"}
	ShardGVR      = schema.GroupVersionResource{Group: "analysis.primus-safe.io", Version: "v1alpha1", Resource: "traininganalysisshards"}
)

const (
	workloadIDLabel         = "primus-safe.workload.id"
	workloadUIDLabel        = "primus-safe.workload.uid"
	dispatchLabel           = "primus-safe.workload.dispatch.count"
	mainContainerAnnotation = "primus-safe.main.container"
	cleanupGenerationKey    = "analysis.primus-safe.io/cleanup-generation"
	openLabel               = "analysis.primus-safe.io/open"
	phaseLabel              = "analysis.primus-safe.io/phase"
	sessionLabel            = "analysis.primus-safe.io/session"
	jobKindLabel            = "analysis.primus-safe.io/job-kind"
	submissionModeLabel     = "analysis.primus-safe.io/submission-mode"
	workloadHashLabel       = "analysis.primus-safe.io/workload-hash"
)

type Client struct {
	dynamic      dynamic.Interface
	core         kubernetes.Interface
	podsPerShard int
	retention    time.Duration
}

type SnapshotSummary struct {
	EventCount  int    `json:"eventCount"`
	EventDigest string `json:"eventDigest"`
	ShardCount  int    `json:"shardCount"`
	ShardDigest string `json:"shardDigest"`
}

type PendingTransaction struct {
	Epoch         int64     `json:"epoch"`
	PartitionKey  string    `json:"partitionKey"`
	NextCursor    int64     `json:"proposedCursor"`
	ChangedEvents []string  `json:"changedEvents,omitempty"`
	ChangedShards []string  `json:"changedShards,omitempty"`
	PreparedAt    time.Time `json:"preparedAt"`
}

type SubmitterBackfillCursor struct {
	Partition      model.PartitionIdentity `json:"partition"`
	UpperSeqNo     int64                   `json:"upperSeqNo"`
	CommittedSeqNo int64                   `json:"committedSeqNo"`
	Done           bool                    `json:"done"`
}

type SubmitterAttemptSummary struct {
	PodUID        string     `json:"podUid"`
	PodName       string     `json:"podName,omitempty"`
	BatchJobUID   string     `json:"batchJobUid,omitempty"`
	Phase         string     `json:"phase,omitempty"`
	TerminatedAt  *time.Time `json:"terminatedAt,omitempty"`
	LogsTruncated bool       `json:"logsTruncated,omitempty"`
}

type SubmitterAttempt struct {
	Pod                     model.PodIdentity                  `json:"pod"`
	BatchJobUID             string                             `json:"batchJobUid,omitempty"`
	BatchJobBackoffLimit    int                                `json:"batchJobBackoffLimit,omitempty"`
	Phase                   string                             `json:"phase,omitempty"`
	FirstSeenAt             time.Time                          `json:"firstSeenAt"`
	TerminatedAt            *time.Time                         `json:"terminatedAt,omitempty"`
	TerminationTimeInferred bool                               `json:"terminationTimeInferred,omitempty"`
	LastLogAt               *time.Time                         `json:"lastLogAt,omitempty"`
	QuietDeadline           *time.Time                         `json:"quietDeadline,omitempty"`
	HardDeadline            *time.Time                         `json:"hardDeadline,omitempty"`
	LogCollectionClosed     bool                               `json:"logCollectionClosed,omitempty"`
	Backfill                map[string]SubmitterBackfillCursor `json:"backfill,omitempty"`
}

// RaySuccessReview is one durable decision per native application attempt.
// Fault records remain unchanged for training-notification.
type RaySuccessReview struct {
	Version        int    `json:"version"`
	SubmissionID   string `json:"submissionId"`
	RayClusterName string `json:"rayClusterName"`
	NativeRetries  int64  `json:"nativeRetries"`
	HasFault       bool   `json:"hasFault"`
	Complete       bool   `json:"complete"`
}

type SessionState struct {
	RaySubmitterHang *RaySubmitterHangState           `json:"raySubmitterHang,omitempty"`
	RaySuccessReview *RaySuccessReview                `json:"raySuccessReview,omitempty"`
	SchemaVersion    string                           `json:"schemaVersion"`
	Phase            string                           `json:"phase"`
	CommittedEpoch   int64                            `json:"committedEpoch"`
	SnapshotRevision int64                            `json:"snapshotRevision"`
	PartitionCursors map[string]model.PartitionCursor `json:"partitionCursors,omitempty"`
	// Legacy single-attempt fields are retained only for rolling migration.
	SubmitterBackfillPodUID    string                             `json:"submitterBackfillPodUid,omitempty"`
	SubmitterBackfill          map[string]SubmitterBackfillCursor `json:"submitterBackfill,omitempty"`
	CurrentSubmitterAttemptUID string                             `json:"currentSubmitterAttemptUid,omitempty"`
	SubmitterAttempts          []SubmitterAttempt                 `json:"submitterAttempts,omitempty"`
	SubmitterAttemptHistory    []SubmitterAttemptSummary          `json:"submitterAttemptHistory,omitempty"`
	SubmitterAttemptLimit      int                                `json:"submitterAttemptLimit,omitempty"`
	DroppedSubmitterAttempts   int                                `json:"droppedSubmitterAttempts,omitempty"`
	ExpectedPods               int                                `json:"expectedPods,omitempty"`
	ObservedPods               int                                `json:"observedPods,omitempty"`
	Conditions                 map[string]string                  `json:"conditions,omitempty"`
	LastActivityAt             map[string]time.Time               `json:"lastActivityAt,omitempty"`
	HangEmitted                map[string]bool                    `json:"hangEmitted,omitempty"`
	Metrics                    map[string]model.MetricSnapshot    `json:"metrics,omitempty"`
	Checkpoint                 *model.CheckpointSnapshot          `json:"checkpoint,omitempty"`
	RejectedDocuments          map[string]int                     `json:"rejectedDocuments,omitempty"`
	DrainQuietSince            *time.Time                         `json:"drainQuietSince,omitempty"`
	SealedAt                   *time.Time                         `json:"sealedAt,omitempty"`
	OrphanedAt                 *time.Time                         `json:"orphanedAt,omitempty"`
	LastSourceError            string                             `json:"lastSourceError,omitempty"`
	LastSuccessfulPoll         *time.Time                         `json:"lastSuccessfulPoll,omitempty"`
	Pending                    *PendingTransaction                `json:"pendingTransaction,omitempty"`
	Summary                    SnapshotSummary                    `json:"committedSnapshotSummary"`
	GCAt                       *time.Time                         `json:"gcAt,omitempty"`
}

type OpenSession struct {
	Name     string
	UID      string
	Identity model.WorkloadIdentity
	State    SessionState
}

type CommitRequest struct {
	Identity        model.WorkloadIdentity
	SessionName     string
	SessionUID      string
	State           SessionState
	ProposedState   SessionState
	Page            model.SourcePage
	NextParserState model.ParserState
	Observations    []model.Observation
	Slots           map[string]SlotRecord
	EpisodeWindow   time.Duration
	DetectedAt      time.Time
	AdvanceCursor   bool
	CloseStaleOpen  bool
}

func New(kubeconfig string, podsPerShard int, retention time.Duration) (*Client, error) {
	cfg, err := BuildConfig(kubeconfig)
	if err != nil {
		return nil, err
	}
	return NewFromConfig(cfg, podsPerShard, retention)
}

func BuildConfig(kubeconfig string) (*rest.Config, error) {
	var cfg *rest.Config
	var err error
	if kubeconfig != "" {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
	} else {
		cfg, err = rest.InClusterConfig()
		if err != nil {
			cfg, err = clientcmd.BuildConfigFromFlags("", clientcmd.RecommendedHomeFile)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("build Kubernetes config: %w", err)
	}
	return cfg, nil
}

func NewFromConfig(cfg *rest.Config, podsPerShard int, retention time.Duration) (*Client, error) {
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	core, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Client{dynamic: dc, core: core, podsPerShard: podsPerShard, retention: retention}, nil
}

func (c *Client) Discover(ctx context.Context) ([]model.WorkloadIdentity, error) {
	jobs, err := c.dynamic.Resource(PyTorchJobGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	result := make([]model.WorkloadIdentity, 0, len(jobs.Items))
	for i := range jobs.Items {
		job := &jobs.Items[i]
		labels := job.GetLabels()
		workloadID, workloadUID, dispatch, reason := managedIdentityLabels(labels)
		if reason != "" {
			log.Printf("skip PyTorchJob %s/%s: %s", job.GetNamespace(), job.GetName(), reason)
			continue
		}
		identity := model.WorkloadIdentity{
			Namespace: job.GetNamespace(), JobName: job.GetName(), PyTorchJobUID: string(job.GetUID()),
			WorkloadID: workloadID, WorkloadUID: workloadUID, Dispatch: dispatch,
			DispatchStart: job.GetCreationTimestamp().Time.UTC(), MainContainers: map[string]string{},
			CleanupGeneration: job.GetAnnotations()[cleanupGenerationKey],
		}
		identity.Terminal, identity.TerminalAt = terminalState(job)
		identity.Pods, err = c.pytorchPods(ctx, job, identity)
		if err != nil {
			return nil, fmt.Errorf("list pods for %s/%s: %w", identity.Namespace, identity.JobName, err)
		}
		result = append(result, identity)
	}

	rayJobs, err := c.dynamic.Resource(RayJobGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		log.Printf("list RayJobs: %v", err)
	} else {
		for i := range rayJobs.Items {
			job := &rayJobs.Items[i]
			labels := job.GetLabels()
			workloadID, workloadUID, dispatch, reason := managedIdentityLabels(labels)
			if reason != "" {
				log.Printf("skip RayJob %s/%s: %s", job.GetNamespace(), job.GetName(), reason)
				continue
			}
			identity := model.WorkloadIdentity{
				Namespace: job.GetNamespace(), JobName: job.GetName(), PyTorchJobUID: string(job.GetUID()),
				JobKind:            "RayJob",
				SubmissionMode:     raySubmissionMode(job),
				RayJobBackoffLimit: rayJobBackoffLimit(job),
				WorkloadID:         workloadID, WorkloadUID: workloadUID, Dispatch: dispatch,
				DispatchStart: job.GetCreationTimestamp().Time.UTC(), MainContainers: map[string]string{},
				CleanupGeneration: job.GetAnnotations()[cleanupGenerationKey],
			}
			identity.RaySubmissionID, _, _ = unstructured.NestedString(job.Object, "status", "jobId")
			identity.RayClusterName, _, _ = unstructured.NestedString(job.Object, "status", "rayClusterName")
			identity.RayNativeRetries, _, _ = unstructured.NestedInt64(job.Object, "status", "failed")
			app, _, _ := unstructured.NestedString(job.Object, "status", "jobStatus")
			deployment, _, _ := unstructured.NestedString(job.Object, "status", "jobDeploymentStatus")
			identity.RayRunning = app == "RUNNING" && deployment == "Running" && job.GetDeletionTimestamp() == nil
			identity.Terminal, identity.TerminalAt = rayJobTerminalState(job)
			identity.Pods, err = c.rayPods(ctx, job, identity)
			if err != nil {
				return nil, fmt.Errorf("list pods for RayJob %s/%s: %w", identity.Namespace, identity.JobName, err)
			}
			result = append(result, identity)
		}
	}
	return result, nil
}

func raySubmissionMode(job *unstructured.Unstructured) string {
	mode, _, _ := unstructured.NestedString(job.Object, "spec", "submissionMode")
	return mode
}

func (c *Client) pytorchPods(ctx context.Context, job *unstructured.Unstructured, identity model.WorkloadIdentity) ([]model.PodIdentity, error) {
	list, err := c.core.CoreV1().Pods(identity.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "training.kubeflow.org/job-name=" + identity.JobName})
	if err != nil {
		return nil, err
	}
	defaultMain := job.GetAnnotations()[mainContainerAnnotation]
	result := make([]model.PodIdentity, 0, len(list.Items))
	for i := range list.Items {
		pod := &list.Items[i]
		if !controlledBy(pod.OwnerReferences, job.GetUID()) {
			continue
		}
		if reason := podIdentityMismatch(pod.Labels, identity); reason != "" {
			log.Printf("skip Pod %s/%s for PyTorchJob %s: %s", pod.Namespace, pod.Name, identity.JobName, reason)
			continue
		}
		role := strings.ToLower(pod.Labels["training.kubeflow.org/replica-type"])
		if role != "master" && role != "worker" {
			continue
		}
		index, err := strconv.Atoi(pod.Labels["training.kubeflow.org/replica-index"])
		if err != nil {
			continue
		}
		mainContainer := defaultMain
		if mainContainer == "" && len(pod.Spec.Containers) > 0 {
			mainContainer = pod.Spec.Containers[0].Name
		}
		ready, readySince := podReady(pod)
		containerID := ""
		var restartCount int32
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == mainContainer {
				containerID, restartCount = status.ContainerID, status.RestartCount
				break
			}
		}
		result = append(result, model.PodIdentity{
			Name: pod.Name, UID: string(pod.UID), Node: pod.Spec.NodeName, Role: role,
			ReplicaIndex: index, ContainerName: mainContainer, ContainerID: containerID,
			RestartCount: restartCount, Ready: ready, ReadySince: readySince,
			FirstObserved: time.Now().UTC(),
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Role == result[j].Role {
			return result[i].ReplicaIndex < result[j].ReplicaIndex
		}
		return result[i].Role < result[j].Role
	})
	return result, nil
}

func managedIdentityLabels(labels map[string]string) (workloadID, workloadUID, dispatch, reason string) {
	workloadID = strings.TrimSpace(labels[workloadIDLabel])
	if workloadID == "" {
		return "", "", "", "missing " + workloadIDLabel
	}
	workloadUID = strings.TrimSpace(labels[workloadUIDLabel])
	if workloadUID == "" {
		return "", "", "", "missing " + workloadUIDLabel
	}
	dispatch = strings.TrimSpace(labels[dispatchLabel])
	value, err := strconv.Atoi(dispatch)
	if err != nil || value <= 0 {
		return "", "", "", "missing or invalid " + dispatchLabel
	}
	return workloadID, workloadUID, dispatch, ""
}

func podIdentityMismatch(labels map[string]string, identity model.WorkloadIdentity) string {
	wid, uid, dispatch, reason := managedIdentityLabels(labels)
	if reason != "" {
		return reason
	}
	if wid != identity.WorkloadID {
		return workloadIDLabel + " mismatch"
	}
	if uid != identity.WorkloadUID {
		return workloadUIDLabel + " mismatch"
	}
	if dispatch != identity.Dispatch {
		return dispatchLabel + " mismatch"
	}
	return ""
}

func controlledBy(refs []metav1.OwnerReference, uid types.UID) bool {
	for _, ref := range refs {
		if ref.UID == uid && ref.Controller != nil && *ref.Controller {
			return true
		}
	}
	return false
}

func podReady(pod *corev1.Pod) (bool, time.Time) {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
			return true, condition.LastTransitionTime.Time.UTC()
		}
	}
	return false, time.Time{}
}

func (c *Client) rayPods(ctx context.Context, job *unstructured.Unstructured, identity model.WorkloadIdentity) ([]model.PodIdentity, error) {
	clusterName, _, _ := unstructured.NestedString(job.Object, "status", "rayClusterName")
	if clusterName == "" {
		return nil, nil
	}
	list, err := c.core.CoreV1().Pods(identity.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "ray.io/cluster=" + clusterName})
	if err != nil {
		return nil, err
	}
	defaultMain := job.GetAnnotations()[mainContainerAnnotation]
	result := make([]model.PodIdentity, 0, len(list.Items))
	workerIndex := 0
	// Stable order: sort pod names before assigning indices.
	podList := make([]*corev1.Pod, 0, len(list.Items))
	for i := range list.Items {
		podList = append(podList, &list.Items[i])
	}
	sort.Slice(podList, func(i, j int) bool { return podList[i].Name < podList[j].Name })
	for _, pod := range podList {
		if reason := podIdentityMismatch(pod.Labels, identity); reason != "" {
			log.Printf("skip Pod %s/%s for RayJob %s: %s", pod.Namespace, pod.Name, identity.JobName, reason)
			continue
		}
		nodeType := strings.ToLower(pod.Labels["ray.io/node-type"])
		var role string
		var index int
		switch nodeType {
		case "head":
			role, index = "master", 0
		case "worker":
			role, index = "worker", workerIndex
			workerIndex++
		default:
			continue
		}
		mainContainer := defaultMain
		if mainContainer == "" && len(pod.Spec.Containers) > 0 {
			mainContainer = pod.Spec.Containers[0].Name
		}
		ready, readySince := podReady(pod)
		containerID := ""
		var restartCount int32
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == mainContainer {
				containerID, restartCount = status.ContainerID, status.RestartCount
				break
			}
		}
		result = append(result, model.PodIdentity{
			Name: pod.Name, UID: string(pod.UID), Node: pod.Spec.NodeName, Role: role,
			RayClusterName: clusterName,
			ReplicaIndex:   index, ContainerName: mainContainer, ContainerID: containerID,
			RestartCount: restartCount, Ready: ready, ReadySince: readySince,
			FirstObserved: time.Now().UTC(),
		})
	}
	return result, nil
}

// FindRaySubmitters discovers all verified submitter Pod attempts owned by a
// K8sJobMode RayJob. The caller invokes it on every existing reconcile cycle
// until the RayJob reaches a terminal state.
func (c *Client) FindRaySubmitters(ctx context.Context, identity model.WorkloadIdentity) ([]model.PodIdentity, error) {
	if identity.JobKind != "RayJob" {
		return nil, fmt.Errorf("submitter discovery requires a RayJob identity")
	}
	selector := labels.SelectorFromSet(labels.Set{
		workloadIDLabel:  identity.WorkloadID,
		workloadUIDLabel: identity.WorkloadUID,
	}).String()
	list, err := c.core.CoreV1().Pods(identity.Namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return nil, err
	}
	sort.Slice(list.Items, func(i, j int) bool {
		if list.Items[i].CreationTimestamp.Time.Equal(list.Items[j].CreationTimestamp.Time) {
			return list.Items[i].Name > list.Items[j].Name
		}
		return list.Items[i].CreationTimestamp.Time.After(list.Items[j].CreationTimestamp.Time)
	})
	result := make([]model.PodIdentity, 0, len(list.Items))
	for i := range list.Items {
		pod := &list.Items[i]
		if pod.Labels[workloadIDLabel] != identity.WorkloadID || pod.Labels[workloadUIDLabel] != identity.WorkloadUID {
			continue
		}
		var jobRef *metav1.OwnerReference
		for j := range pod.OwnerReferences {
			ref := &pod.OwnerReferences[j]
			if ref.APIVersion == "batch/v1" && ref.Kind == "Job" && ref.Controller != nil && *ref.Controller {
				jobRef = ref
				break
			}
		}
		if jobRef == nil || jobRef.Name == "" || jobRef.UID == "" {
			continue
		}
		batchJob, err := c.core.BatchV1().Jobs(identity.Namespace).Get(ctx, jobRef.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			// BatchJob may not exist yet during first discovery or may be
			// cleaned up. Keep polling on the next existing controller cycle.
			continue
		}
		if err != nil {
			return nil, err
		}
		if batchJob.UID != jobRef.UID {
			continue
		}
		ownedByRayJob := false
		for _, ref := range batchJob.OwnerReferences {
			if ref.APIVersion == "ray.io/v1" && ref.Kind == "RayJob" && ref.Name == identity.JobName &&
				string(ref.UID) == identity.PyTorchJobUID && ref.Controller != nil && *ref.Controller {
				ownedByRayJob = true
				break
			}
		}
		if !ownedByRayJob {
			continue
		}
		mainContainer := strings.TrimSpace(pod.Annotations[mainContainerAnnotation])
		if mainContainer == "" {
			continue
		}
		declared := false
		for _, container := range pod.Spec.Containers {
			if container.Name == mainContainer {
				declared = true
				break
			}
		}
		if !declared || pod.UID == "" {
			continue
		}
		var containerID string
		var restartCount int32
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == mainContainer {
				containerID, restartCount = status.ContainerID, status.RestartCount
				break
			}
		}
		if containerID == "" {
			// Keep this Pod out of identity slots until its main container has
			// a usable ID. Existing complete attempts remain tracked meanwhile.
			continue
		}
		backoffLimit := int32(6) // Kubernetes Job API default.
		if batchJob.Spec.BackoffLimit != nil {
			backoffLimit = *batchJob.Spec.BackoffLimit
		}
		ready, readySince := podReady(pod)
		var terminatedAt *time.Time
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			for _, status := range pod.Status.ContainerStatuses {
				if status.Name == mainContainer && status.State.Terminated != nil && !status.State.Terminated.FinishedAt.IsZero() {
					value := status.State.Terminated.FinishedAt.Time.UTC()
					terminatedAt = &value
					break
				}
			}
			if terminatedAt == nil {
				value := time.Now().UTC()
				if pod.DeletionTimestamp != nil {
					value = pod.DeletionTimestamp.Time.UTC()
				}
				terminatedAt = &value
			}
		}
		var submissionID string
		for _, container := range pod.Spec.Containers {
			if container.Name == mainContainer {
				for _, env := range container.Env {
					if env.Name == "RAY_JOB_SUBMISSION_ID" && env.ValueFrom == nil {
						submissionID = env.Value
					}
				}
			}
		}
		createdAt := pod.CreationTimestamp.Time.UTC()
		result = append(result, model.PodIdentity{
			Name: pod.Name, UID: string(pod.UID), Node: pod.Spec.NodeName, Role: "submitter",
			RaySubmissionID: submissionID,
			ReplicaIndex:    0, ContainerName: mainContainer, ContainerID: containerID,
			RestartCount: restartCount, Ready: ready, ReadySince: readySince,
			FirstObserved: time.Now().UTC(), CreatedAt: createdAt, PodPhase: string(pod.Status.Phase),
			TerminatedAt: terminatedAt, BatchJobUID: string(batchJob.UID),
			BatchJobBackoffLimit: int(backoffLimit),
		})
	}
	return result, nil
}

// FindRaySubmitter preserves the original single-candidate API for callers
// that only need the newest complete Pod.
func (c *Client) FindRaySubmitter(ctx context.Context, identity model.WorkloadIdentity) (*model.PodIdentity, error) {
	attempts, err := c.FindRaySubmitters(ctx, identity)
	if err != nil || len(attempts) == 0 {
		return nil, err
	}
	return &attempts[0], nil
}

func rayJobBackoffLimit(job *unstructured.Unstructured) int {
	value, found, _ := unstructured.NestedInt64(job.Object, "spec", "backoffLimit")
	if !found || value < 0 {
		return 0
	}
	return int(value)
}

func rayJobTerminalState(job *unstructured.Unstructured) (bool, *time.Time) {
	deployStatus, _, _ := unstructured.NestedString(job.Object, "status", "jobDeploymentStatus")
	// jobStatus describes one application attempt. FAILED (and a stale endTime)
	// can remain visible while KubeRay is still Running/Retrying/Initializing.
	// Only its deployment lifecycle decides when the analysis Session may drain.
	switch deployStatus {
	case "Complete", "Failed", "Suspended":
	default:
		return false, nil
	}
	endTime, _, _ := unstructured.NestedString(job.Object, "status", "endTime")
	if t, err := time.Parse(time.RFC3339, endTime); err == nil {
		t = t.UTC()
		return true, &t
	}
	now := time.Now().UTC()
	return true, &now
}

func terminalState(job *unstructured.Unstructured) (bool, *time.Time) {
	conditions, _, _ := unstructured.NestedSlice(job.Object, "status", "conditions")
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok || condition["status"] != "True" {
			continue
		}
		typeName, _ := condition["type"].(string)
		if typeName != "Succeeded" && typeName != "Failed" {
			continue
		}
		if value, ok := condition["lastTransitionTime"].(string); ok {
			if parsed, err := time.Parse(time.RFC3339, value); err == nil {
				parsed = parsed.UTC()
				return true, &parsed
			}
		}
		now := time.Now().UTC()
		return true, &now
	}
	return false, nil
}

func SessionName(identity model.WorkloadIdentity) string {
	hash := sha256.Sum256([]byte(identity.WorkloadUID + "\x00" + identity.Dispatch + "\x00" + identity.PyTorchJobUID))
	return "ta-" + hex.EncodeToString(hash[:10])
}

func (c *Client) LoadOrCreateSession(ctx context.Context, identity model.WorkloadIdentity) (OpenSession, error) {
	name := SessionName(identity)
	resource := c.dynamic.Resource(SessionGVR).Namespace(identity.Namespace)
	object, err := resource.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		object = sessionObject(name, identity)
		object, err = resource.Create(ctx, object, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			object, err = resource.Get(ctx, name, metav1.GetOptions{})
		}
	}
	if err != nil {
		return OpenSession{}, err
	}
	if err := validateSessionObject(object, identity, name); err != nil {
		return OpenSession{}, err
	}
	// jobKind was added after the first CRD version. Keep the label as a
	// durable fallback while clusters roll out the updated CRD, and repair old
	// Sessions that were created before the label existed.
	if err := c.ensureJobKindLabel(ctx, resource, name, identity.JobKind); err != nil {
		return OpenSession{}, err
	}
	if err := c.ensureSubmissionModeLabel(ctx, resource, name, identity.SubmissionMode); err != nil {
		return OpenSession{}, err
	}
	state, err := decodeState(object)
	if err != nil {
		return OpenSession{}, err
	}
	if len(identity.Pods) > state.ExpectedPods {
		state.ExpectedPods = len(identity.Pods)
	}
	return OpenSession{Name: name, UID: string(object.GetUID()), Identity: identity, State: state}, nil
}

func sessionObject(name string, identity model.WorkloadIdentity) *unstructured.Unstructured {
	labels := map[string]any{
		workloadHashLabel: shortHash(identity.WorkloadUID), "analysis.primus-safe.io/dispatch": identity.Dispatch,
		openLabel: "true", phaseLabel: "running",
	}
	if identity.JobKind != "" {
		labels[jobKindLabel] = identity.JobKind
	}
	if identity.SubmissionMode != "" {
		labels[submissionModeLabel] = identity.SubmissionMode
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "analysis.primus-safe.io/v1alpha1", "kind": "TrainingAnalysisSession",
		"metadata": map[string]any{"name": name, "namespace": identity.Namespace, "labels": labels},
		"spec": map[string]any{
			"mode": "Analysis", "workloadID": identity.WorkloadID, "workloadUID": identity.WorkloadUID,
			"dispatch": identity.Dispatch, "pytorchJobName": identity.JobName,
			"pytorchJobUID": identity.PyTorchJobUID, "dispatchStart": identity.DispatchStart.Format(time.RFC3339Nano),
			"jobKind":        identity.JobKind,
			"submissionMode": identity.SubmissionMode,
		},
	}}
}

func validateSessionObject(object *unstructured.Unstructured, identity model.WorkloadIdentity, name string) error {
	fields := map[string]string{"workloadID": identity.WorkloadID, "workloadUID": identity.WorkloadUID, "dispatch": identity.Dispatch, "pytorchJobName": identity.JobName, "pytorchJobUID": identity.PyTorchJobUID}
	for field, want := range fields {
		got, _, _ := unstructured.NestedString(object.Object, "spec", field)
		if got != want {
			return fmt.Errorf("Session %s immutable %s=%q, want %q", name, field, got, want)
		}
	}
	storedKind, _, _ := unstructured.NestedString(object.Object, "spec", "jobKind")
	if storedKind == "" {
		storedKind = object.GetLabels()[jobKindLabel]
	}
	// Older CRDs silently pruned spec.jobKind. An empty value is therefore a
	// legacy marker, not a mismatch; the live workload identity remains the
	// source of truth for the current reconciliation.
	if storedKind != "" && storedKind != identity.JobKind {
		return fmt.Errorf("Session %s immutable jobKind=%q, want %q", name, storedKind, identity.JobKind)
	}
	storedSubmissionMode, _, _ := unstructured.NestedString(object.Object, "spec", "submissionMode")
	if storedSubmissionMode == "" {
		storedSubmissionMode = object.GetLabels()[submissionModeLabel]
	}
	if storedSubmissionMode != "" && storedSubmissionMode != identity.SubmissionMode {
		return fmt.Errorf("Session %s immutable submissionMode=%q, want %q", name, storedSubmissionMode, identity.SubmissionMode)
	}
	if SessionName(identity) != name {
		return fmt.Errorf("Session %s failed deterministic identity validation", name)
	}
	return nil
}

func (c *Client) ensureJobKindLabel(ctx context.Context, resource dynamic.ResourceInterface, name, jobKind string) error {
	return c.ensureSessionIdentityLabel(ctx, resource, name, jobKindLabel, jobKind)
}

func (c *Client) ensureSubmissionModeLabel(ctx context.Context, resource dynamic.ResourceInterface, name, mode string) error {
	return c.ensureSessionIdentityLabel(ctx, resource, name, submissionModeLabel, mode)
}

func (c *Client) ensureSessionIdentityLabel(ctx context.Context, resource dynamic.ResourceInterface, name, key, value string) error {
	if value == "" {
		return nil
	}
	for attempt := 0; attempt < 5; attempt++ {
		object, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		labels := object.GetLabels()
		if labels != nil && labels[key] == value {
			return nil
		}
		if labels == nil {
			labels = map[string]string{}
		}
		labels[key] = value
		object.SetLabels(labels)
		if _, err = resource.Update(ctx, object, metav1.UpdateOptions{}); err == nil {
			return nil
		}
		if !apierrors.IsConflict(err) {
			return err
		}
	}
	return fmt.Errorf("repair Session %s label %s: too many conflicts", key, name)
}

func newState() SessionState {
	state := SessionState{SchemaVersion: model.ProtocolVersion, Phase: "Running"}
	state.ensureMaps()
	return state
}

func decodeState(object *unstructured.Unstructured) (SessionState, error) {
	state := newState()
	if raw, found, _ := unstructured.NestedFieldNoCopy(object.Object, "status", "state"); found {
		data, _ := json.Marshal(raw)
		if err := json.Unmarshal(data, &state); err != nil {
			return SessionState{}, fmt.Errorf("decode Session state: %w", err)
		}
	}
	state.ensureMaps()
	return state, nil
}

func (s *SessionState) ensureMaps() {
	if s.SchemaVersion == "" {
		s.SchemaVersion = model.ProtocolVersion
	}
	if s.Phase == "" {
		s.Phase = "Running"
	}
	if s.PartitionCursors == nil {
		s.PartitionCursors = map[string]model.PartitionCursor{}
	}
	if s.SubmitterBackfill == nil {
		s.SubmitterBackfill = map[string]SubmitterBackfillCursor{}
	}
	if s.Conditions == nil {
		s.Conditions = map[string]string{}
	}
	if s.LastActivityAt == nil {
		s.LastActivityAt = map[string]time.Time{}
	}
	if s.HangEmitted == nil {
		s.HangEmitted = map[string]bool{}
	}
	if s.Metrics == nil {
		s.Metrics = map[string]model.MetricSnapshot{}
	}
	if s.RejectedDocuments == nil {
		s.RejectedDocuments = map[string]int{}
	}
}

func (s *SessionState) EnsureMaps() { s.ensureMaps() }

func (c *Client) SaveSession(ctx context.Context, namespace, name string, state SessionState) error {
	state.ensureMaps()
	resource := c.dynamic.Resource(SessionGVR).Namespace(namespace)
	for attempt := 0; attempt < 6; attempt++ {
		object, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if len(data) > model.MaxObjectBytes {
			return fmt.Errorf("SessionObjectTooLarge: %d bytes", len(data))
		}
		var stateMap map[string]any
		if err := json.Unmarshal(data, &stateMap); err != nil {
			return err
		}
		if err := unstructured.SetNestedField(object.Object, stateMap, "status", "state"); err != nil {
			return err
		}
		if _, err = resource.UpdateStatus(ctx, object, metav1.UpdateOptions{}); err == nil {
			return c.repairSessionLabels(ctx, namespace, name, state.Phase)
		}
		if !apierrors.IsConflict(err) {
			return err
		}
	}
	return fmt.Errorf("update Session %s/%s: too many conflicts", namespace, name)
}

func (c *Client) repairSessionLabels(ctx context.Context, namespace, name, phase string) error {
	resource := c.dynamic.Resource(SessionGVR).Namespace(namespace)
	for attempt := 0; attempt < 5; attempt++ {
		object, err := resource.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		labels := object.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		wantOpen, wantPhase := strconv.FormatBool(phase != "Sealed"), strings.ToLower(phase)
		if labels[openLabel] == wantOpen && labels[phaseLabel] == wantPhase {
			return nil
		}
		labels[openLabel], labels[phaseLabel] = wantOpen, wantPhase
		object.SetLabels(labels)
		if _, err = resource.Update(ctx, object, metav1.UpdateOptions{}); err == nil {
			return nil
		}
		if !apierrors.IsConflict(err) {
			return err
		}
	}
	return fmt.Errorf("repair Session labels %s/%s: too many conflicts", namespace, name)
}

func (c *Client) ListOpenSessions(ctx context.Context) ([]OpenSession, error) {
	result := []OpenSession{}
	continueToken := ""
	for {
		list, err := c.dynamic.Resource(SessionGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{LabelSelector: openLabel + "=true", Limit: 100, Continue: continueToken})
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			object := &list.Items[i]
			mode, _, _ := unstructured.NestedString(object.Object, "spec", "mode")
			if mode == "CleanupAck" {
				continue
			}
			identity, err := identityFromSession(object)
			if err != nil {
				return nil, err
			}
			state, err := decodeState(object)
			if err != nil {
				return nil, err
			}
			pods, _, err := c.LoadSlots(ctx, object.GetNamespace(), object.GetName(), state.CommittedEpoch)
			if err != nil {
				return nil, err
			}
			identity.Pods = latestPods(pods)
			identity.Terminal, identity.Orphan = true, true
			result = append(result, OpenSession{Name: object.GetName(), UID: string(object.GetUID()), Identity: identity, State: state})
		}
		continueToken = list.GetContinue()
		if continueToken == "" {
			break
		}
	}
	return result, nil
}

func identityFromSession(object *unstructured.Unstructured) (model.WorkloadIdentity, error) {
	get := func(field string) string {
		value, _, _ := unstructured.NestedString(object.Object, "spec", field)
		return value
	}
	start, err := time.Parse(time.RFC3339Nano, get("dispatchStart"))
	if err != nil {
		return model.WorkloadIdentity{}, fmt.Errorf("Session %s/%s dispatchStart: %w", object.GetNamespace(), object.GetName(), err)
	}
	jobKind := get("jobKind")
	if jobKind == "" {
		jobKind = object.GetLabels()[jobKindLabel]
	}
	submissionMode := get("submissionMode")
	if submissionMode == "" {
		submissionMode = object.GetLabels()[submissionModeLabel]
	}
	identity := model.WorkloadIdentity{Namespace: object.GetNamespace(), WorkloadID: get("workloadID"), WorkloadUID: get("workloadUID"), Dispatch: get("dispatch"), JobName: get("pytorchJobName"), PyTorchJobUID: get("pytorchJobUID"), JobKind: jobKind, SubmissionMode: submissionMode, DispatchStart: start.UTC(), MainContainers: map[string]string{}}
	if err := model.ValidateIdentity(identity); err != nil {
		return model.WorkloadIdentity{}, fmt.Errorf("Session %s/%s: %w", object.GetNamespace(), object.GetName(), err)
	}
	return identity, nil
}

func latestPods(values []model.PodIdentity) []model.PodIdentity {
	latest := map[string]model.PodIdentity{}
	for _, pod := range values {
		key := pod.Role + "/" + strconv.Itoa(pod.ReplicaIndex)
		if old, found := latest[key]; !found || pod.FirstObserved.After(old.FirstObserved) {
			latest[key] = pod
		}
	}
	result := make([]model.PodIdentity, 0, len(latest))
	for _, pod := range latest {
		result = append(result, pod)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func shortHash(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:10])
}

func sanitizeLabel(value string) string {
	value = strings.ToLower(value)
	value = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, value)
	if len(value) > 63 {
		value = value[:63]
	}
	return strings.Trim(value, "-_.")
}
