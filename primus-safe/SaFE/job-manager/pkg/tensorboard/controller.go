/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package tensorboard

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apitypes "k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	ctrlruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	dbclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client"
	dbutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/utils"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	"github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/syncer"
)

const (
	reconcilePeriod     = 5 * time.Second
	containerName       = "tensorboard"
	port                = 6006
	managedByLabel      = "app.kubernetes.io/managed-by"
	componentLabel      = "app.kubernetes.io/component"
	sessionUIDLabel     = "primus-safe.tensorboard/session-uid"
	workloadUIDLabel    = "primus-safe.tensorboard/workload-uid"
	revokedLabel        = "primus-safe.tensorboard/revoked"
	grantComponentLabel = "primus-safe.tensorboard/grant"
	grantSessionLabel   = "primus-safe.tensorboard/session-uid"
)

type Reconciler struct {
	client.Client
	clusterClientSets *commonutils.ObjectManager
	dbClient          dbclient.Interface
}

func SetupController(mgr manager.Manager) error {
	var database dbclient.Interface
	if commonconfig.IsDBEnable() {
		database = dbclient.NewClient()
	}
	r := &Reconciler{Client: mgr.GetClient(), clusterClientSets: commonutils.NewObjectManagerSingleton(), dbClient: database}
	if err := ctrlruntime.NewControllerManagedBy(mgr).For(&v1.TensorBoardSession{}).Complete(r); err != nil {
		return err
	}
	klog.Info("Setup TensorBoard Session Controller successfully")
	return nil
}

func (r *Reconciler) Reconcile(ctx context.Context, req ctrlruntime.Request) (ctrlruntime.Result, error) {
	session := &v1.TensorBoardSession{}
	if err := r.Get(ctx, req.NamespacedName, session); err != nil {
		return ctrlruntime.Result{}, client.IgnoreNotFound(err)
	}

	if !session.DeletionTimestamp.IsZero() {
		if controllerutil.ContainsFinalizer(session, v1.TensorBoardSessionFinalizer) {
			if err := r.cleanup(ctx, session); err != nil {
				return r.setStatus(ctx, session, v1.TensorBoardSessionRevoking, cleanupMessage(err), reconcilePeriod)
			}
			controllerutil.RemoveFinalizer(session, v1.TensorBoardSessionFinalizer)
			if err := r.Update(ctx, session); err != nil {
				return ctrlruntime.Result{}, err
			}
		}
		return ctrlruntime.Result{}, nil
	}

	// Old retention-era objects are never retained by this controller.
	legacy := session.Spec.EndTime != nil || session.Spec.ExpiresAt != nil || session.Status.Phase == v1.TensorBoardSessionExpired || session.Status.Phase == v1.TensorBoardSessionCleanupPending
	running, terminal, message := r.workloadState(ctx, session)
	if session.Spec.DeleteNow || legacy || terminal {
		if session.Status.Phase != v1.TensorBoardSessionRevoking {
			session.Status.RevocationGeneration++
			return r.setStatus(ctx, session, v1.TensorBoardSessionRevoking, "TensorBoard access revoked; cleanup in progress", 0)
		}
		if err := r.cleanup(ctx, session); err != nil {
			return r.setStatus(ctx, session, v1.TensorBoardSessionRevoking, cleanupMessage(err), reconcilePeriod)
		}
		if err := r.Delete(ctx, session); err != nil && !apierrors.IsNotFound(err) {
			return ctrlruntime.Result{}, err
		}
		return ctrlruntime.Result{}, nil
	}
	if !running {
		return r.setStatus(ctx, session, v1.TensorBoardSessionWaitingForDispatch, message, reconcilePeriod)
	}

	clientSets, err := syncer.GetClusterClientSets(r.clusterClientSets, session.Spec.ClusterID)
	if err != nil {
		return r.setStatus(ctx, session, v1.TensorBoardSessionUnavailable, "data cluster is unavailable", reconcilePeriod)
	}
	cs := clientSets.ClientFactory().ClientSet()
	policy, err := reconcileNetworkPolicy(ctx, cs.NetworkingV1().NetworkPolicies(session.Spec.Workspace), session)
	if err != nil {
		return r.setStatus(ctx, session, v1.TensorBoardSessionUnavailable, safeMessage(err), reconcilePeriod)
	}
	service, err := reconcileService(ctx, cs.CoreV1().Services(session.Spec.Workspace), session)
	if err != nil {
		return r.setStatus(ctx, session, v1.TensorBoardSessionUnavailable, safeMessage(err), reconcilePeriod)
	}
	deployment, err := reconcileDeployment(ctx, cs.AppsV1().Deployments(session.Spec.Workspace), session)
	if err != nil {
		return r.setStatus(ctx, session, v1.TensorBoardSessionUnavailable, safeMessage(err), reconcilePeriod)
	}

	session.Status.NetworkPolicyUID = string(policy.UID)
	session.Status.DeploymentUID = string(deployment.UID)
	session.Status.ServiceUID = string(service.UID)
	if deployment.Status.AvailableReplicas > 0 {
		return r.setStatus(ctx, session, v1.TensorBoardSessionReady, "", reconcilePeriod)
	}
	missingExecutable, imageError, detail := inspectPodStartup(ctx, cs, session)
	if missingExecutable && !session.Status.UsePythonModule {
		session.Status.UsePythonModule = true
		return r.setStatus(ctx, session, v1.TensorBoardSessionStarting, "tensorboard executable not found; retrying with python -m tensorboard.main", 0)
	}
	if missingExecutable && session.Status.UsePythonModule {
		return r.setStatus(ctx, session, v1.TensorBoardSessionUnavailable, "训练镜像中未找到可用的 TensorBoard 程序", reconcilePeriod)
	}
	if imageError {
		return r.setStatus(ctx, session, v1.TensorBoardSessionUnavailable, detail, reconcilePeriod)
	}
	return r.setStatus(ctx, session, v1.TensorBoardSessionStarting, "TensorBoard is starting", reconcilePeriod)
}

func (r *Reconciler) workloadState(ctx context.Context, session *v1.TensorBoardSession) (running, terminal bool, message string) {
	workload := &v1.Workload{}
	liveErr := r.Get(ctx, client.ObjectKey{Name: session.Spec.WorkloadID}, workload)
	if liveErr == nil {
		if string(workload.UID) != session.Spec.WorkloadUID {
			return false, true, "workload UID no longer matches"
		}
		if workload.IsEnd() || workload.Status.EndTime != nil {
			return false, true, "training has ended"
		}
		if r.dbClient != nil {
			record, dbErr := r.dbClient.GetWorkload(ctx, session.Spec.WorkloadID)
			if dbErr != nil {
				return false, false, "unable to verify persisted training state"
			}
			if uid := dbutils.ParseNullString(record.WorkloadUId); uid != "" && uid != session.Spec.WorkloadUID {
				return false, true, "persisted workload UID no longer matches"
			}
			phase := v1.WorkloadPhase(dbutils.ParseNullString(record.Phase))
			if phase == v1.WorkloadSucceeded || phase == v1.WorkloadFailed || phase == v1.WorkloadStopped || !dbutils.ParseNullTime(record.EndTime).IsZero() {
				return false, true, "persisted training state is terminal"
			}
		}
		if workload.Status.Phase == v1.WorkloadRunning {
			return true, false, ""
		}
		return false, false, "等待训练容器开始运行"
	}
	if !apierrors.IsNotFound(liveErr) {
		return false, false, "unable to read live training state"
	}
	if r.dbClient == nil {
		return false, true, "training no longer exists"
	}
	record, dbErr := r.dbClient.GetWorkload(ctx, session.Spec.WorkloadID)
	if dbErr != nil {
		return false, false, "unable to verify persisted training state"
	}
	if dbutils.ParseNullString(record.WorkloadUId) != session.Spec.WorkloadUID {
		return false, true, "persisted workload UID no longer matches"
	}
	phase := v1.WorkloadPhase(dbutils.ParseNullString(record.Phase))
	if phase == v1.WorkloadSucceeded || phase == v1.WorkloadFailed || phase == v1.WorkloadStopped || !dbutils.ParseNullTime(record.EndTime).IsZero() {
		return false, true, "persisted training state is terminal"
	}
	if phase == v1.WorkloadRunning {
		return true, false, ""
	}
	return false, false, "live training state is unavailable"
}

// inspectPodStartup keeps untrusted container errors out of the UI and maps
// only the two actionable failure classes used by the first implementation.
func inspectPodStartup(ctx context.Context, cs kubernetes.Interface, session *v1.TensorBoardSession) (bool, bool, string) {
	pods, err := cs.CoreV1().Pods(session.Spec.Workspace).List(ctx, metav1.ListOptions{LabelSelector: sessionUIDLabel + "=" + string(session.UID)})
	if err != nil {
		return false, false, ""
	}
	for i := range pods.Items {
		for _, status := range pods.Items[i].Status.ContainerStatuses {
			if status.Name != containerName || status.State.Waiting == nil {
				continue
			}
			reason, msg := status.State.Waiting.Reason, strings.ToLower(status.State.Waiting.Message)
			missing := strings.Contains(msg, "executable file not found") || strings.Contains(msg, "exec: \"tensorboard\"") || strings.Contains(msg, "no module named tensorboard")
			if missing {
				return true, false, ""
			}
			if strings.Contains(reason, "ImagePull") || reason == "ErrImagePull" {
				return false, true, "无法拉取训练镜像，TensorBoard 启动失败"
			}
		}
	}
	return false, false, ""
}

func safeMessage(err error) string {
	if apierrors.IsForbidden(err) {
		return "TensorBoard resource access was denied"
	}
	if apierrors.IsInvalid(err) {
		return "TensorBoard resource configuration is invalid"
	}
	return "TensorBoard resources are unavailable"
}

func cleanupMessage(err error) string {
	if err == nil {
		return "TensorBoard cleanup in progress"
	}
	return "TensorBoard access revoked; cleanup in progress"
}

func (r *Reconciler) setStatus(ctx context.Context, session *v1.TensorBoardSession, phase v1.TensorBoardSessionPhase, message string, after time.Duration) (ctrlruntime.Result, error) {
	old := session.Status.DeepCopy()
	now := metav1.Now()
	session.Status.Phase, session.Status.Message, session.Status.LastReconcileTime = phase, message, &now
	session.Status.ObservedGeneration = session.Generation
	if !reflect.DeepEqual(old, &session.Status) {
		if err := r.Status().Update(ctx, session); err != nil {
			return ctrlruntime.Result{}, err
		}
	}
	return ctrlruntime.Result{RequeueAfter: after}, nil
}

func labelsFor(session *v1.TensorBoardSession) map[string]string {
	return map[string]string{managedByLabel: "primus-safe", componentLabel: "tensorboard", sessionUIDLabel: string(session.UID), workloadUIDLabel: session.Spec.WorkloadUID}
}

type networkPolicyAPI interface {
	Get(context.Context, string, metav1.GetOptions) (*networkingv1.NetworkPolicy, error)
	Create(context.Context, *networkingv1.NetworkPolicy, metav1.CreateOptions) (*networkingv1.NetworkPolicy, error)
	Update(context.Context, *networkingv1.NetworkPolicy, metav1.UpdateOptions) (*networkingv1.NetworkPolicy, error)
}

func reconcileNetworkPolicy(ctx context.Context, api networkPolicyAPI, session *v1.TensorBoardSession) (*networkingv1.NetworkPolicy, error) {
	labels := labelsFor(session)
	desired := &networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: session.Name, Namespace: session.Spec.Workspace, Labels: labels}, Spec: networkingv1.NetworkPolicySpec{
		PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{sessionUIDLabel: string(session.UID), componentLabel: "tensorboard"}},
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}, Egress: []networkingv1.NetworkPolicyEgressRule{},
	}}
	existing, err := api.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return api.Create(ctx, desired, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, err
	}
	if existing.Labels[sessionUIDLabel] != string(session.UID) {
		return nil, fmt.Errorf("refusing to adopt an unrelated TensorBoard NetworkPolicy")
	}
	desired.ResourceVersion = existing.ResourceVersion
	return api.Update(ctx, desired, metav1.UpdateOptions{})
}

type serviceAPI interface {
	Get(context.Context, string, metav1.GetOptions) (*corev1.Service, error)
	Create(context.Context, *corev1.Service, metav1.CreateOptions) (*corev1.Service, error)
	Update(context.Context, *corev1.Service, metav1.UpdateOptions) (*corev1.Service, error)
}

func reconcileService(ctx context.Context, api serviceAPI, session *v1.TensorBoardSession) (*corev1.Service, error) {
	desired := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: session.Name, Namespace: session.Spec.Workspace, Labels: labelsFor(session)}, Spec: corev1.ServiceSpec{
		Selector: map[string]string{sessionUIDLabel: string(session.UID), componentLabel: "tensorboard"}, Ports: []corev1.ServicePort{{Name: "http", Port: port, TargetPort: intstr.FromInt32(port)}}, Type: corev1.ServiceTypeClusterIP,
	}}
	existing, err := api.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return api.Create(ctx, desired, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, err
	}
	if existing.Labels[sessionUIDLabel] != string(session.UID) {
		return nil, fmt.Errorf("refusing to adopt an unrelated TensorBoard Service")
	}
	desired.ResourceVersion, desired.Spec.ClusterIP, desired.Spec.ClusterIPs = existing.ResourceVersion, existing.Spec.ClusterIP, existing.Spec.ClusterIPs
	desired.Spec.IPFamilies, desired.Spec.IPFamilyPolicy = existing.Spec.IPFamilies, existing.Spec.IPFamilyPolicy
	return api.Update(ctx, desired, metav1.UpdateOptions{})
}

type deploymentAPI interface {
	Get(context.Context, string, metav1.GetOptions) (*appsv1.Deployment, error)
	Create(context.Context, *appsv1.Deployment, metav1.CreateOptions) (*appsv1.Deployment, error)
	Update(context.Context, *appsv1.Deployment, metav1.UpdateOptions) (*appsv1.Deployment, error)
}

func reconcileDeployment(ctx context.Context, api deploymentAPI, session *v1.TensorBoardSession) (*appsv1.Deployment, error) {
	labels := labelsFor(session)
	volumeMount := corev1.VolumeMount{Name: "logs", MountPath: session.Spec.Storage.MountPath, SubPath: session.Spec.Storage.SubPath, ReadOnly: true}
	var logVolumeSource corev1.VolumeSource
	switch session.Spec.Storage.Type {
	case "", v1.PFS:
		if session.Spec.Storage.ClaimName == "" {
			return nil, fmt.Errorf("TensorBoard PFS storage requires claimName")
		}
		logVolumeSource.PersistentVolumeClaim = &corev1.PersistentVolumeClaimVolumeSource{ClaimName: session.Spec.Storage.ClaimName, ReadOnly: true}
	case v1.HOSTPATH:
		if session.Spec.Storage.HostPath == "" {
			return nil, fmt.Errorf("TensorBoard hostPath storage requires hostPath")
		}
		hostPathType := corev1.HostPathDirectory
		logVolumeSource.HostPath = &corev1.HostPathVolumeSource{Path: session.Spec.Storage.HostPath, Type: &hostPathType}
	default:
		return nil, fmt.Errorf("unsupported TensorBoard storage type %q", session.Spec.Storage.Type)
	}
	imageSecrets := make([]corev1.LocalObjectReference, 0, len(session.Spec.ImagePullSecrets))
	for _, name := range session.Spec.ImagePullSecrets {
		imageSecrets = append(imageSecrets, corev1.LocalObjectReference{Name: name})
	}
	command := []string{"tensorboard"}
	if session.Status.UsePythonModule {
		command = []string{"python", "-m", "tensorboard.main"}
	}
	args := []string{"--host=0.0.0.0", "--port=6006", "--logdir=" + session.Spec.LogDir, "--path_prefix=" + session.Spec.PathPrefix}
	noPrivilege := false
	runAsUser := ptr.To(int64(1056))
	desired := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: session.Name, Namespace: session.Spec.Workspace, Labels: labels}, Spec: appsv1.DeploymentSpec{
		Replicas: ptr.To(int32(1)), Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{sessionUIDLabel: string(session.UID), componentLabel: "tensorboard"}},
		Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{
			SecurityContext:              &corev1.PodSecurityContext{RunAsUser: runAsUser, RunAsGroup: runAsUser, FSGroup: runAsUser},
			AutomountServiceAccountToken: ptr.To(false), ImagePullSecrets: imageSecrets,
			Volumes: []corev1.Volume{{Name: "logs", VolumeSource: logVolumeSource}, {Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
			Containers: []corev1.Container{{Name: containerName, Image: session.Spec.Image, ImagePullPolicy: corev1.PullIfNotPresent, Command: command, Args: args,
				Ports: []corev1.ContainerPort{{Name: "http", ContainerPort: port}}, VolumeMounts: []corev1.VolumeMount{volumeMount, {Name: "tmp", MountPath: "/tmp"}},
				Resources:       corev1.ResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("256Mi")}, Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("2Gi")}},
				ReadinessProbe:  &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: session.Spec.PathPrefix + "/", Port: intstr.FromString("http")}}, PeriodSeconds: 5, FailureThreshold: 6},
				StartupProbe:    &corev1.Probe{ProbeHandler: corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: session.Spec.PathPrefix + "/", Port: intstr.FromString("http")}}, PeriodSeconds: 5, FailureThreshold: 60},
				SecurityContext: &corev1.SecurityContext{AllowPrivilegeEscalation: &noPrivilege, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}, TerminationMessagePolicy: corev1.TerminationMessageFallbackToLogsOnError}},
		}},
	}}
	existing, err := api.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return api.Create(ctx, desired, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, err
	}
	if existing.Labels[sessionUIDLabel] != string(session.UID) {
		return nil, fmt.Errorf("refusing to adopt an unrelated TensorBoard Deployment")
	}
	desired.ResourceVersion = existing.ResourceVersion
	return api.Update(ctx, desired, metav1.UpdateOptions{})
}

func (r *Reconciler) cleanup(ctx context.Context, session *v1.TensorBoardSession) error {
	// Viewer grants live in the control cluster and are revoked before touching
	// data-plane resources.
	grants := &corev1.SecretList{}
	if err := r.List(ctx, grants, client.InNamespace(common.PrimusSafeNamespace), client.MatchingLabels{grantComponentLabel: "true", grantSessionLabel: string(session.UID)}); err != nil {
		return err
	}
	for i := range grants.Items {
		if err := r.Delete(ctx, &grants.Items[i]); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	clientSets, err := syncer.GetClusterClientSets(r.clusterClientSets, session.Spec.ClusterID)
	if err != nil {
		return err
	}
	cs := clientSets.ClientFactory().ClientSet()
	ns, name, uid := session.Spec.Workspace, session.Name, string(session.UID)

	service, err := cs.CoreV1().Services(ns).Get(ctx, name, metav1.GetOptions{})
	if err == nil && service.Labels[sessionUIDLabel] == uid {
		if service.Spec.Selector[revokedLabel] == "" {
			service.Spec.Selector = map[string]string{revokedLabel: fmt.Sprintf("%d", session.Status.RevocationGeneration)}
			if _, err = cs.CoreV1().Services(ns).Update(ctx, service, metav1.UpdateOptions{}); err != nil {
				return err
			}
			return fmt.Errorf("waiting for revoked Service endpoints to drain")
		}
		endpoints, endpointErr := cs.CoreV1().Endpoints(ns).Get(ctx, name, metav1.GetOptions{})
		if endpointErr == nil {
			for _, subset := range endpoints.Subsets {
				if len(subset.Addresses) > 0 {
					return fmt.Errorf("waiting for revoked Service endpoints to drain")
				}
			}
		} else if !apierrors.IsNotFound(endpointErr) {
			return endpointErr
		}
	} else if err != nil && !apierrors.IsNotFound(err) {
		return err
	}

	deployment, err := cs.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err == nil && deployment.Labels[sessionUIDLabel] == uid {
		deploymentUID := apitypes.UID(deployment.UID)
		policy := metav1.DeletePropagationForeground
		if err = cs.AppsV1().Deployments(ns).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: &policy, Preconditions: &metav1.Preconditions{UID: &deploymentUID}}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		return fmt.Errorf("waiting for TensorBoard Deployment deletion")
	} else if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	pods, err := cs.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: sessionUIDLabel + "=" + uid})
	if err != nil {
		return err
	}
	for i := range pods.Items {
		podUID := pods.Items[i].UID
		if err = cs.CoreV1().Pods(ns).Delete(ctx, pods.Items[i].Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &podUID}}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	if len(pods.Items) > 0 {
		return fmt.Errorf("waiting for TensorBoard Pods deletion")
	}
	if service != nil && service.Labels[sessionUIDLabel] == uid {
		serviceUID := service.UID
		if err = cs.CoreV1().Services(ns).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &serviceUID}}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		return fmt.Errorf("waiting for TensorBoard Service deletion")
	}
	policyObj, err := cs.NetworkingV1().NetworkPolicies(ns).Get(ctx, name, metav1.GetOptions{})
	if err == nil && policyObj.Labels[sessionUIDLabel] == uid {
		policyUID := policyObj.UID
		if err = cs.NetworkingV1().NetworkPolicies(ns).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &policyUID}}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		return fmt.Errorf("waiting for TensorBoard NetworkPolicy deletion")
	} else if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}
