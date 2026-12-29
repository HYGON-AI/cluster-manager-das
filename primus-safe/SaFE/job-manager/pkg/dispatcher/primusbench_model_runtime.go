package dispatcher

import (
	"fmt"
	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"strings"
)

// A model environment supplies training libraries, not necessarily the PrimusBench
// launcher. Copy the platform runner from the trusted checks image into an
// emptyDir, then mount it read-only in the model containers.
func injectPrimusBenchModelRuntime(obj *unstructured.Unstructured, workload *v1.Workload, templatePath []string) error {
	if v1.GetAnnotation(workload, v1.PrimusBenchGuidedAnnotation) != v1.TrueStr || workload.Labels["primus-safe.io/primusbench-role"] != "model" {
		return nil
	}
	image := strings.TrimSpace(workload.Spec.Env["PRIMUSBENCH_RUNTIME_IMAGE"])
	if image == "" {
		return fmt.Errorf("PrimusBench model workload is missing its platform runtime image")
	}
	spec := getPodSpec(workload)
	volumePath := buildPodSpecPath(templatePath, spec, "volumes")
	volumes, _, err := jobutils.NestedSlice(obj.Object, volumePath)
	if err != nil {
		return err
	}
	filtered := make([]interface{}, 0, len(volumes)+1)
	for _, raw := range volumes {
		volume, ok := raw.(map[string]interface{})
		if ok && volume["name"] == "primusbench-model-runtime" {
			continue
		}
		filtered = append(filtered, raw)
	}
	filtered = append(filtered, map[string]interface{}{"name": "primusbench-model-runtime", "emptyDir": map[string]interface{}{"sizeLimit": "512Mi"}})
	if err := jobutils.SetNestedField(obj.Object, filtered, volumePath); err != nil {
		return err
	}
	init := []interface{}{map[string]interface{}{
		"name": "primusbench-model-runtime", "image": image, "imagePullPolicy": "IfNotPresent",
		"command":         []interface{}{"/bin/sh", "-ec", "umask 022; cp -R /opt/primusbench/. /runtime/; test -r /runtime/hcu/entrypoint.py; chmod 0755 /runtime/hcu/run.sh"},
		"volumeMounts":    []interface{}{map[string]interface{}{"name": "primusbench-model-runtime", "mountPath": "/runtime"}},
		"securityContext": map[string]interface{}{"runAsUser": int64(0), "runAsGroup": int64(0), "runAsNonRoot": false, "allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]interface{}{"drop": []interface{}{"ALL"}}},
		"resources":       map[string]interface{}{"requests": map[string]interface{}{"cpu": "10m", "memory": "32Mi"}, "limits": map[string]interface{}{"cpu": "100m", "memory": "128Mi"}},
	}}
	if err := jobutils.SetNestedField(obj.Object, init, buildPodSpecPath(templatePath, spec, "initContainers")); err != nil {
		return err
	}
	path := buildPodSpecPath(templatePath, spec, "containers")
	containers, _, err := jobutils.NestedSlice(obj.Object, path)
	if err != nil {
		return err
	}
	for _, raw := range containers {
		container, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("invalid PrimusBench model container")
		}
		mounts, _ := container["volumeMounts"].([]interface{})
		updated := make([]interface{}, 0, len(mounts)+1)
		for _, rawMount := range mounts {
			mount, ok := rawMount.(map[string]interface{})
			if ok && mount["name"] == "primusbench-model-runtime" {
				continue
			}
			if ok && mount["mountPath"] == "/opt/primusbench" {
				return fmt.Errorf("model volume shadows reserved /opt/primusbench path")
			}
			updated = append(updated, rawMount)
		}
		container["volumeMounts"] = append(updated, map[string]interface{}{"name": "primusbench-model-runtime", "mountPath": "/opt/primusbench", "readOnly": true})
	}
	if err := jobutils.SetNestedField(obj.Object, containers, path); err != nil {
		return err
	}
	return injectPrimusBenchModelCode(obj, workload, templatePath)
}
