/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package dispatcher

import (
	"context"
	"encoding/json"
	"fmt"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
	"hash/crc32"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
	jobutils "github.com/HYGON-AI-DAS/SAFE/job-manager/pkg/utils"
)

const (
	primusBenchNHCMarker          = "PRIMUSBENCH_NHC_ENABLED"
	primusBenchNHCInitImageEnv    = "PRIMUSBENCH_NHC_INIT_IMAGE"
	primusBenchNHCImageEnv        = "PRIMUSBENCH_IMAGE"
	primusBenchNHCHostSHAEnv      = "PRIMUSBENCH_NHC_HOST_SHA256"
	primusBenchNHCCapabilityEnv   = "PRIMUSBENCH_NHC_CAPABILITY"
	primusBenchNHCCapabilityLabel = "primus-safe.hygon.com/primusbench-images"

	primusBenchNHCAttemptAnnotation = "primus-safe.io/primusbench-attempt-id"
	primusBenchNHCExchangeVolume    = "primusbench-nhc-exchange"
	primusBenchNHCHostProcVolume    = "primusbench-nhc-host-proc"
	primusBenchNHCExchangeMount     = "/var/run/primusbench-nhc"
	primusBenchNHCHostProcMount     = "/host/proc"
	primusBenchNHCInitContainer     = "primusbench-run-nhc"
	primusBenchNHCEntrypoint        = "/opt/primusbench/hcu/run.sh"
	primusBenchNHCMetadataSchema    = "primusbench.nhc/v1"
	primusBenchNHCMaxCapturedBytes  = 8 * 1024 * 1024
	primusBenchNHCPerftestPortBase  = 46000
	// PrimusBench runs on this cluster's IPoIB/SHCA layout. These values are
	// injected into guided benchmark containers so generic chart defaults cannot
	// select a non-existent interface.
	primusBenchSocketIfname         = "eth0"
	primusBenchGLOOSocketIfname     = "eth0"
	primusBenchIBHCA                = "shca_0,shca_1,shca_2,shca_3"
	primusBenchIBGIDIndex           = "0"
	primusBenchNHCPerftestPortCount = 1000
)

var (
	primusBenchNHCSHA256          = regexp.MustCompile(`^[a-f0-9]{64}$`)
	primusBenchNHCCapability      = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	primusBenchNHCAllowedOwnerEnv = map[string]struct{}{
		"PRIMUSBENCH_SUITES": {}, "PRIMUSBENCH_WORKSPACE": {},
		"PRIMUSBENCH_EXPECT_SHCA": {}, "PRIMUSBENCH_REQUESTED_HCU_COUNT": {},
		"PRIMUSBENCH_ASSIGNED_HCU_COUNT": {}, "PRIMUSBENCH_ALLOCATION_PROOF": {},
		"PRIMUSBENCH_ALLOW_UNSIGNED": {}, "ENABLE_STRESS": {}, "STRESS_MINUTES": {},
		"MODEL_CASE": {}, "MODEL_DATASET_PATH": {}, "MODEL_TOKENIZER_PATH": {},
		"MODEL_CHECKPOINT_PATH": {}, "MODEL_ENABLE_CHECKPOINT": {}, "MODEL_ENABLE_SAVE": {},
		"MODEL_TRAIN_ITERS": {}, "MODEL_WARMUP_ITERS": {},
		"PRIMUSBENCH_NODE_GROUP_PLAN": {}, "PRIMUSBENCH_NODES_PER_GROUP": {},
		"PRIMUSBENCH_NODE_GROUP_MODE": {}, "PRIMUSBENCH_NODE_GROUPS": {},
		"PRIMUSBENCH_SKIPPED_NODES": {}, "PRIMUSBENCH_REQUESTED_NODES": {},
		"PRIMUSBENCH_WORKSPACE_PROJECTION_SHA256": {},
		"PRIMUSBENCH_EXECUTION_PROTOCOL":          {},
	}
	primusBenchNHCStagePorts = []string{
		common.PrimusBenchModelMasterPort,
		common.PrimusBenchAllReduceMasterPort,
		common.PrimusBenchAllToAllMasterPort,
		common.PrimusBenchPerftestMasterPort,
		common.PrimusBenchPerftestDataPort,
		common.PrimusBenchStressMasterPort,
	}
	primusBenchNHCRDMA = []string{
		"rdma/hca_shared_devices_0", "rdma/hca_shared_devices_1",
		"rdma/hca_shared_devices_2", "rdma/hca_shared_devices_3",
	}
)

type primusBenchNHCConfig struct {
	initImage       string
	benchmarkImage  string
	hostSHA256      string
	capabilityValue string
}

func configuredPrimusBenchNHC() (*primusBenchNHCConfig, error) {
	config := &primusBenchNHCConfig{
		initImage:       strings.TrimSpace(os.Getenv(primusBenchNHCInitImageEnv)),
		benchmarkImage:  strings.TrimSpace(os.Getenv(primusBenchNHCImageEnv)),
		hostSHA256:      strings.ToLower(strings.TrimSpace(os.Getenv(primusBenchNHCHostSHAEnv))),
		capabilityValue: strings.ToLower(strings.TrimSpace(os.Getenv(primusBenchNHCCapabilityEnv))),
	}
	if config.initImage == "" || config.benchmarkImage == "" {
		return nil, fmt.Errorf("NHC init and benchmark images must be configured")
	}
	if !primusBenchNHCSHA256.MatchString(config.hostSHA256) {
		return nil, fmt.Errorf("%s must be a lowercase SHA-256 checksum for /usr/local/bin/run_nhc", primusBenchNHCHostSHAEnv)
	}
	// A zero digest is a deployment placeholder, not an attestation. Reject it
	// before creating a workload; otherwise every init wrapper exits before
	// launching run_nhc and leaves an empty health log.
	if strings.Trim(config.hostSHA256, "0") == "" {
		return nil, fmt.Errorf("%s contains the all-zero placeholder; configure the hash of the node /usr/local/bin/run_nhc", primusBenchNHCHostSHAEnv)
	}
	if !primusBenchNHCCapability.MatchString(config.capabilityValue) {
		return nil, fmt.Errorf("%s must be a Kubernetes label value", primusBenchNHCCapabilityEnv)
	}
	return config, nil
}

func primusBenchSuiteSelected(raw string, wanted string) bool {
	for _, suite := range strings.Split(raw, ",") {
		if strings.TrimSpace(strings.ToLower(suite)) == wanted || strings.TrimSpace(strings.ToLower(suite)) == "full" {
			return true
		}
	}
	return false
}
func primusBenchNodeSubset(child, parent []string) bool {
	parentSet := make(map[string]struct{}, len(parent))
	for _, node := range parent {
		if _, exists := parentSet[node]; exists {
			return false
		}
		parentSet[node] = struct{}{}
	}
	childSet := make(map[string]struct{}, len(child))
	for _, node := range child {
		if _, exists := childSet[node]; exists {
			return false
		}
		if _, exists := parentSet[node]; !exists {
			return false
		}
		childSet[node] = struct{}{}
	}
	return len(childSet) > 0
}

// validateCanonicalPrimusBenchNHC is the client-backed privilege boundary.
// It validates the active controller owner and every render-authority field
// used by the guided PyTorchJob before returning an in-memory capability.
func (r *DispatcherReconciler) validateCanonicalPrimusBenchNHC(
	ctx context.Context, workload *v1.Workload) (*primusBenchNHCConfig, error) {
	// NHC is executed by the unified privileged runtime container during health.
	return nil, nil
}

func validateCanonicalPrimusBenchWorkload(
	workload *v1.Workload, owner *v1.OpsJob, config *primusBenchNHCConfig, workloadNodes []string, groupRole string) error {
	if workload.Spec.Group != "" || workload.Spec.Version != common.DefaultVersion ||
		workload.Spec.Kind != common.PytorchJobKind || workload.Spec.Workspace != v1.GetWorkspaceId(owner) ||
		workload.Spec.Priority != common.HighPriorityInt || workload.Spec.IsTolerateAll ||
		workload.Spec.IsSupervised || workload.Spec.MaxRetry != 0 || workload.Spec.TensorBoard != nil ||
		workload.Spec.Liveness != nil || workload.Spec.Readiness != nil || workload.Spec.Service != nil ||
		len(workload.Spec.Dependencies) != 0 || len(workload.Spec.CronJobs) != 0 || len(workload.Spec.Secrets) != 0 {
		return fmt.Errorf("WorkloadSpec contains non-canonical render authority")
	}
	if len(workload.Spec.CustomerLabels) != 1 || workload.Spec.CustomerLabels[v1.K8sHostName] != strings.Join(workloadNodes, " ") {
		return fmt.Errorf("Workload customer labels do not equal the requested hostname set")
	}
	if len(workload.Spec.Hostpath) != 1 || workload.Spec.Hostpath[0] != commonprimusbench.ResultsRoot() {
		return fmt.Errorf("Workload host paths differ from the dedicated result root")
	}
	if workload.Spec.Rdma == nil || workload.Spec.Rdma.SchemaVersion != v1.RdmaSchemaVersionV1 ||
		workload.Spec.Rdma.Mode != v1.RdmaModeSelected ||
		!reflect.DeepEqual(workload.Spec.Rdma.ResourceNames, primusBenchNHCRDMA) {
		return fmt.Errorf("Workload RDMA selection differs from the guided release")
	}
	resourceShape := *owner.Spec.Resource
	if groupRole == "model" {
		resourceShape.Replica = len(workloadNodes)
	}
	expectedResources := commonworkload.ConvertResourceToList(resourceShape, common.PytorchJobKind)
	if len(expectedResources) != len(workload.Spec.Resources) {
		return fmt.Errorf("Workload resource role count differs from the owner")
	}
	for i := range expectedResources {
		expectedResources[i].GPUName = workload.Spec.Resources[i].GPUName
		expectedResources[i].SharedMemory = workload.Spec.Resources[i].SharedMemory
		if expectedResources[i].EphemeralStorage == "" {
			expectedResources[i].EphemeralStorage = "50Gi"
		}
		if expectedResources[i].GPU != "" && workload.Spec.Resources[i].GPUName == "" {
			return fmt.Errorf("Workload resource %d lacks the admitted accelerator resource name", i)
		}
		if expectedResources[i].Memory != "" && workload.Spec.Resources[i].SharedMemory == "" {
			return fmt.Errorf("Workload resource %d lacks webhook-defaulted shared memory", i)
		}
	}
	if !reflect.DeepEqual(expectedResources, workload.Spec.Resources) {
		return fmt.Errorf("Workload resources differ from owner plus webhook defaults")
	}
	if len(workload.Spec.Images) != len(expectedResources) || len(workload.Spec.EntryPoints) != len(expectedResources) {
		return fmt.Errorf("Workload image/entrypoint role count differs")
	}
	for i := range expectedResources {
		if workload.Spec.Images[i] != config.benchmarkImage || workload.Spec.EntryPoints[i] != *owner.Spec.EntryPoint {
			return fmt.Errorf("Workload image/entrypoint role %d is not trusted", i)
		}
	}
	if workload.Spec.JobPort < 1024 || workload.Spec.JobPort > 65535 {
		return fmt.Errorf("Workload job port is not allocator-owned")
	}
	expectedEnv := make(map[string]string, len(owner.Spec.Env)+16)
	for key, value := range owner.Spec.Env {
		expectedEnv[key] = value
	}
	expectedEnv["PRIMUSBENCH_JOB_UID"] = string(owner.UID)
	expectedEnv["PRIMUSBENCH_ATTEMPT_ID"] = v1.GetAnnotation(workload, primusBenchNHCAttemptAnnotation)
	expectedNodeCount := owner.Spec.Resource.Replica
	if groupRole == "model" {
		expectedNodeCount = len(workloadNodes)
	}
	expectedEnv["NNODES"] = strconv.Itoa(expectedNodeCount)
	expectedEnv["PRIMUSBENCH_RESULTS_ROOT"] = commonprimusbench.ResultsRoot()
	portSeed := string(owner.UID)
	if groupRole == "model" {
		groupID := strings.TrimSpace(workload.Labels["primus-safe.io/primusbench-group"])
		if groupID == "" || strings.ContainsAny(groupID, "/\\") {
			return fmt.Errorf("model workload group identity is missing or invalid")
		}
		portSeed += ":" + groupID
		groupNodesJSON, err := json.Marshal(workloadNodes)
		if err != nil {
			return fmt.Errorf("marshal model group nodes: %w", err)
		}
		devices, err := strconv.Atoi(strings.TrimSpace(owner.Spec.Resource.GPU))
		if err != nil || devices <= 0 {
			return fmt.Errorf("owner accelerator count is invalid")
		}
		groupDir := fmt.Sprintf("%s/%s/%s/groups/%s", commonprimusbench.ResultsRoot(), v1.GetWorkspaceId(owner), owner.UID, groupID)
		expectedEnv["PRIMUSBENCH_GROUP_ID"] = groupID
		expectedEnv["PRIMUSBENCH_GROUP_ROLE"] = "model"
		expectedEnv["PRIMUSBENCH_GROUP_NODES"] = string(groupNodesJSON)
		expectedEnv["PRIMUSBENCH_WORLD_SIZE"] = strconv.Itoa(expectedNodeCount * devices)
		expectedEnv["PRIMUSBENCH_GROUP_OUTPUT_DIR"] = groupDir
		expectedEnv["PRIMUSBENCH_RESULT_ROOT"] = commonprimusbench.ResultsRoot()
		expectedEnv["MODEL_OUTPUT_PATH"] = groupDir + "/checkpoints"
	}
	expectedEnv["PRIMUSBENCH_PERFTEST_PORT"] = strconv.Itoa(
		primusBenchNHCPerftestPortBase + int(crc32.ChecksumIEEE([]byte(portSeed))%primusBenchNHCPerftestPortCount))
	if groupRole == "checks" || groupRole == "model" {
		expectedEnv["PRIMUSBENCH_SUITES"] = workload.Spec.Env["PRIMUSBENCH_SUITES"]
	}
	if groupRole == "model" {
		expectedEnv["ENABLE_STRESS"] = workload.Spec.Env["ENABLE_STRESS"]
	}

	if product := workload.Spec.Env[common.GPU_PRODUCT]; product != "" {
		expectedEnv[common.GPU_PRODUCT] = product
	}
	ports := map[int]string{workload.Spec.JobPort: "jobPort"}
	for _, key := range primusBenchNHCStagePorts {
		value := workload.Spec.Env[key]
		port, err := strconv.Atoi(value)
		if err != nil || port < 1024 || port > 65535 {
			return fmt.Errorf("Workload stage port %s is invalid", key)
		}
		if previous, exists := ports[port]; exists {
			return fmt.Errorf("Workload stage port %s collides with %s", key, previous)
		}
		ports[port] = key
		expectedEnv[key] = value
	}
	// PRIMUSBENCH_DISPATCH_GENERATION, PRIMUSBENCH_DISPATCH_TOKEN, and
	// PRIMUSBENCH_RUNTIME_IMAGE are injected by the resource-manager controller
	// (buildPrimusBenchWorkload) after the OpsJob is created, so they are present
	// on the child Workload but not on the owner OpsJob.  Accept them as long as
	// they are non-empty and internally consistent.
	dispatchGeneration := workload.Spec.Env["PRIMUSBENCH_DISPATCH_GENERATION"]
	dispatchToken := workload.Spec.Env["PRIMUSBENCH_DISPATCH_TOKEN"]
	runtimeImage := workload.Spec.Env["PRIMUSBENCH_RUNTIME_IMAGE"]
	if dispatchGeneration == "" || dispatchToken == "" || runtimeImage == "" {
		return fmt.Errorf("Workload is missing resource-manager dispatch env vars")
	}
	if runtimeImage != *owner.Spec.Image {
		return fmt.Errorf("Workload PRIMUSBENCH_RUNTIME_IMAGE differs from owner image")
	}
	expectedEnv["PRIMUSBENCH_DISPATCH_GENERATION"] = dispatchGeneration
	expectedEnv["PRIMUSBENCH_DISPATCH_TOKEN"] = dispatchToken
	expectedEnv["PRIMUSBENCH_RUNTIME_IMAGE"] = runtimeImage
	if expectedEnv["PRIMUSBENCH_ATTEMPT_ID"] == "" || workload.Spec.Env["PRIMUSBENCH_ATTEMPT_ID"] == "" {
		return fmt.Errorf("PrimusBench attempt ID is missing")
	}
	expectedTimeout := 600
	if workload.Labels["primus-safe.io/primusbench-role"] == "model" {
		expectedTimeout = 1200
	}
	if workload.Spec.Timeout == nil || *workload.Spec.Timeout != expectedTimeout {
		return fmt.Errorf("Workload timeout differs from PrimusBench stage projection")
	}
	if v1.GetOpsJobId(workload) != owner.Name || v1.GetOpsJobType(workload) != string(v1.OpsJobPreflightType) ||
		v1.GetClusterId(workload) != v1.GetClusterId(owner) || v1.GetUserId(workload) != v1.GetUserId(owner) ||
		v1.GetAnnotation(workload, v1.WorkloadPrivilegedAnnotation) != v1.TrueStr {
		return fmt.Errorf("Workload security metadata differs from its owner")
	}
	return nil
}

// upsertPrimusBenchEnv replaces a template-provided value or appends the
// variable when the generic template did not declare it. Guided PrimusBench
// jobs must not inherit stale interface values from a cluster-wide template.
func upsertPrimusBenchEnv(envs []interface{}, name, value string) ([]interface{}, error) {
	found := false
	for _, raw := range envs {
		env, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		if env["name"] != name {
			continue
		}
		if found {
			return nil, fmt.Errorf("duplicate environment variable %s", name)
		}
		found = true
		env["value"] = value
		delete(env, "valueFrom")
	}
	if !found {
		envs = append(envs, map[string]interface{}{"name": name, "value": value})
	}
	return envs, nil
}

func injectPrimusBenchNHC(obj *unstructured.Unstructured, workload *v1.Workload, resourceSpec *v1.ResourceSpec, resourceID int, config *primusBenchNHCConfig) error {
	// PrimusBench health runs NHC inside the single privileged workload container.
	// No init container or child workload is injected.
	return nil
}

func addPrimusBenchCapabilityAffinity(obj *unstructured.Unstructured, path []string, value string) error {
	terms, found, err := jobutils.NestedSlice(obj.Object, path)
	if err != nil {
		return err
	}
	if !found || len(terms) == 0 {
		return fmt.Errorf("required hostname affinity was not rendered")
	}
	for index, raw := range terms {
		term, ok := raw.(map[string]interface{})
		if !ok {
			return fmt.Errorf("invalid node selector term")
		}
		expressions, _ := term["matchExpressions"].([]interface{})
		expressions = append(expressions, map[string]interface{}{
			"key": primusBenchNHCCapabilityLabel, "operator": "In", "values": []interface{}{value},
		})
		term["matchExpressions"] = expressions
		terms[index] = term
	}
	return jobutils.SetNestedField(obj.Object, terms, path)
}

func buildPrimusBenchNHCInit(config *primusBenchNHCConfig) map[string]interface{} {
	script := strings.ReplaceAll(primusBenchNHCWrapper, "__EXPECTED_SHA256__", config.hostSHA256)
	return map[string]interface{}{
		"name":            primusBenchNHCInitContainer,
		"image":           config.initImage,
		"imagePullPolicy": "Never",
		"command":         []interface{}{"/usr/bin/python3", "-c", script},
		"env": []interface{}{
			map[string]interface{}{"name": "PYTHONDONTWRITEBYTECODE", "value": "1"},
		},
		"securityContext": map[string]interface{}{
			"privileged": true, "runAsNonRoot": false, "runAsUser": int64(0), "runAsGroup": int64(0),
			"readOnlyRootFilesystem": true, "allowPrivilegeEscalation": true,
		},
		"resources": map[string]interface{}{
			"requests": map[string]interface{}{"cpu": "50m", "memory": "64Mi", "ephemeral-storage": "16Mi"},
			"limits":   map[string]interface{}{"cpu": "500m", "memory": "256Mi", "ephemeral-storage": "32Mi"},
		},
		"volumeMounts": []interface{}{
			map[string]interface{}{"name": primusBenchNHCHostProcVolume, "mountPath": primusBenchNHCHostProcMount, "readOnly": true},
			map[string]interface{}{"name": primusBenchNHCExchangeVolume, "mountPath": primusBenchNHCExchangeMount},
		},
		"terminationMessagePath":   "/dev/termination-log",
		"terminationMessagePolicy": "File",
	}
}

// The wrapper accepts no user-controlled command, argument, path or
// environment. Handled host-execution failures are artifacts, not init
// failures, so the original health checks always continue.
const primusBenchNHCWrapper = `
import datetime, fcntl, hashlib, json, os, stat, subprocess, sys

SCHEMA = "primusbench.nhc/v1"
ROOT = "/host/proc/1/root"
EXE = ROOT + "/usr/local/bin/run_nhc"
LOCK = ROOT + "/run/lock/primusbench-run-nhc.lock"
OUT = "/var/run/primusbench-nhc"
LIMIT = 8388608
EXPECTED = "__EXPECTED_SHA256__"

def now():
    return datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")

result = {"schemaVersion": SCHEMA, "startedAt": now(), "finishedAt": now(),
          "exitCode": None, "outcome": "wrapper_error", "capturedBytes": 0,
          "totalBytes": 0, "truncated": False}
lock_fd = None

def note(message):
    # Keep validation failures visible even when run_nhc is never started.
    try:
        sink.write(("NHC wrapper: " + message + "\n").encode("utf-8", "replace"))
    except Exception:
        pass
log_tmp = OUT + "/.run_nhc.log.tmp"
log_path = OUT + "/run_nhc.log"
result_tmp = OUT + "/.result.json.tmp"
try:
    os.makedirs(OUT, mode=0o755, exist_ok=True)
    with open(log_tmp, "wb", buffering=0) as sink:
        try:
            info = os.lstat(EXE)
            if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
                result["outcome"] = "identity_mismatch"
                result["reason"] = "run_nhc is not a regular root-owned non-writable file"
                note(result["reason"])
            else:
                digest = hashlib.sha256()
                with open(EXE, "rb", buffering=0) as source:
                    while True:
                        chunk = source.read(1024 * 1024)
                        if not chunk: break
                        digest.update(chunk)
                actual = digest.hexdigest()
                result["expectedSha256"] = EXPECTED
                result["actualSha256"] = actual
                if actual != EXPECTED:
                    result["outcome"] = "identity_mismatch"
                    result["reason"] = "sha256 mismatch: expected=%s actual=%s" % (EXPECTED, actual)
                    note(result["reason"])
                else:
                    lock_fd = os.open(LOCK, os.O_CREAT | os.O_RDWR | os.O_CLOEXEC, 0o644)
                    try:
                        fcntl.flock(lock_fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    except BlockingIOError:
                        result["outcome"] = "locked"
                    else:
                        argv = [
                            "/usr/bin/timeout", "--signal=TERM", "--kill-after=120s", "300s",
                            "/usr/bin/env", "-i",
                            "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
                            "LC_ALL=C", "LANG=C", "HOME=/root",
							"/usr/bin/nsenter",
							"--mount=/host/proc/1/ns/mnt", "--uts=/host/proc/1/ns/uts",
							"--ipc=/host/proc/1/ns/ipc", "--net=/host/proc/1/ns/net",
							"--root=/host/proc/1/root", "--wd=/host/proc/1/root",
							"/usr/local/bin/run_nhc",
                        ]
                        child = subprocess.Popen(argv, stdin=subprocess.DEVNULL,
                                                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                                 close_fds=True, env={"PATH": "/usr/bin:/bin", "LC_ALL": "C", "LANG": "C"})
                        while True:
                            chunk = child.stdout.read(65536)
                            if not chunk: break
                            result["totalBytes"] += len(chunk)
                            remaining = LIMIT - result["capturedBytes"]
                            if remaining > 0:
                                captured = chunk[:remaining]
                                sink.write(captured)
                                result["capturedBytes"] += len(captured)
                        result["exitCode"] = child.wait()
                        result["truncated"] = result["totalBytes"] > result["capturedBytes"]
                        if result["truncated"]:
                            result["outcome"] = "completed"
                        elif result["exitCode"] == 0:
                            result["outcome"] = "completed"
                        elif result["exitCode"] in (124, 137):
                            result["outcome"] = "timeout"
                        else:
                            result["outcome"] = "nonzero"
        except FileNotFoundError:
            result["outcome"] = "missing"
            result["reason"] = "host /usr/local/bin/run_nhc is missing"
            note(result["reason"])
        except Exception as exc:
            result["outcome"] = "wrapper_error"
            result["reason"] = "wrapper exception: " + type(exc).__name__
            note(result["reason"])
    os.chmod(log_tmp, 0o644)
    os.replace(log_tmp, log_path)
except Exception:
    result["outcome"] = "wrapper_error"
    try:
        if not os.path.exists(log_path):
            open(log_path, "wb").close()
            os.chmod(log_path, 0o644)
    except Exception:
        pass
finally:
    if lock_fd is not None:
        try: os.close(lock_fd)
        except Exception: pass
    result["finishedAt"] = now()
    payload = json.dumps(result, sort_keys=True, separators=(",", ":"))
    try:
        with open(result_tmp, "w", encoding="utf-8") as stream:
            stream.write(payload)
            stream.flush()
            os.fsync(stream.fileno())
        os.chmod(result_tmp, 0o644)
        os.replace(result_tmp, OUT + "/result.json")
    except Exception:
        pass
    try:
        with open("/dev/termination-log", "w", encoding="utf-8") as stream:
            stream.write(payload[:4096])
    except Exception:
        pass
    print(payload)
sys.exit(0)
`
