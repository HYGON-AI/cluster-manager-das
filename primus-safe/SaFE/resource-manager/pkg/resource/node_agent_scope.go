package resource

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"time"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/yaml"
)

const nodeAgentCanaryRole = "primus-safe-addon-node-status-canary"

// Only the SaFE installation membership label is authoritative. Pod placement
// and GPU labels are not installation membership and must not widen this set.
func installationScope(value string) (map[string]string, labels.Selector, error) {
	parts := strings.Split(value, "=")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, nil, fmt.Errorf("installation selector must be one nonempty KEY=VALUE")
	}
	if !strings.HasPrefix(parts[0], "primus-safe.install.") {
		return nil, nil, fmt.Errorf("installation selector must use a dedicated primus-safe.install.* membership label")
	}
	req, err := labels.NewRequirement(parts[0], selection.Equals, []string{parts[1]})
	if err != nil {
		return nil, nil, err
	}
	return map[string]string{parts[0]: parts[1]}, labels.NewSelector().Add(*req), nil
}

func bindNodeAgentInstallationScope(raw, selector string) (string, error) {
	scope, _, err := installationScope(selector)
	if err != nil {
		return "", err
	}
	values, err := parseHelmValues(raw)
	if err != nil {
		return "", err
	}
	installer, ok := values["installer"].(map[string]interface{})
	if !ok {
		installer = map[string]interface{}{}
		values["installer"] = installer
	}
	agent, ok := values["node_agent"].(map[string]interface{})
	if !ok {
		agent = map[string]interface{}{}
		values["node_agent"] = agent
	}
	installer["selector"] = selector
	agent["node_selector"] = scope
	// The integrated Chart uses this map in preference to inherited GPU selectors.
	agent["installation_selector"] = scope
	data, err := yaml.Marshal(values)
	return string(data), err
}

type nodeAgentScopeSyncer struct {
	reader                             client.Reader
	writer                             client.Client
	selector                           string
	namespace, release, serviceAccount string
}

func SetupNodeAgentScopeSyncer(mgr manager.Manager) error {
	selector := os.Getenv("PRIMUS_SAFE_INSTALLATION_SELECTOR")
	if selector == "" {
		klog.Info("node-agent scope sync disabled: installation selector is not configured")
		return nil
	}
	if _, _, err := installationScope(selector); err != nil {
		return err
	}
	ns := os.Getenv("PRIMUS_SAFE_INSTALLATION_NAMESPACE")
	if ns == "" {
		ns = "primus-safe"
	}
	release := os.Getenv("PRIMUS_SAFE_INSTALLATION_RELEASE")
	if release == "" {
		release = "primus-safe"
	}
	sa := os.Getenv("PRIMUS_SAFE_INSTALLATION_SERVICE_ACCOUNT")
	if sa == "" {
		sa = release
	}
	return mgr.Add(&nodeAgentScopeSyncer{reader: mgr.GetAPIReader(), writer: mgr.GetClient(), selector: selector, namespace: ns, release: release, serviceAccount: sa})
}

func (s *nodeAgentScopeSyncer) NeedLeaderElection() bool { return true }
func (s *nodeAgentScopeSyncer) Start(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		attempt, cancel := context.WithTimeout(ctx, 8*time.Second)
		if err := s.sync(attempt); err != nil && ctx.Err() == nil {
			klog.ErrorS(err, "node-agent installation scope sync failed")
		}
		cancel()
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (s *nodeAgentScopeSyncer) owned(o client.Object) bool {
	return o.GetAnnotations()["meta.helm.sh/release-name"] == s.release && o.GetAnnotations()["meta.helm.sh/release-namespace"] == s.namespace
}
func (s *nodeAgentScopeSyncer) metadata(name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{Name: name, Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"}, Annotations: map[string]string{"meta.helm.sh/release-name": s.release, "meta.helm.sh/release-namespace": s.namespace}}
}
func (s *nodeAgentScopeSyncer) sync(ctx context.Context) error {
	scope, selector, err := installationScope(s.selector)
	if err != nil {
		return err
	}
	binding := &rbacv1.ClusterRoleBinding{}
	bindingKey := client.ObjectKey{Name: nodeAgentCanaryRole}
	err = s.reader.Get(ctx, bindingKey, binding)
	missingBinding := apierrors.IsNotFound(err)
	if err != nil && !missingBinding {
		return err
	}
	subject := []rbacv1.Subject{{Kind: "ServiceAccount", Name: s.serviceAccount, Namespace: s.namespace}}
	roleRef := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: nodeAgentCanaryRole}
	if !missingBinding && (!s.owned(binding) || !reflect.DeepEqual(binding.Subjects, subject) || binding.RoleRef != roleRef) {
		return fmt.Errorf("canary binding has foreign ownership or subjects; retained unchanged")
	}
	nodes := &corev1.NodeList{}
	if err = s.reader.List(ctx, nodes, client.MatchingLabelsSelector{Selector: selector}); err != nil {
		return err
	}
	names := []string{}
	for _, node := range nodes.Items {
		if node.DeletionTimestamp.IsZero() && selector.Matches(labels.Set(node.Labels)) {
			names = append(names, node.Name)
		}
	}
	sort.Strings(names)
	rules := []rbacv1.PolicyRule{}
	// Empty resourceNames would grant every Node. Empty membership MUST instead
	// produce an empty rules list, revoking the entire canary grant.
	if len(names) > 0 {
		rules = []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"nodes/status"}, ResourceNames: names, Verbs: []string{"get", "patch"}}}
	}
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		role := &rbacv1.ClusterRole{}
		err := s.reader.Get(ctx, bindingKey, role)
		if apierrors.IsNotFound(err) {
			return s.writer.Create(ctx, &rbacv1.ClusterRole{ObjectMeta: s.metadata(nodeAgentCanaryRole), Rules: rules})
		}
		if err != nil {
			return err
		}
		if !s.owned(role) {
			return fmt.Errorf("canary role has foreign ownership; retained unchanged")
		}
		if reflect.DeepEqual(role.Rules, rules) || len(role.Rules) == 0 && len(rules) == 0 {
			return nil
		}
		before := role.DeepCopy()
		role.Rules = rules
		return s.writer.Patch(ctx, role, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	})
	if err != nil {
		return err
	}
	if missingBinding {
		binding = &rbacv1.ClusterRoleBinding{ObjectMeta: s.metadata(nodeAgentCanaryRole), Subjects: subject, RoleRef: roleRef}
		if err = s.writer.Create(ctx, binding); err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}
	if err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		template := &v1.AddonTemplate{}
		if err := s.reader.Get(ctx, client.ObjectKey{Name: "node-agent.0.2.0"}, template); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		if template.Spec.URL != "builtin://node-agent" {
			return fmt.Errorf("node-agent template has a different source; retained unchanged")
		}
		bound, err := bindNodeAgentInstallationScope(template.Spec.HelmDefaultValues, s.selector)
		if err != nil {
			return err
		}
		oldValues, err := parseHelmValues(template.Spec.HelmDefaultValues)
		if err != nil {
			return err
		}
		newValues, _ := parseHelmValues(bound)
		if reflect.DeepEqual(oldValues, newValues) {
			return nil
		}
		before := template.DeepCopy()
		template.Spec.HelmDefaultValues = bound
		return s.writer.Patch(ctx, template, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}); err != nil {
		return err
	}
	if err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		template := &v1.AddonTemplate{}
		if err := s.reader.Get(ctx, client.ObjectKey{Name: "node-agent.0.2.0"}, template); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		if template.Spec.URL != "builtin://node-agent" {
			return fmt.Errorf("unexpected Agent template source")
		}
		if template.Status.HelmStatus.Values == template.Spec.HelmDefaultValues && template.Status.HelmStatus.ValuesYAML == template.Spec.HelmDefaultValues {
			return nil
		}
		before := template.DeepCopy()
		template.Status.HelmStatus.Values = template.Spec.HelmDefaultValues
		template.Status.HelmStatus.ValuesYAML = template.Spec.HelmDefaultValues
		return s.writer.Status().Patch(ctx, template, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
	}); err != nil {
		return err
	}
	ds := &appsv1.DaemonSet{}
	err = s.reader.Get(ctx, client.ObjectKey{Namespace: s.namespace, Name: "primus-safe-node-agent"}, ds)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Do not create an Agent, take over standalone installs, or change image,
	// identity, state, or monitor configuration of an existing integrated Agent.
	if ds.Annotations["meta.helm.sh/release-name"] != "node-agent" || ds.Annotations["meta.helm.sh/release-namespace"] != s.namespace || ds.Labels["primus-safe.hygon.com/deployment-mode"] != "integrated" {
		return fmt.Errorf("existing Agent is not a managed integrated DaemonSet")
	}
	if reflect.DeepEqual(ds.Spec.Template.Spec.NodeSelector, scope) {
		return nil
	}
	before := ds.DeepCopy()
	ds.Spec.Template.Spec.NodeSelector = scope
	return s.writer.Patch(ctx, ds, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}
