package resource

import (
	"context"
	"reflect"
	"testing"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func scopeFixture(t *testing.T, objects ...client.Object) (*nodeAgentScopeSyncer, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = appsv1.AddToScheme(scheme)
	_ = rbacv1.AddToScheme(scheme)
	_ = v1.AddToScheme(scheme)
	c := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&v1.AddonTemplate{}).WithObjects(objects...).Build()
	return &nodeAgentScopeSyncer{reader: c, writer: c, selector: "primus-safe.install.cluster=test", namespace: "primus-safe", release: "primus-safe", serviceAccount: "primus-safe"}, c
}
func scopeNode(name, value string) *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: map[string]string{"primus-safe.install.cluster": value, "hygon.com/hcu": "true"}}}
}
func scopeNames(t *testing.T, c client.Client) []string {
	t.Helper()
	role := &rbacv1.ClusterRole{}
	if err := c.Get(context.Background(), client.ObjectKey{Name: nodeAgentCanaryRole}, role); err != nil {
		t.Fatal(err)
	}
	if len(role.Rules) == 0 {
		return nil
	}
	if len(role.Rules) != 1 {
		t.Fatal(role.Rules)
	}
	rule := role.Rules[0]
	if !reflect.DeepEqual(rule.APIGroups, []string{""}) || !reflect.DeepEqual(rule.Resources, []string{"nodes/status"}) || !reflect.DeepEqual(rule.Verbs, []string{"get", "patch"}) || len(rule.ResourceNames) == 0 {
		t.Fatalf("unexpected widened grant: %+v", rule)
	}
	return rule.ResourceNames
}
func TestNodeAgentScopeMembershipLifecycle(t *testing.T) {
	ctx := context.Background()
	s, c := scopeFixture(t, scopeNode("a", "test"), scopeNode("outside", "other"))
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(scopeNames(t, c), []string{"a"}) {
		t.Fatal("outside node authorized")
	}
	// Expansion follows only installation membership, not GPU labels.
	b := scopeNode("b", "test")
	delete(b.Labels, "hygon.com/hcu")
	if err := c.Create(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(scopeNames(t, c), []string{"a", "b"}) {
		t.Fatal("expansion not synchronized")
	}
	a := &corev1.Node{}
	_ = c.Get(ctx, client.ObjectKey{Name: "a"}, a)
	delete(a.Labels, "primus-safe.install.cluster")
	_ = c.Update(ctx, a)
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(scopeNames(t, c), []string{"b"}) {
		t.Fatal("removed member retained access")
	}
	_ = c.Delete(ctx, b)
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if scopeNames(t, c) != nil {
		t.Fatal("empty installation did not revoke access")
	}
}
func TestNodeAgentScopeTemplateCacheAndDaemonSet(t *testing.T) {
	ctx := context.Background()
	template := &v1.AddonTemplate{ObjectMeta: metav1.ObjectMeta{Name: "node-agent.0.2.0"}, Spec: v1.AddonTemplateSpec{URL: "builtin://node-agent", HelmDefaultValues: "installer:\n  runtimeRoot: /srv/state/node-agent\n  selector: hygon.com/hcu=true\nnode_agent:\n  image_reference: stable-image\n  node_selector:\n    hygon.com/hcu: 'true'\n"}}
	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "primus-safe-node-agent", Namespace: "primus-safe", Annotations: map[string]string{"meta.helm.sh/release-name": "node-agent", "meta.helm.sh/release-namespace": "primus-safe"}, Labels: map[string]string{"primus-safe.hygon.com/deployment-mode": "integrated"}}, Spec: appsv1.DaemonSetSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{NodeSelector: map[string]string{"hygon.com/hcu": "true"}, Containers: []corev1.Container{{Name: "agent", Image: "unchanged-image"}}}}}}
	s, c := scopeFixture(t, scopeNode("a", "test"), template, ds)
	if err := s.sync(ctx); err != nil {
		t.Fatal(err)
	}
	_ = c.Get(ctx, client.ObjectKey{Name: template.Name}, template)
	values, _ := parseHelmValues(template.Spec.HelmDefaultValues)
	agent := values["node_agent"].(map[string]interface{})
	if agent["image_reference"] != "stable-image" {
		t.Fatal("image changed")
	}
	if template.Status.HelmStatus.Values != template.Spec.HelmDefaultValues || template.Status.HelmStatus.ValuesYAML != template.Spec.HelmDefaultValues {
		t.Fatal("stale UI defaults")
	}
	_ = c.Get(ctx, client.ObjectKeyFromObject(ds), ds)
	if !reflect.DeepEqual(ds.Spec.Template.Spec.NodeSelector, map[string]string{"primus-safe.install.cluster": "test"}) {
		t.Fatal(ds.Spec.Template.Spec.NodeSelector)
	}
	if ds.Spec.Template.Spec.Containers[0].Image != "unchanged-image" {
		t.Fatal("Agent image changed")
	}
	if err := s.sync(ctx); err != nil {
		t.Fatal("second idempotent sync", err)
	}
}
func TestNodeAgentScopeDoesNotAdoptForeignRoleOrBinding(t *testing.T) {
	for _, object := range []client.Object{&rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: nodeAgentCanaryRole}}, &rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: nodeAgentCanaryRole}}} {
		s, _ := scopeFixture(t, scopeNode("a", "test"), object)
		if err := s.sync(context.Background()); err == nil {
			t.Fatal("foreign resource adopted")
		}
	}
}
func TestNodeAgentScopeRejectsEmptyBroadSelectorsAndRebindsInput(t *testing.T) {
	for _, value := range []string{"", "hygon.com/hcu", "x=", "x=y,z=a", "x!=y", "x=y=z", "hygon.com/hcu=true", "kubernetes.io/hostname=outside"} {
		if _, _, err := installationScope(value); err == nil {
			t.Fatalf("broad or invalid selector accepted: %s", value)
		}
	}
	raw, err := bindNodeAgentInstallationScope("installer:\n  selector: outside=true\n  runtimeRoot: /srv/test/node-agent\nnode_agent:\n  image_reference: keep\n", "primus-safe.install.group=one")
	if err != nil {
		t.Fatal(err)
	}
	values, _ := parseHelmValues(raw)
	installer := values["installer"].(map[string]interface{})
	agent := values["node_agent"].(map[string]interface{})
	if installer["selector"] != "primus-safe.install.group=one" || installer["runtimeRoot"] != "/srv/test/node-agent" || agent["image_reference"] != "keep" {
		t.Fatal(values)
	}
}
