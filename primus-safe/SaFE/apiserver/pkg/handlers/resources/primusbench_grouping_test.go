/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	commonprimusbench "github.com/HYGON-AI-DAS/SAFE/common/pkg/primusbench"
)

func TestCompactPrimusBenchNodeInputs(t *testing.T) {
	job := &v1.OpsJob{Spec: v1.OpsJobSpec{Inputs: []v1.Parameter{
		{Name: v1.ParameterNode, Value: "n3"},
		{Name: v1.ParameterNode, Value: ""},
		{Name: v1.ParameterNode, Value: "n1"},
		{Name: v1.ParameterNode, Value: "n3"},
		{Name: v1.ParameterNode, Value: "  "},
	}}}

	assert.Equal(t, []string{"n1", "n3"}, compactPrimusBenchNodeInputs(job))
	assert.Equal(t, []v1.Parameter{
		{Name: v1.ParameterNode, Value: "n1"},
		{Name: v1.ParameterNode, Value: "n3"},
	}, job.Spec.Inputs)
}

func TestApplyPrimusBenchGroupingPlanWritesAuditableEnvironment(t *testing.T) {
	req := &view.CreatePrimusBenchRequest{
		Resource: v1.WorkloadResource{GPU: "8"},
		Model:    &view.PrimusBenchModel{NodesPerGroup: "4", NodeGroupMode: "auto"},
	}
	env := map[string]string{}
	plan, err := applyPrimusBenchGroupingPlan(req, []string{"model"},
		[]string{"n10", "n01", "n02", "n03", "n04", "n05", "n06", "n07", "n08", "n09"},
		[]string{"n10", "n01", "n02", "n03", "n04", "n05", "n06", "n07", "n08", "n09"}, env)
	require.NoError(t, err)
	assert.Equal(t, "4", plan.NodesPerGroup)
	assert.Equal(t, []string{"n09", "n10"}, plan.SkippedNodes)
	assert.Equal(t, "auto", env[commonprimusbench.EnvNodeGroupMode])
	assert.Equal(t, "4", env[commonprimusbench.EnvNodesPerGroup])
	assert.NotEmpty(t, env[commonprimusbench.EnvGroupPlan])

	var persisted commonprimusbench.Plan
	require.NoError(t, json.Unmarshal([]byte(env[commonprimusbench.EnvGroupPlan]), &persisted))
	assert.Equal(t, plan, persisted)
	assert.Equal(t, plan.NodeGroups(), req.Model.NodeGroups)
}

func TestPrimusBenchGroupingOnlyActivatesForEffectiveModelSuite(t *testing.T) {
	req := &view.CreatePrimusBenchRequest{
		Resource: v1.WorkloadResource{GPU: "8"},
		Model:    &view.PrimusBenchModel{NodesPerGroup: "2"},
	}
	env := map[string]string{}
	plan, err := applyPrimusBenchGroupingPlan(req, []string{"compute"}, []string{"n1", "n2"}, []string{"n1", "n2"}, env)
	require.NoError(t, err)
	assert.Empty(t, plan.Groups)
	assert.Empty(t, env)

	assert.False(t, primusBenchModelSuiteEffective([]string{"health", "compute"}, req.Model))
	assert.True(t, primusBenchModelSuiteEffective([]string{"full"}, req.Model))
}

func TestValidatePrimusBenchFullSemantics(t *testing.T) {
	req := &view.CreatePrimusBenchRequest{
		Inputs:        []v1.Parameter{{Name: v1.ParameterNode, Value: "n1"}},
		Suites:        []string{"full"},
		TimeoutSecond: 7000,
	}
	suites, err := validatePrimusBenchRequest(req)
	require.NoError(t, err)
	assert.Equal(t, []string{"full"}, suites)

	req.Suites = []string{"full", "health"}
	_, err = validatePrimusBenchRequest(req)
	assert.Error(t, err)
}

func TestApplyPrimusBenchGroupingRejectsFilteredManualMember(t *testing.T) {
	req := &view.CreatePrimusBenchRequest{
		Resource: v1.WorkloadResource{GPU: "8"},
		Model: &view.PrimusBenchModel{
			NodesPerGroup: "2", NodeGroupMode: commonprimusbench.GroupModeManual,
			NodeGroups: [][]string{{"n1", "n2"}},
		},
	}
	_, err := applyPrimusBenchGroupingPlan(req, []string{"model"}, []string{"n1", "n2"}, []string{"n1"}, map[string]string{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "n2")
}
