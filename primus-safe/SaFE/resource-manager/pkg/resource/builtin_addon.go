package resource

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	commonutils "github.com/HYGON-AI-DAS/SAFE/common/pkg/utils"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	helmdriver "helm.sh/helm/v3/pkg/storage/driver"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	kresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

func builtinChartRoot() string {
	if p := os.Getenv("PRIMUS_BUILTIN_CHART_ROOT"); p != "" {
		return p
	}
	return "/opt/primus-safe/addons/charts"
}

// Builtin deployment is deliberately install-or-link, not upgrade-or-adopt.
// Even when linked values differ, the existing Helm release is never mutated.
// Deleting the Addon unlinks it and preserves the platform component and CRs.
func (r *AddonController) reconcileBuiltinAddon(ctx context.Context, addon *v1.Addon, b commonutils.BuiltinAddon) error {
	h := addon.Spec.AddonSource.HelmRepository
	if h.ReleaseName != b.Component || GetReleaseNamespace(addon) != b.Namespace || h.Template == nil || h.Template.Name != b.Template || h.ChartVersion != b.Version {
		return r.builtinState(ctx, addon, v1.AddonError, "built-in identity mismatch; release and namespace are fixed", nil)
	}
	cfg, _, err := r.getActionConfig(ctx, addon)
	if err != nil {
		return err
	}
	getter, err := r.getter(ctx, addon)
	if err != nil {
		return err
	}
	restCfg, err := getter.ToRESTConfig()
	if err != nil {
		return err
	}
	target, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	jobName := "primus-addon-" + b.Component
	if !addon.DeletionTimestamp.IsZero() {
		// Never terminate a canary mid-cleanup or uninstall a linked component.
		job, e := target.BatchV1().Jobs("primus-safe").Get(ctx, jobName, metav1.GetOptions{})
		if e == nil && job.Labels["primus-safe.addon.uid"] == string(addon.UID) {
			if job.Status.Succeeded == 0 && job.Status.Failed == 0 {
				return r.builtinState(ctx, addon, v1.AddonDeleting, "waiting for installer to finish before unlinking; component is retained", nil)
			}
			propagation := metav1.DeletePropagationBackground
			if e = target.BatchV1().Jobs("primus-safe").Delete(ctx, jobName, metav1.DeleteOptions{PropagationPolicy: &propagation, Preconditions: &metav1.Preconditions{UID: &job.UID}}); e != nil && !apierrors.IsNotFound(e) {
				return e
			}
			cm, e := target.CoreV1().ConfigMaps("primus-safe").Get(ctx, jobName, metav1.GetOptions{})
			if e == nil && cm.Labels["primus-safe.addon.uid"] == string(addon.UID) {
				_ = target.CoreV1().ConfigMaps("primus-safe").Delete(ctx, jobName, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cm.UID}})
			}
		} else if e != nil && !apierrors.IsNotFound(e) {
			return e
		}
		if controllerutil.RemoveFinalizer(addon, v1.AddonFinalizer) {
			return r.Update(ctx, addon)
		}
		return nil
	}
	if controllerutil.AddFinalizer(addon, v1.AddonFinalizer) {
		return r.Update(ctx, addon)
	}
	existing, err := action.NewGet(cfg).Run(b.Component)
	if err == nil {
		if existing.Chart == nil || existing.Chart.Metadata == nil || existing.Chart.Metadata.Name != b.Component {
			return r.builtinState(ctx, addon, v1.AddonError, "same-name release belongs to another Chart; no changes made", nil)
		}
		phase, message := v1.AddonPhaseType(v1.AddonRunning), "Linked existing release; original values, revision, Secrets and resources retained. No automatic upgrade."
		if existing.Info == nil || existing.Info.Status != release.StatusDeployed {
			phase, message = v1.AddonError, "existing release is not deployed; retained unchanged, no reinstall attempted"
			if existing.Info != nil && existing.Info.Status.IsPending() {
				phase, message = v1.AddonCreating, "Helm installation is pending; no duplicate installation started"
			}
		} else if e := builtinReady(ctx, target, b.Component, b.Namespace); e != nil {
			phase, message = v1.AddonCreating, "release retained; waiting for readiness: "+e.Error()
		}
		// A release can become Ready before the guarded installer has finished
		// validating its first samples. Do not report completion prematurely.
		attempt, attemptErr := target.BatchV1().Jobs("primus-safe").Get(ctx, jobName, metav1.GetOptions{})
		if attemptErr == nil && attempt.Labels["primus-safe.addon.uid"] == string(addon.UID) {
			if attempt.Status.Failed > 0 {
				phase, message = v1.AddonError, "installer failed after Helm; component retained. Inspect Job "+jobName
			}
			if attempt.Status.Succeeded == 0 && attempt.Status.Failed == 0 {
				phase, message = v1.AddonCreating, "guarded installer is still validating the component; inspect Job "+jobName
			}
		} else if attemptErr != nil && !apierrors.IsNotFound(attemptErr) {
			return attemptErr
		}
		return r.builtinState(ctx, addon, phase, message, existing)
	}
	if !stderrors.Is(err, helmdriver.ErrReleaseNotFound) {
		return r.builtinState(ctx, addon, v1.AddonError, "cannot inspect existing release: "+err.Error(), nil)
	}
	// A once-linked/installed component disappearing must never trigger an
	// automatic reinstall: its ownership and data may have changed externally.
	if addon.Status.AddonSourceStatus.HelmRepositoryStatus != nil && addon.Status.AddonSourceStatus.HelmRepositoryStatus.Version > 0 {
		return r.builtinState(ctx, addon, v1.AddonError, "previously linked release is absent; no automatic reinstall. Recreate the deployment record explicitly after checking the cluster.", nil)
	}
	cluster, err := getAdminCluster(ctx, r.Client, addon.Spec.Cluster.Name)
	if err != nil {
		return err
	}
	allowMutation, manageDefaults := false, false
	if cluster.Spec.ImportPolicy != nil {
		allowMutation = cluster.Spec.ImportPolicy.AllowClusterResourceMutation
		manageDefaults = cluster.Spec.ImportPolicy.ManageAddons
	}
	explicitManual := addon.Annotations[commonutils.ManualBuiltinInstallAnnotation] == "true"
	if !builtinInstallAuthorized(cluster.IsImported(), allowMutation, manageDefaults, explicitManual) {
		message := "not installed: imported cluster is read-only; allowClusterResourceMutation is required. Existing releases may still be linked read-only."
		if allowMutation {
			message = "not installed: manual component authorization is missing; click Deploy again with the updated API, or explicitly annotate this Addon with " + commonutils.ManualBuiltinInstallAnnotation + "=true. Global manageAddons does not need to be enabled."
		}
		return r.builtinState(ctx, addon, v1.AddonError, message, nil)
	}
	// Detect singletons installed under a different namespace/name. Never create
	// a duplicate controller or take ownership of unmanaged YAML deployments.
	if e := builtinNoConflict(ctx, target, b); e != nil {
		return r.builtinState(ctx, addon, v1.AddonError, e.Error(), nil)
	}
	job, err := target.BatchV1().Jobs("primus-safe").Get(ctx, jobName, metav1.GetOptions{})
	if err == nil {
		if job.Labels["primus-safe.addon.uid"] != string(addon.UID) {
			return r.builtinState(ctx, addon, v1.AddonError, "another deployment attempt owns the installer Job; no duplicate attempt started", nil)
		}
		if job.Status.Failed > 0 {
			return r.builtinState(ctx, addon, v1.AddonError, "installer failed; inspect Job "+jobName+" in primus-safe. No automatic retry or reinstall.", nil)
		}
		if job.Status.Succeeded > 0 {
			return r.builtinState(ctx, addon, v1.AddonError, "installer completed but release is absent; inspect installer logs; no reinstall attempted", nil)
		}
		return r.builtinState(ctx, addon, v1.AddonCreating, "installer is running; inspect Job "+jobName+" in primus-safe", nil)
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	dep, err := target.AppsV1().Deployments("primus-safe").Get(ctx, "primus-safe-resource-manager", metav1.GetOptions{})
	if err != nil {
		return r.builtinState(ctx, addon, v1.AddonError, "target SaFE resource-manager is required: "+err.Error(), nil)
	}
	sa := dep.Spec.Template.Spec.ServiceAccountName
	if sa == "" {
		sa = "default"
	}
	image := os.Getenv("PRIMUS_ADDON_RUNNER_IMAGE")
	if image == "" {
		image = "primus-safe/addon-runner:oneclick-20261023"
	}
	labels := map[string]string{"primus-safe.addon.uid": string(addon.UID), "primus-safe.addon.component": b.Component}
	raw := h.Values
	if raw == "" {
		template := &v1.AddonTemplate{}
		if e := r.Get(ctx, client.ObjectKey{Name: b.Template}, template); e != nil {
			return e
		}
		raw = template.Spec.HelmDefaultValues
	}
	if b.Component == "node-agent" {
		selector := ""
		for _, c := range dep.Spec.Template.Spec.Containers {
			for _, env := range c.Env {
				if env.Name == "PRIMUS_SAFE_INSTALLATION_SELECTOR" {
					selector = env.Value
				}
			}
		}
		if selector == "" {
			return r.builtinState(ctx, addon, v1.AddonError, "SaFE installation selector is not configured on the target resource-manager", nil)
		}
		raw, err = bindNodeAgentInstallationScope(raw, selector)
		if err != nil {
			return r.builtinState(ctx, addon, v1.AddonError, "invalid installation scope: "+err.Error(), nil)
		}
	}
	// Validate YAML before creating any installer resources.
	if _, e := parseHelmValues(raw); e != nil {
		return r.builtinState(ctx, addon, v1.AddonError, e.Error(), nil)
	}
	cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: jobName, Namespace: "primus-safe", Labels: labels}, Data: map[string]string{"values.yaml": raw}}
	if _, e := target.CoreV1().ConfigMaps("primus-safe").Create(ctx, cm, metav1.CreateOptions{}); e != nil {
		if !apierrors.IsAlreadyExists(e) {
			return e
		}
		old, e := target.CoreV1().ConfigMaps("primus-safe").Get(ctx, jobName, metav1.GetOptions{})
		if e != nil {
			return e
		}
		if old.Labels["primus-safe.addon.uid"] != string(addon.UID) || old.Data["values.yaml"] != raw {
			return r.builtinState(ctx, addon, v1.AddonError, "installer input is owned by another attempt or changed; no overwrite", nil)
		}
	}
	zero := int32(0)
	deadline := int64(3600)
	root := int64(0)
	job = &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: jobName, Namespace: "primus-safe", Labels: labels}, Spec: batchv1.JobSpec{BackoffLimit: &zero, ActiveDeadlineSeconds: &deadline, Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{ServiceAccountName: sa, RestartPolicy: corev1.RestartPolicyNever, SecurityContext: &corev1.PodSecurityContext{RunAsUser: &root}, Containers: []corev1.Container{{Name: "installer", Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Command: []string{"/bin/bash", "/opt/primus-safe/addons/install-builtin.sh", b.Component}, VolumeMounts: []corev1.VolumeMount{{Name: "input", MountPath: "/input", ReadOnly: true}}}}, Volumes: []corev1.Volume{{Name: "input", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: jobName}}}}}}}}}
	// Use the same placement permissions and registry credentials as the
	// existing target resource-manager, without copying its workload resources.
	job.Spec.Template.Spec.ImagePullSecrets = dep.Spec.Template.Spec.ImagePullSecrets
	job.Spec.Template.Spec.Tolerations = dep.Spec.Template.Spec.Tolerations
	job.Spec.Template.Spec.NodeSelector = dep.Spec.Template.Spec.NodeSelector
	job.Spec.Template.Spec.Containers[0].Resources = corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: kresource.MustParse("100m"), corev1.ResourceMemory: kresource.MustParse("128Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceCPU: kresource.MustParse("1"), corev1.ResourceMemory: kresource.MustParse("1Gi")},
	}

	if b.Component == "node-agent" {
		vals, _ := parseHelmValues(raw)
		options, _ := vals["installer"].(map[string]interface{})
		state, _ := options["runtimeRoot"].(string)
		if !validBuiltinRuntimeRoot(state) {
			return r.builtinState(ctx, addon, v1.AddonError, "installer.runtimeRoot must be an absolute dedicated node-agent directory under /public, /mnt or /srv", nil)
		}
		hostType := corev1.HostPathDirectoryOrCreate
		job.Spec.Template.Spec.Volumes = append(job.Spec.Template.Spec.Volumes, corev1.Volume{Name: "state", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: state, Type: &hostType}}})
		job.Spec.Template.Spec.Containers[0].VolumeMounts = append(job.Spec.Template.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "state", MountPath: state})
	}
	if _, err = target.BatchV1().Jobs("primus-safe").Create(ctx, job, metav1.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
		return err
	}
	return r.builtinState(ctx, addon, v1.AddonCreating, "installer scheduled; readiness and existing-release checks will follow", nil)
}

func validBuiltinRuntimeRoot(p string) bool {
	if filepath.Clean(p) != p || !strings.HasSuffix(p, "/node-agent") {
		return false
	}
	return strings.HasPrefix(p, "/public/") || strings.HasPrefix(p, "/mnt/") || strings.HasPrefix(p, "/srv/")
}
func builtinNoConflict(ctx context.Context, k kubernetes.Interface, b commonutils.BuiltinAddon) error {
	secrets, err := k.CoreV1().Secrets("").List(ctx, metav1.ListOptions{LabelSelector: "owner=helm"})
	if err != nil {
		return err
	}
	for _, s := range secrets.Items {
		if s.Labels["name"] == b.Component && s.Namespace != b.Namespace {
			return fmt.Errorf("component already has a release in namespace %s; no duplicate installation", s.Namespace)
		}
	}
	if b.Component == "node-agent" {
		ds, e := k.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
		if e != nil {
			return e
		}
		for _, d := range ds.Items {
			if d.Name == "primus-safe-node-agent" || (d.Labels["app.kubernetes.io/name"] == "node-agent" || d.Labels["app.kubernetes.io/name"] == "primus-safe-node-agent") {
				return fmt.Errorf("node-agent DaemonSet already exists without the expected release; retain it and reconcile ownership manually")
			}
		}
	} else {
		deps, e := k.AppsV1().Deployments("").List(ctx, metav1.ListOptions{})
		if e != nil {
			return e
		}
		for _, d := range deps.Items {
			if d.Name == b.Component || d.Labels["app.kubernetes.io/name"] == b.Component {
				return fmt.Errorf("%s Deployment already exists without the expected release; no duplicate installation", b.Component)
			}
		}
	}
	return nil
}
func builtinReady(ctx context.Context, k kubernetes.Interface, name, ns string) error {
	if name == "node-agent" {
		d, e := k.AppsV1().DaemonSets(ns).Get(ctx, "primus-safe-node-agent", metav1.GetOptions{})
		if e != nil {
			return e
		}
		if d.Status.ObservedGeneration < d.Generation || d.Status.DesiredNumberScheduled == 0 || d.Status.NumberReady != d.Status.DesiredNumberScheduled || d.Status.UpdatedNumberScheduled != d.Status.DesiredNumberScheduled {
			return fmt.Errorf("DaemonSet %d/%d Ready", d.Status.NumberReady, d.Status.DesiredNumberScheduled)
		}
	} else {
		d, e := k.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if e != nil {
			return e
		}
		desired := int32(1)
		if d.Spec.Replicas != nil {
			desired = *d.Spec.Replicas
		}
		if desired == 0 || d.Status.ObservedGeneration < d.Generation || d.Status.ReadyReplicas != desired || d.Status.UpdatedReplicas != desired || d.Status.UnavailableReplicas > 0 {
			return fmt.Errorf("Deployment %d/%d Ready", d.Status.ReadyReplicas, desired)
		}
	}
	return nil
}
func (r *AddonController) builtinState(ctx context.Context, a *v1.Addon, phase v1.AddonPhaseType, description string, rel *release.Release) error {
	previous := a.DeepCopy()
	before := client.MergeFrom(previous)
	a.Status.Phase = phase
	h := a.Status.AddonSourceStatus.HelmRepositoryStatus
	if h == nil {
		h = &v1.HelmRepositoryStatus{}
		a.Status.AddonSourceStatus.HelmRepositoryStatus = h
	}
	h.Description = description
	h.Status = string(phase)
	if rel != nil {
		h.Version = rel.Version
		h.ChartVersion = rel.Chart.Metadata.Version
		if rel.Info != nil {
			h.FirstDeployed = metav1.NewTime(rel.Info.FirstDeployed.Time.UTC())
			h.LastDeployed = metav1.NewTime(rel.Info.LastDeployed.Time.UTC())
		}
		data, err := json.Marshal(rel.Config)
		if err != nil {
			return err
		}
		h.Values = string(data)
		h.Template = a.Spec.AddonSource.HelmRepository.Template.DeepCopy()
	}
	if a.Status.Phase == v1.AddonRunning {
		h.Status = v1.AddonDeployed
	}
	// Avoid self-triggering status writes when nothing changed.
	if reflect.DeepEqual(previous.Status, a.Status) {
		return nil
	}
	return r.Status().Patch(ctx, a, before)
}

// Manual platform installs retain the root read-only boundary, but do not
// require permission to reconcile all of the cluster's default addons.
func builtinInstallAuthorized(imported, allowMutation, manageDefaults, explicitManual bool) bool {
	return !imported || (allowMutation && (manageDefaults || explicitManual))
}
