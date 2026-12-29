/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package view

import v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"

// CreatePrimusBenchRequest is the typed, non-programmable public contract for
// workspace PrimusBench. Image, command, environment and mounts are always
// supplied by the API server.
type CreatePrimusBenchRequest struct {
	Name                 string              `json:"name" binding:"required,max=63"`
	WorkspaceId          string              `json:"workspaceId" binding:"required,max=64"`
	Inputs               []v1.Parameter      `json:"inputs" binding:"required,min=1"`
	Suites               []string            `json:"suites" binding:"required,min=1"`
	Resource             v1.WorkloadResource `json:"resource" binding:"required"`
	TimeoutSecond        int                 `json:"timeoutSecond,omitempty"` // legacy total timeout; PrimusBench uses per-stage values
	HealthTimeoutSecond  int                 `json:"healthTimeoutSecond,omitempty"`
	NetworkTimeoutSecond int                 `json:"networkTimeoutSecond,omitempty"`
	ComputeTimeoutSecond int                 `json:"computeTimeoutSecond,omitempty"`
	StorageTimeoutSecond int                 `json:"storageTimeoutSecond,omitempty"`
	ModelTimeoutSecond   int                 `json:"modelTimeoutSecond,omitempty"`
	Stress               *PrimusBenchStress  `json:"stress,omitempty"`
	Model                *PrimusBenchModel   `json:"model,omitempty"`
}

type PrimusBenchStress struct {
	Enabled bool `json:"enabled"`
	Minutes int  `json:"minutes,omitempty"`
}

type PrimusBenchModel struct {
	Source     string `json:"source" binding:"omitempty,oneof=script"`
	CaseId     string `json:"caseId,omitempty" binding:"max=128"`
	ScriptPath string `json:"scriptPath" binding:"required,max=2048"`
	Image      string `json:"image" binding:"required,max=1024"`
	// NodesPerGroup is a string to represent the special "all" value without
	// overloading zero. NodeGroupMode is optional for older clients; the API
	// infers it from whether nodeGroups is present.
	NodesPerGroup string     `json:"nodesPerGroup,omitempty"`
	NodeGroupMode string     `json:"nodeGroupMode,omitempty"`
	NodeGroups    [][]string `json:"nodeGroups,omitempty"`
}
