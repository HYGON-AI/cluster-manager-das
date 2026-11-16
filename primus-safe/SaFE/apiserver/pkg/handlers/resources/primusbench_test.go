/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
)

func validPrimusBenchRequest() *view.CreatePrimusBenchRequest {
	return &view.CreatePrimusBenchRequest{
		Name: "bench", WorkspaceId: "ws", Inputs: []v1.Parameter{{Name: v1.ParameterNode, Value: "node-1"}},
		Suites: []string{"health"}, TimeoutSecond: 1200,
		Resource: v1.WorkloadResource{CPU: "4", GPU: "1", Memory: "16Gi", EphemeralStorage: "20Gi"},
	}
}

func TestValidatePrimusBenchRequest(t *testing.T) {
	req := validPrimusBenchRequest()
	suites, err := validatePrimusBenchRequest(req)
	require.NoError(t, err)
	assert.Equal(t, []string{"health"}, suites)

	req.Inputs = append(req.Inputs, req.Inputs[0])
	_, err = validatePrimusBenchRequest(req)
	assert.Error(t, err)
}

func TestValidatePrimusBenchTimeout(t *testing.T) {
	for _, tc := range []struct {
		name    string
		suites  []string
		total   int
		wantErr bool
	}{
		{name: "legacy_total_is_not_compared_with_stage_sum", suites: []string{"health", "network"}, total: 2399},
		{name: "zero_total_stays_disabled", suites: []string{"health", "network"}, total: 0},
		{name: "full_does_not_insert_a_total_deadline", suites: []string{"full"}, total: 0},
		{name: "legacy_total_upper_bound_is_accepted", suites: []string{"health"}, total: 86400},
		{name: "legacy_total_above_upper_bound_is_rejected", suites: []string{"health"}, total: 86401, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := validPrimusBenchRequest()
			req.Suites = tc.suites
			req.TimeoutSecond = tc.total
			req.HealthTimeoutSecond = 1200
			req.NetworkTimeoutSecond = 1200
			_, err := validatePrimusBenchRequest(req)
			if tc.wantErr {
				assert.ErrorContains(t, err, "timeoutSecond must not exceed 86400")
			} else {
				require.NoError(t, err)
			}
			// Admission preserves caller-supplied deadlines instead of deriving a total.
			assert.Equal(t, tc.total, req.TimeoutSecond)
			assert.Equal(t, 1200, req.HealthTimeoutSecond)
			assert.Equal(t, 1200, req.NetworkTimeoutSecond)
		})
	}

	req := validPrimusBenchRequest()
	req.Suites = []string{"model"}
	_, err := validatePrimusBenchRequest(req)
	assert.ErrorContains(t, err, "model configuration is required")
}

func TestValidatePrimusBenchStageTimeoutBounds(t *testing.T) {
	for _, suite := range []string{"health", "network", "compute", "storage", "model"} {
		for _, tc := range []struct {
			name    string
			seconds int
			wantErr bool
		}{
			{name: "negative", seconds: -1, wantErr: true},
			{name: "zero_keeps_runtime_default", seconds: 0},
			{name: "positive", seconds: 600},
			{name: "upper_bound", seconds: 86400},
			{name: "above_upper_bound", seconds: 86401, wantErr: true},
		} {
			t.Run(suite+"/"+tc.name, func(t *testing.T) {
				req := validPrimusBenchRequest()
				fields := map[string]*int{
					"health": &req.HealthTimeoutSecond, "network": &req.NetworkTimeoutSecond,
					"compute": &req.ComputeTimeoutSecond, "storage": &req.StorageTimeoutSecond,
					"model": &req.ModelTimeoutSecond,
				}
				*fields[suite] = tc.seconds
				err := validatePrimusBenchTimeout(req, []string{suite})
				if tc.wantErr {
					assert.ErrorContains(t, err, suite+" timeout must be between 0 and 86400 seconds")
				} else {
					require.NoError(t, err)
				}
				assert.Equal(t, tc.seconds, *fields[suite])
			})
		}
	}
	require.Error(t, validatePrimusBenchTimeout(nil, []string{"health"}))
}

func TestBuildPrimusBenchTimeoutEnv(t *testing.T) {
	req := validPrimusBenchRequest()
	req.TimeoutSecond = 0
	req.Suites = []string{"health", "network", "compute", "storage", "model"}
	req.HealthTimeoutSecond = 600
	req.NetworkTimeoutSecond = 601
	req.ComputeTimeoutSecond = 300
	req.StorageTimeoutSecond = 301
	req.ModelTimeoutSecond = 1800
	req.Model = &view.PrimusBenchModel{Source: "script", ScriptPath: "/workspace/train.sh", Image: "example/train:v1"}
	env := buildPrimusBenchEnv(req, req.Suites)
	assert.Equal(t, "600", env["PRIMUSBENCH_HEALTH_TIMEOUT_SECONDS"])
	assert.Equal(t, "601", env["PRIMUSBENCH_NETWORK_TIMEOUT_SECONDS"])
	assert.Equal(t, "300", env["PRIMUSBENCH_COMPUTE_TIMEOUT_SECONDS"])
	assert.Equal(t, "301", env["PRIMUSBENCH_STORAGE_TIMEOUT_SECONDS"])
	assert.Equal(t, "1800", env["PRIMUSBENCH_MODEL_TIMEOUT_SECONDS"])
	assert.Zero(t, req.TimeoutSecond)

	// Omitted stage values do not override the runtime's own defaults.
	env = buildPrimusBenchEnv(validPrimusBenchRequest(), []string{"health"})
	for _, key := range []string{
		"PRIMUSBENCH_HEALTH_TIMEOUT_SECONDS", "PRIMUSBENCH_NETWORK_TIMEOUT_SECONDS",
		"PRIMUSBENCH_COMPUTE_TIMEOUT_SECONDS", "PRIMUSBENCH_STORAGE_TIMEOUT_SECONDS",
		"PRIMUSBENCH_MODEL_TIMEOUT_SECONDS",
	} {
		assert.NotContains(t, env, key)
	}
}

func TestValidatePrimusBenchWorkspacePaths(t *testing.T) {
	req := validPrimusBenchRequest()
	req.Suites = []string{"model"}
	req.Model = &view.PrimusBenchModel{Source: "script", ScriptPath: "/workspace/train.sh", Image: "example/train:v1"}
	workspace := &v1.Workspace{Spec: v1.WorkspaceSpec{Volumes: []v1.WorkspaceVolume{{MountPath: "/workspace"}}}}
	_, err := validatePrimusBenchWorkspacePaths(req, workspace)
	require.NoError(t, err)
	req.Model.ScriptPath = "/unregistered/train.sh"
	_, err = validatePrimusBenchWorkspacePaths(req, workspace)
	assert.Error(t, err)
}

func TestValidatePrimusBenchScriptInputs(t *testing.T) {
	req := validPrimusBenchRequest()
	req.Model = &view.PrimusBenchModel{ScriptPath: "/workspace/train.sh", Image: "example/train:v1"}
	require.NoError(t, validatePrimusBenchModel(req, true))
	assert.Equal(t, "script", req.Model.Source)
	req.Model.Image = ""
	require.ErrorContains(t, validatePrimusBenchModel(req, true), "model image is required")
	req.Model.Image = "example/train:v1"
	req.Model.CaseId = "legacy/case"
	require.ErrorContains(t, validatePrimusBenchModel(req, true), "user-provided training script")
	req.Model.CaseId = ""
	req.Model.ScriptPath = "/workspace/../etc/train.sh"
	require.ErrorContains(t, validatePrimusBenchModel(req, true), "clean absolute .sh path")
}

func TestPrimusBenchModelAcceptsUserImageReferences(t *testing.T) {
	for _, image := range []string{
		"registry.example/train:latest",
		"registry.example:5000/train",
		"train",
		"primus-safe/train:v1.0.0",
		"registry.example/train@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	} {
		t.Run(image, func(t *testing.T) {
			req := &view.CreatePrimusBenchRequest{Model: &view.PrimusBenchModel{
				ScriptPath: "/shared/train.sh",
				Image:      " " + image + " ",
			}}
			require.NoError(t, validatePrimusBenchModel(req, true))
			assert.Equal(t, image, req.Model.Image)
		})
	}
}
