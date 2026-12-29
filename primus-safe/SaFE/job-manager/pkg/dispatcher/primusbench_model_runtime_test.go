package dispatcher

import (
	"encoding/json"
	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"os"
	"testing"
)

func TestPrimusBenchModelRuntimeInjection(t *testing.T) {
	t.Setenv(primusBenchModelCodeEnv, "")
	workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"primus-safe.io/primusbench-role": "model"}}}
	v1.SetAnnotation(workload, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
	workload.Spec.Env = map[string]string{"PRIMUSBENCH_RUNTIME_IMAGE": "trusted-checks:fixed"}
	obj := &unstructured.Unstructured{Object: map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{"containers": []interface{}{map[string]interface{}{"name": "model", "image": "model-environment:fixed"}}}}}}
	for i := 0; i < 2; i++ {
		if err := injectPrimusBenchModelRuntime(obj, workload, []string{"template"}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _, err := unstructured.NestedMap(obj.Object, "template", "spec")
	if err != nil {
		t.Fatal(err)
	}
	var spec corev1.PodSpec
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Volumes) != 1 || spec.Volumes[0].EmptyDir == nil || len(spec.InitContainers) != 1 {
		t.Fatal("runtime copy must be idempotent and use an emptyDir")
	}
	init := spec.InitContainers[0]
	if init.Image != "trusted-checks:fixed" || len(init.VolumeMounts) != 1 || init.VolumeMounts[0].MountPath != "/runtime" {
		t.Fatal("copy init must use the trusted runner image and access only the runtime volume")
	}
	main := spec.Containers[0]
	if main.Image != "model-environment:fixed" || len(main.VolumeMounts) != 1 || main.VolumeMounts[0].MountPath != "/opt/primusbench" || !main.VolumeMounts[0].ReadOnly {
		t.Fatal("model environment must be preserved with a read-only runner mount")
	}
	workload.Spec.Env = nil
	if err := injectPrimusBenchModelRuntime(obj, workload, []string{"template"}); err == nil {
		t.Fatal("missing trusted runtime image must fail explicitly")
	}
	workload.Labels["primus-safe.io/primusbench-role"] = "checks"
	if err := injectPrimusBenchModelRuntime(obj, workload, []string{"template"}); err != nil {
		t.Fatal("checks workloads must be unchanged")
	}
}

func TestPrimusBenchModelCodeMount(t *testing.T) {
	t.Setenv(primusBenchModelCodeEnv, "/path/to/code/bench_check/Megatron-LM-das")
	t.Setenv(primusBenchSourceEnv, "/path/to/code/bench_check/primusbench")
	t.Setenv(primusBenchCookbookEnv, "/path/to/code/bench_check/train-cookbook-das")
	workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"primus-safe.io/primusbench-role": "model"}}}
	v1.SetAnnotation(workload, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
	workload.Spec.Env = map[string]string{"PRIMUSBENCH_RUNTIME_IMAGE": "trusted-checks:fixed"}
	obj := &unstructured.Unstructured{Object: map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{"containers": []interface{}{map[string]interface{}{"name": "pytorch", "image": "user-supplied-model:fixed", "command": []interface{}{"/bin/sh", "-c", "exec /opt/primusbench/hcu/run.sh"}}}}}}}
	for i := 0; i < 2; i++ {
		if err := injectPrimusBenchModelRuntime(obj, workload, []string{"template"}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _, err := unstructured.NestedMap(obj.Object, "template", "spec")
	if err != nil {
		t.Fatal(err)
	}
	var spec corev1.PodSpec
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if len(spec.Volumes) != 5 || len(spec.InitContainers) != 1 {
		t.Fatal("model volumes or initialization duplicated")
	}
	sources := 0
	for _, v := range spec.Volumes {
		if v.HostPath != nil {
			sources++
			if v.HostPath.Path != map[string]string{primusBenchModelCodeVolume: os.Getenv(primusBenchModelCodeEnv), primusBenchSourceVolume: os.Getenv(primusBenchSourceEnv), primusBenchCookbookVolume: os.Getenv(primusBenchCookbookEnv)}[v.Name] || v.HostPath.Type == nil || *v.HostPath.Type != corev1.HostPathDirectory {
				t.Fatal("source must be an existing administrator-configured directory")
			}
		}
	}
	if sources != 3 {
		t.Fatal("unexpected host access")
	}
	main := spec.Containers[0]
	if main.Image != "user-supplied-model:fixed" {
		t.Fatal("user model image was replaced")
	}
	if len(main.Command) != 4 || main.Command[3] != "primusbench-model-env" || len(main.Args) != 3 || main.Args[0] != "/bin/sh" || main.Args[2] != "exec /opt/primusbench/hcu/run.sh" {
		t.Fatal("model environment must preserve the original command exactly and wrap only once")
	}
	if main.WorkingDir != "/tmp" {
		t.Fatal("scratch working directory required")
	}
	foundCode, foundBuild := false, false
	for _, m := range main.VolumeMounts {
		if m.MountPath == primusBenchModelCodePath {
			foundCode = m.ReadOnly
		}
		if m.MountPath == primusBenchModelDatasetsPath {
			foundBuild = !m.ReadOnly
		}
	}
	if !foundCode || !foundBuild {
		t.Fatal("shared source must be read-only and dataset compilation must use private writable storage")
	}
	init := spec.InitContainers[0]
	if init.Image != "trusted-checks:fixed" || len(init.VolumeMounts) != 5 {
		t.Fatal("init must retain the platform runner and mount the configured source/build volumes")
	}
	for _, m := range init.VolumeMounts {
		if (m.Name == primusBenchModelCodeVolume || m.Name == primusBenchSourceVolume || m.Name == primusBenchCookbookVolume) && !m.ReadOnly {
			t.Fatal("init must not modify shared code")
		}
	}
	expectedEnv := map[string]string{"MEGATRON_PATH": primusBenchModelCodePath, "PRIMUSBENCH_MODEL_ROOT": primusBenchSourcePath + "/examples", "COOKBOOK_SRC": primusBenchCookbookPath}
	for _, e := range main.Env {
		if expected, ok := expectedEnv[e.Name]; ok {
			if e.Value != expected {
				t.Fatalf("incorrect split layout env %s=%s", e.Name, e.Value)
			}
			delete(expectedEnv, e.Name)
		}
	}
	if len(expectedEnv) != 0 {
		t.Fatal("missing split layout environment")
	}
	if output := os.Getenv("PRIMUSBENCH_TEST_PODSPEC_OUTPUT"); output != "" {
		data, err := json.MarshalIndent(spec, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(output, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// A model-only mount must never leak into checks workloads.
	workload.Labels["primus-safe.io/primusbench-role"] = "checks"
	checks := &unstructured.Unstructured{Object: map[string]interface{}{"template": map[string]interface{}{"spec": map[string]interface{}{"containers": []interface{}{map[string]interface{}{"name": "checks", "image": "checks:fixed"}}}}}}
	before := checks.DeepCopy()
	if err := injectPrimusBenchModelRuntime(checks, workload, []string{"template"}); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before)
	b, _ := json.Marshal(checks)
	if string(a) != string(b) {
		t.Fatal("non-model workloads must remain unchanged")
	}
}

func TestPrimusBenchModelCodeRejectsInvalidHostPath(t *testing.T) {
	workload := &v1.Workload{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"primus-safe.io/primusbench-role": "model"}}}
	v1.SetAnnotation(workload, v1.PrimusBenchGuidedAnnotation, v1.TrueStr)
	for _, value := range []string{"/", "relative/code", "/source/../etc", "/source\ncode"} {
		t.Setenv(primusBenchModelCodeEnv, value)
		if err := injectPrimusBenchModelCode(&unstructured.Unstructured{Object: map[string]interface{}{}}, workload, []string{"template"}); err == nil {
			t.Fatalf("invalid source path accepted: %q", value)
		}
	}
}
