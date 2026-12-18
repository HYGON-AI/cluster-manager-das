package dispatcher

import (
	"fmt"
	"os"
	"path"
	"strings"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

const (
	primusBenchModelCodeEnv        = "PRIMUSBENCH_MODEL_CODE_HOST_PATH"
	primusBenchModelCodeVolume     = "primusbench-model-code"
	primusBenchModelDatasetsVolume = "primusbench-model-datasets"
	primusBenchSourceEnv           = "PRIMUSBENCH_SOURCE_HOST_PATH"
	primusBenchCookbookEnv         = "PRIMUSBENCH_COOKBOOK_HOST_PATH"
	primusBenchSourceVolume        = "primusbench-source"
	primusBenchCookbookVolume      = "primusbench-cookbook"
	primusBenchSourcePath          = "/opt/primusbench-source"
	primusBenchCookbookPath        = "/opt/train-cookbook-das"
	primusBenchModelCodePath       = "/opt/Megatron-LM-das"
	primusBenchModelDatasetsPath   = primusBenchModelCodePath + "/3rdparty/Megatron-LM/megatron/core/datasets"
)

// Keep the user image's DTK initialization available even though Kubernetes
// overrides its Docker ENTRYPOINT. Older Torch builds also need the DTK SMI
// directory, which is not included in every image's LD_LIBRARY_PATH.
const primusBenchModelEnvironment = `set -e
if [ -r /opt/dtk/env.sh ]; then
    source /opt/dtk/env.sh
fi
if [ -d /opt/dtk/.hyhal/rocm_smi/lib ]; then
    export LD_LIBRARY_PATH="/opt/dtk/.hyhal/rocm_smi/lib:${LD_LIBRARY_PATH:-}"
fi
# Every node has a private build directory. Build before torchrun so worker
# nodes do not depend on Megatron's global-rank-zero compilation barrier.
make -C /opt/Megatron-LM-das/3rdparty/Megatron-LM/megatron/core/datasets
exec "$@"
`

// The administrator selects the code directory; workload input cannot choose a
// host mount. The selected model image is preserved. Runtime compilation happens
// in a per-Pod emptyDir, never in the shared source tree.
func injectPrimusBenchModelCode(obj *unstructured.Unstructured, workload *v1.Workload, templatePath []string) error {
	if v1.GetAnnotation(workload, v1.PrimusBenchGuidedAnnotation) != v1.TrueStr || workload.Labels["primus-safe.io/primusbench-role"] != "model" {
		return nil
	}
	if workload.Spec.Env["MODEL_SOURCE"] == "script" {
		return nil
	}
	hostPath := strings.TrimSpace(os.Getenv(primusBenchModelCodeEnv))
	if hostPath == "" {
		return nil
	} // Images with bundled model code remain supported.
	if !path.IsAbs(hostPath) || path.Clean(hostPath) != hostPath || hostPath == "/" || strings.ContainsAny(hostPath, "\x00\r\n") {
		return fmt.Errorf("%s must be a clean absolute code directory", primusBenchModelCodeEnv)
	}
	sourcePath := strings.TrimSpace(os.Getenv(primusBenchSourceEnv))
	cookbookPath := strings.TrimSpace(os.Getenv(primusBenchCookbookEnv))
	for name, value := range map[string]string{primusBenchSourceEnv: sourcePath, primusBenchCookbookEnv: cookbookPath} {
		if value == "" || !path.IsAbs(value) || path.Clean(value) != value || value == "/" || strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("%s must be a clean absolute directory for the split PrimusBench layout", name)
		}
	}
	spec := getPodSpec(workload)
	volumePath := buildPodSpecPath(templatePath, spec, "volumes")
	volumes, _, err := jobutils.NestedSlice(obj.Object, volumePath)
	if err != nil {
		return err
	}
	filtered := make([]interface{}, 0, len(volumes)+2)
	for _, raw := range volumes {
		volume, ok := raw.(map[string]interface{})
		if ok && (volume["name"] == primusBenchModelCodeVolume || volume["name"] == primusBenchModelDatasetsVolume || volume["name"] == primusBenchSourceVolume || volume["name"] == primusBenchCookbookVolume) {
			continue
		}
		filtered = append(filtered, raw)
	}
	filtered = append(filtered,
		map[string]interface{}{"name": primusBenchModelCodeVolume, "hostPath": map[string]interface{}{"path": hostPath, "type": "Directory"}},
		map[string]interface{}{"name": primusBenchSourceVolume, "hostPath": map[string]interface{}{"path": sourcePath, "type": "Directory"}},
		map[string]interface{}{"name": primusBenchCookbookVolume, "hostPath": map[string]interface{}{"path": cookbookPath, "type": "Directory"}},
		map[string]interface{}{"name": primusBenchModelDatasetsVolume, "emptyDir": map[string]interface{}{"sizeLimit": "256Mi"}},
	)
	if err := jobutils.SetNestedField(obj.Object, filtered, volumePath); err != nil {
		return err
	}
	initPath := buildPodSpecPath(templatePath, spec, "initContainers")
	inits, _, err := jobutils.NestedSlice(obj.Object, initPath)
	if err != nil {
		return err
	}
	found := false
	for _, raw := range inits {
		init, ok := raw.(map[string]interface{})
		if !ok || init["name"] != "primusbench-model-runtime" {
			continue
		}
		found = true
		// Use an exact command instead of appending so repeated reconciliation is idempotent.
		init["command"] = []interface{}{"/bin/sh", "-ec", `set -eu
umask 022
test -r /model-source/requirements/env.sh
test -r /model-source/pretrain_gpt.py
test -r /benchmark-source/generated/model_cases.json
test -d /benchmark-source/examples
test -d /cookbook-source/docs
test -d /model-source/3rdparty/Megatron-LM/megatron/core/datasets
cp -R /opt/primusbench/. /runtime/
test -r /runtime/hcu/entrypoint.py
chmod 0755 /runtime/hcu/run.sh
cp /benchmark-source/generated/model_cases.json /runtime/hcu/model_cases.json
cp -R /model-source/3rdparty/Megatron-LM/megatron/core/datasets/. /model-datasets/
# Rebuild against the selected model image's Python/pybind11 ABI.
find /model-datasets -type f \( -name '*.so' -o -name '*.o' \) -delete
chmod -R a+rwX /model-datasets
`}
		init["volumeMounts"] = []interface{}{
			map[string]interface{}{"name": "primusbench-model-runtime", "mountPath": "/runtime"},
			map[string]interface{}{"name": primusBenchModelCodeVolume, "mountPath": "/model-source", "readOnly": true},
			map[string]interface{}{"name": primusBenchSourceVolume, "mountPath": "/benchmark-source", "readOnly": true},
			map[string]interface{}{"name": primusBenchCookbookVolume, "mountPath": "/cookbook-source", "readOnly": true},
			map[string]interface{}{"name": primusBenchModelDatasetsVolume, "mountPath": "/model-datasets"},
		}
	}
	if !found {
		return fmt.Errorf("PrimusBench code mount requires its runtime preparation init-container")
	}
	if err := jobutils.SetNestedField(obj.Object, inits, initPath); err != nil {
		return err
	}
	containersPath := buildPodSpecPath(templatePath, spec, "containers")
	containers, _, err := jobutils.NestedSlice(obj.Object, containersPath)
	if err != nil {
		return err
	}
	for _, raw := range containers {
		container, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("invalid PrimusBench model container")
		}
		mounts, _ := container["volumeMounts"].([]interface{})
		updated := make([]interface{}, 0, len(mounts)+2)
		for _, rawMount := range mounts {
			mount, ok := rawMount.(map[string]interface{})
			if !ok {
				updated = append(updated, rawMount)
				continue
			}
			if mount["name"] == primusBenchModelCodeVolume || mount["name"] == primusBenchModelDatasetsVolume || mount["name"] == primusBenchSourceVolume || mount["name"] == primusBenchCookbookVolume {
				continue
			}
			if mount["mountPath"] == primusBenchModelCodePath || mount["mountPath"] == primusBenchModelDatasetsPath || mount["mountPath"] == primusBenchSourcePath || mount["mountPath"] == primusBenchCookbookPath {
				return fmt.Errorf("model volume shadows reserved PrimusBench training code path")
			}
			updated = append(updated, rawMount)
		}
		container["volumeMounts"] = append(updated,
			map[string]interface{}{"name": primusBenchModelCodeVolume, "mountPath": primusBenchModelCodePath, "readOnly": true},
			map[string]interface{}{"name": primusBenchSourceVolume, "mountPath": primusBenchSourcePath, "readOnly": true},
			map[string]interface{}{"name": primusBenchCookbookVolume, "mountPath": primusBenchCookbookPath, "readOnly": true},
			map[string]interface{}{"name": primusBenchModelDatasetsVolume, "mountPath": primusBenchModelDatasetsPath},
		)
		envs, _ := container["env"].([]interface{})
		envs, err = upsertPrimusBenchEnv(envs, "PRIMUSBENCH_MODEL_ROOT", primusBenchSourcePath+"/examples")
		if err != nil {
			return err
		}
		envs, err = upsertPrimusBenchEnv(envs, "PYTHONDONTWRITEBYTECODE", "1")
		if err != nil {
			return err
		}
		for name, value := range map[string]string{
			"MEGATRON_PATH":   primusBenchModelCodePath,
			"MEGATRON_SRC":    primusBenchModelCodePath,
			"PRIMUSBENCH_SRC": primusBenchSourcePath,
			"COOKBOOK_SRC":    primusBenchCookbookPath,
		} {
			envs, err = upsertPrimusBenchEnv(envs, name, value)
			if err != nil {
				return err
			}
		}
		container["env"] = envs
		container["workingDir"] = "/tmp"
		command, _ := container["command"].([]interface{})
		// Preserve the original command/arguments, including shell entrypoints.
		// The marker avoids wrapping it twice during repeated reconciliation.
		if len(command) != 4 || command[3] != "primusbench-model-env" {
			arguments, _ := container["args"].([]interface{})
			if len(command) == 0 {
				command = []interface{}{"/opt/primusbench/hcu/run.sh"}
			}
			container["args"] = append(append([]interface{}{}, command...), arguments...)
			container["command"] = []interface{}{"/bin/bash", "-c", primusBenchModelEnvironment, "primusbench-model-env"}
		}
	}
	return jobutils.SetNestedField(obj.Object, containers, containersPath)
}
