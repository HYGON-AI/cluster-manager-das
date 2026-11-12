// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package optimization

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrlfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	dbclient "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client"
	mock_client "github.com/HYGON-AI-DAS/SAFE/common/pkg/database/client/mock"
)

func TestBuildOptimizationResourceOverrideUsesOnlySelectedAccelerator(t *testing.T) {
	for _, resourceName := range []string{common.HygonHcu, string(common.LegacyGpu), common.NvidiaGpu} {
		resources := buildOptimizationResourceOverride(8, 96, 1024, resourceName)

		assert.Equal(t, "8", resources["gpu"])
		assert.Equal(t, "8", resources[resourceName])
		assert.Equal(t, "96", resources["cpu"])
		assert.Equal(t, "1024Gi", resources["memory"])
		assert.Len(t, resources, 4)
	}

	resources := buildOptimizationResourceOverride(4, 32, 128, "")
	assert.Equal(t, map[string]string{
		"gpu": "4", "cpu": "32", "memory": "128Gi",
	}, resources)

	for _, invalidName := range []string{"cpu", "memory", "gpu", "kubernetes.io/foo"} {
		resources = buildOptimizationResourceOverride(4, 32, 128, invalidName)
		assert.Equal(t, map[string]string{
			"gpu": "4", "cpu": "32", "memory": "128Gi",
		}, resources)
	}
}

func TestValidateOptimizationGPUResourceName(t *testing.T) {
	for _, resourceName := range []string{common.HygonHcu, string(common.LegacyGpu), common.NvidiaGpu} {
		actual, err := validateOptimizationGPUResourceName(resourceName)
		assert.NoError(t, err)
		assert.Equal(t, resourceName, actual)
	}
	for _, resourceName := range []string{"cpu", "memory", "gpu", "kubernetes.io/foo"} {
		actual, err := validateOptimizationGPUResourceName(resourceName)
		assert.Error(t, err)
		assert.Empty(t, actual)
	}
}

func TestResolveOptimizationGPUResourceName(t *testing.T) {
	scheme := runtime.NewScheme()
	assert.NoError(t, v1.AddToScheme(scheme))

	workspaceAnnotated := &v1.Workspace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-annotated",
			Annotations: map[string]string{
				v1.GpuResourceNameAnnotation: common.LegacyGpu,
			},
		},
		Spec: v1.WorkspaceSpec{Cluster: "cluster-annotated", NodeFlavor: "flavor-hygon"},
	}
	workspaceFlavor := &v1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-flavor"},
		Spec:       v1.WorkspaceSpec{Cluster: "cluster-annotated", NodeFlavor: "flavor-hygon"},
	}
	workspaceCluster := &v1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-cluster"},
		Spec:       v1.WorkspaceSpec{Cluster: "cluster-annotated"},
	}
	workspaceGeneric := &v1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-generic"},
	}
	workspaceInvalid := &v1.Workspace{
		ObjectMeta: metav1.ObjectMeta{
			Name: "ws-invalid",
			Annotations: map[string]string{
				v1.GpuResourceNameAnnotation: "cpu",
			},
		},
	}
	nodeFlavor := &v1.NodeFlavor{
		ObjectMeta: metav1.ObjectMeta{Name: "flavor-hygon"},
		Spec: v1.NodeFlavorSpec{
			Gpu: &v1.GpuChip{ResourceName: common.HygonHcu},
		},
	}
	cluster := &v1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name: "cluster-annotated",
			Annotations: map[string]string{
				v1.GpuResourceNameAnnotation: common.NvidiaGpu,
			},
		},
	}
	h := &Handler{
		k8sClient: ctrlfake.NewClientBuilder().WithScheme(scheme).WithObjects(
			workspaceAnnotated,
			workspaceFlavor,
			workspaceCluster,
			workspaceGeneric,
			workspaceInvalid,
			nodeFlavor,
			cluster,
		).Build(),
	}

	ctx := context.Background()
	resourceName, err := h.resolveOptimizationGPUResourceName(
		ctx, workspaceAnnotated.Name, " example.com/custom ",
	)
	assert.NoError(t, err)
	assert.Equal(t, "example.com/custom", resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(
		ctx, workspaceAnnotated.Name, "",
	)
	assert.NoError(t, err)
	assert.Equal(t, common.LegacyGpu, resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(
		ctx, workspaceFlavor.Name, "",
	)
	assert.NoError(t, err)
	assert.Equal(t, common.HygonHcu, resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(
		ctx, workspaceCluster.Name, "",
	)
	assert.NoError(t, err)
	assert.Equal(t, common.NvidiaGpu, resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(ctx, workspaceGeneric.Name, "")
	assert.NoError(t, err)
	assert.Empty(t, resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(ctx, "missing", "")
	assert.NoError(t, err)
	assert.Empty(t, resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(ctx, workspaceInvalid.Name, "")
	assert.NoError(t, err)
	assert.Empty(t, resourceName)

	resourceName, err = h.resolveOptimizationGPUResourceName(
		ctx, workspaceAnnotated.Name, "not a resource name",
	)
	assert.Error(t, err)
	assert.Empty(t, resourceName)
}

func TestResolveModelForOptimization(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	// modelID empty -> error.
	mockDB := mock_client.NewMockInterface(ctrl)
	_, err := ResolveModelForOptimization(context.Background(), mockDB, nil, "", "ws")
	assert.Error(t, err)

	// nil db -> error.
	_, err = ResolveModelForOptimization(context.Background(), nil, nil, "m1", "ws")
	assert.Error(t, err)

	// model not found.
	mockDB.EXPECT().GetModelByID(gomock.Any(), "m1").Return(nil, errors.New("missing"))
	_, err = ResolveModelForOptimization(context.Background(), mockDB, nil, "m1", "ws")
	assert.Error(t, err)

	// wrong access mode.
	mockDB.EXPECT().GetModelByID(gomock.Any(), "m2").Return(&dbclient.Model{ID: "m2", AccessMode: "remote_api"}, nil)
	_, err = ResolveModelForOptimization(context.Background(), mockDB, nil, "m2", "ws")
	assert.Error(t, err)

	// not Ready.
	mockDB.EXPECT().GetModelByID(gomock.Any(), "m3").Return(&dbclient.Model{ID: "m3", AccessMode: "local", Phase: "Downloading"}, nil)
	_, err = ResolveModelForOptimization(context.Background(), mockDB, nil, "m3", "ws")
	assert.Error(t, err)

	// success.
	mockDB.EXPECT().GetModelByID(gomock.Any(), "m4").Return(&dbclient.Model{
		ID:          "m4",
		DisplayName: "Model 4",
		AccessMode:  "local",
		Phase:       "Ready",
		LocalPaths:  `[{"workspace":"ws","status":"Ready","path":"/data/m4"}]`,
	}, nil)
	resolved, err := ResolveModelForOptimization(context.Background(), mockDB, nil, "m4", "ws")
	assert.NoError(t, err)
	assert.Equal(t, "/data/m4", resolved.LocalPath)
}

func TestSubmitTaskBranches(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	// baseURL empty -> internal error.
	h := &Handler{clawClient: NewClawClient("", ""), hubs: newHubRegistry()}
	_, err := h.submitTask(context.Background(), &CreateTaskRequest{ModelID: "m1"}, "u1", "user", "", "bearer")
	assert.Error(t, err)

	// baseURL set but empty bearer -> unauthorized.
	h2 := &Handler{clawClient: NewClawClient("https://claw", ""), hubs: newHubRegistry()}
	_, err = h2.submitTask(context.Background(), &CreateTaskRequest{ModelID: "m1"}, "u1", "user", "", "")
	assert.Error(t, err)

	// concurrency limit exceeded -> bad request.
	mockDB := mock_client.NewMockInterface(ctrl)
	mockDB.EXPECT().CountWorkloads(gomock.Any(), gomock.Any()).Return(5, nil)
	h3 := &Handler{
		clawClient:    NewClawClient("https://claw", ""),
		dbClient:      mockDB,
		hubs:          newHubRegistry(),
		maxConcurrent: 3,
		defaultWS:     "ws",
	}
	_, err = h3.submitTask(context.Background(), &CreateTaskRequest{ModelID: "m1"}, "u1", "user", "", "bearer")
	assert.Error(t, err)
}

func TestCreateTaskInvalidJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{clawClient: NewClawClient("", ""), hubs: newHubRegistry()}
	rsp := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rsp)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{not-json"))
	c.Request.Header.Set("Content-Type", "application/json")
	h.CreateTask(c)
	assert.NotEqual(t, http.StatusOK, rsp.Code)
}

func TestRecoverRunningTasks(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	// Empty list -> no-op.
	mockDB := mock_client.NewMockInterface(ctrl)
	mockDB.EXPECT().ListOptimizationTasks(gomock.Any(), gomock.Any()).Return(nil, int64(0), nil)
	h := &Handler{dbClient: mockDB, hubs: newHubRegistry(), clawClient: NewClawClient("", "")}
	h.recoverRunningTasks(context.Background())

	// List error -> no-op (logged).
	mockDB2 := mock_client.NewMockInterface(ctrl)
	mockDB2.EXPECT().ListOptimizationTasks(gomock.Any(), gomock.Any()).Return(nil, int64(0), errors.New("db down"))
	h2 := &Handler{dbClient: mockDB2, hubs: newHubRegistry(), clawClient: NewClawClient("", "")}
	h2.recoverRunningTasks(context.Background())

	// Task with no claw session -> marked failed (synchronous).
	mockDB3 := mock_client.NewMockInterface(ctrl)
	mockDB3.EXPECT().ListOptimizationTasks(gomock.Any(), gomock.Any()).
		Return([]*dbclient.OptimizationTask{{ID: "t1", ClawSessionID: ""}}, int64(1), nil)
	mockDB3.EXPECT().UpdateOptimizationTaskStatus(
		gomock.Any(), "t1", dbclient.OptimizationTaskStatusFailed, gomock.Any(), gomock.Any()).Return(nil)
	h3 := &Handler{dbClient: mockDB3, hubs: newHubRegistry(), clawClient: NewClawClient("", "")}
	h3.recoverRunningTasks(context.Background())
}
