/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package view

type DiscoverRdmaResourcesRequest struct {
	Workspace       string            `json:"workspace" binding:"required"`
	Cluster         string            `json:"cluster,omitempty"`
	NodeFlavor      string            `json:"nodeFlavor,omitempty"`
	NodesAffinity   string            `json:"nodesAffinity,omitempty"`
	SpecifiedNodes  []string          `json:"specifiedNodes,omitempty"`
	ExcludedNodes   []string          `json:"excludedNodes,omitempty"`
	CustomerLabels  map[string]string `json:"customerLabels,omitempty"`
	TolerateAll     bool              `json:"tolerateAllTaints,omitempty"`
}

type RdmaResourceItem struct {
	Name             string `json:"name"`
	MinAllocatable   string `json:"minAllocatable"`
	RequestPerGpuPod int64  `json:"requestPerGpuPod"`
}

type DiscoverRdmaResourcesResponse struct {
	SchemaVersion  string             `json:"schemaVersion"`
	ObservedAt    string             `json:"observedAt"`
	CandidateCount int               `json:"candidateCount"`
	Resources     []RdmaResourceItem `json:"resources"`
}
