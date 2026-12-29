/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package resources

import (
	"fmt"

	"github.com/gin-gonic/gin"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/authority"
	"github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/handlers/resources/view"
	apiutils "github.com/HYGON-AI-DAS/SAFE/apiserver/pkg/utils"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonerrors "github.com/HYGON-AI-DAS/SAFE/common/pkg/errors"
	commonrdma "github.com/HYGON-AI-DAS/SAFE/common/pkg/rdma"
)

func (h *Handler) DiscoverRdmaResources(c *gin.Context) {
	handle(c, h.discoverRdmaResources)
}

func (h *Handler) discoverRdmaResources(c *gin.Context) (interface{}, error) {
	req := &view.DiscoverRdmaResourcesRequest{}
	if _, err := apiutils.ParseRequestBody(c.Request, req); err != nil {
		return nil, commonerrors.NewBadRequest("failed to parse RDMA discovery request: " + err.Error())
	}
	ctx := c.Request.Context()
	workspace, err := h.getAdminWorkspace(ctx, req.Workspace)
	if err != nil {
		return nil, err
	}
	if err = h.accessController.Authorize(authority.AccessInput{
		Context: ctx, Resource: workspace, Verb: v1.GetVerb,
		Workspaces: []string{workspace.Name}, UserId: c.GetString(common.UserId),
	}); err != nil {
		return nil, err
	}
	if req.Cluster == "" {
		req.Cluster = workspace.Spec.Cluster
	}
	if req.NodeFlavor == "" {
		req.NodeFlavor = workspace.Spec.NodeFlavor
	}
	nodes := &v1.NodeList{}
	if err = h.List(ctx, nodes, &client.ListOptions{}); err != nil {
		return nil, err
	}
	discovery, err := commonrdma.Discover(nodes.Items, commonrdma.CandidateOptions{
		Cluster: req.Cluster, Workspace: req.Workspace, NodeFlavor: req.NodeFlavor,
		NodesAffinity: req.NodesAffinity, SpecifiedNodes: req.SpecifiedNodes,
		ExcludedNodes: req.ExcludedNodes, CustomerLabels: req.CustomerLabels,
		TolerateAllTaints: req.TolerateAll,
	})
	if err != nil {
		if discoveryErr, ok := err.(*commonrdma.DiscoveryError); ok {
			return nil, commonerrors.NewBadRequest(fmt.Sprintf("%s: %s", discoveryErr.Code, discoveryErr.Message))
		}
		return nil, err
	}
	response := &view.DiscoverRdmaResourcesResponse{
		SchemaVersion: v1.RdmaSchemaVersionV1,
		ObservedAt: discovery.ObservedAt.Format("2006-01-02T15:04:05Z07:00"),
		CandidateCount: len(discovery.Nodes), Resources: make([]view.RdmaResourceItem, 0, len(discovery.ResourceNames)),
	}
	for _, name := range discovery.ResourceNames {
		minimum := discovery.MinAllocatable[corev1.ResourceName(name)]
		response.Resources = append(response.Resources, view.RdmaResourceItem{
			Name: name, MinAllocatable: minimum.String(), RequestPerGpuPod: 1,
		})
	}
	return response, nil
}
