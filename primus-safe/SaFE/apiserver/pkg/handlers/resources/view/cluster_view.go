// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package view

import (
	"github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
)

type CreateClusterRequest struct {
	v1.ControlPlane
	// Cluster name specified by the user
	Name string `json:"name"`
	// Cluster description
	Description string `json:"description,omitempty"`
	// The SSH secret ID specified by the user, which must exist, used for node SSH login.
	SSHSecretId string `json:"sshSecretId,omitempty"`
	// User-defined labels. Keys cannot start with "primus-safe."
	Labels map[string]string `json:"labels,omitempty"`
	// Whether the cluster is under protection. When set to true, direct deletion is not allowed unless the label is removed
	IsProtected bool `json:"isProtected,omitempty"`
	// Whether the cluster is a control plane
	IsControlPlane bool `json:"isControlPlane"`
}

type CreateClusterResponse struct {
	// Cluster ID
	ClusterId string `json:"clusterId"`
}

// ValidateImportedClusterRequest contains credentials used only for a
// read-only connectivity check. Exactly one of Kubeconfig or SecretName must
// be provided.
type ValidateImportedClusterRequest struct {
	Kubeconfig string `json:"kubeconfig,omitempty"`
	SecretName string `json:"secretName,omitempty"`
}

type ImportedClusterNode struct {
	Name       string `json:"name"`
	InternalIP string `json:"internalIP,omitempty"`
	Ready      bool   `json:"ready"`
	CPU        string `json:"cpu,omitempty"`
	Memory     string `json:"memory,omitempty"`
	HCU        string `json:"hcu,omitempty"`
}

type ValidateImportedClusterResponse struct {
	Endpoint          string                `json:"endpoint"`
	CurrentContext    string                `json:"currentContext,omitempty"`
	KubernetesVersion string                `json:"kubernetesVersion"`
	Nodes             []ImportedClusterNode `json:"nodes"`
}

// ImportClusterRequest creates an Imported Cluster. Kubeconfig is persisted
// as a management-cluster Secret; subsequent controllers only use SecretName.
type ImportClusterRequest struct {
	ValidateImportedClusterRequest
	Name                         string `json:"name"`
	Description                  string `json:"description,omitempty"`
	IsProtected                  bool   `json:"isProtected,omitempty"`
	AutoDiscoverNodes            bool   `json:"autoDiscoverNodes,omitempty"`
	LabelNodes                   bool   `json:"labelNodes,omitempty"`
	ManageAddons                 bool   `json:"manageAddons,omitempty"`
	AllowClusterResourceMutation bool   `json:"allowClusterResourceMutation,omitempty"`
	NodeFlavor                   string `json:"nodeFlavor,omitempty"`
	NodeTemplate                 string `json:"nodeTemplate,omitempty"`
}

type ListClusterResponse struct {
	// The total number of clusters
	TotalCount int                   `json:"totalCount"`
	Items      []ClusterResponseItem `json:"items"`
}

type ClusterResponseItem struct {
	// Cluster ID
	ClusterId string `json:"clusterId"`
	// Management mode: Provisioned or Imported.
	ManagementMode string `json:"managementMode"`
	// Imported-cluster capabilities are reported so Web can explain and safely
	// change the operating policy without reading the CR directly.
	AllowClusterResourceMutation bool `json:"allowClusterResourceMutation,omitempty"`
	ManageAddons                 bool `json:"manageAddons,omitempty"`
	// User ID who created the cluster.
	UserId string `json:"userId"`
	// Cluster status, e.g. Ready,Creating,Failed,Deleting
	Phase string `json:"phase"`
	// Whether the cluster is under protection
	IsProtected bool `json:"isProtected"`
	// Whether the cluster is a control plane
	IsControlPlane bool `json:"isControlPlane"`
	// Cluster creation time(RFC3339Short), e.g. "2025-07-08T10:31:46"
	CreationTime string `json:"creationTime"`
}

type GetClusterResponse struct {
	ClusterResponseItem
	// Cluster description
	Description string `json:"description"`
	// The endpoint of cluster control plane. e.g. "10.0.0.1:443"
	Endpoint string `json:"endpoint"`
	// The secret ID for node ssh specified by the user
	SSHSecretId string `json:"sshSecretId"`
	// The secret ID for pulling image specified by the user
	ImageSecretId string `json:"imageSecretId"`
	// The nodes of control plane
	Nodes []string `json:"nodes"`
	// KubeSpray image name used for installation. e.g. "docker.io/your-group/kubespray:20200530"
	KubeSprayImage *string `json:"kubeSprayImage,omitempty"`
	// Subnet configuration, e.g. "10.0.0.0/16"
	KubePodsSubnet *string `json:"kubePodsSubnet,omitempty"`
	// Service Address configuration, e.g. "10.254.0.0/16"
	KubeServiceAddress *string `json:"kubeServiceAddress,omitempty"`
	// Network plugin, default flannel
	KubeNetworkPlugin *string `json:"kubeNetworkPlugin,omitempty"`
	// Kubernetes version, e.g. "1.32.5"
	KubeVersion *string `json:"kubernetesVersion,omitempty"`
	// Some settings for Kubernetes
	KubeApiServerArgs map[string]string `json:"kubeApiServerArgs,omitempty"`
	// User-defined labels
	Labels map[string]string `json:"labels,omitempty"`
}

type ProcessNodesRequest struct {
	// List of node IDs to operate on.
	NodeIds []string `json:"nodeIds"`
	// Action type: add/remove
	Action string `json:"action"`
	// Force remove nodes
	Force bool `json:"force,omitempty"`
}

type ProcessNodesResponse struct {
	// Total number of nodes to be processed
	TotalCount int `json:"totalCount"`
	// Number of nodes processed successfully
	SuccessCount int `json:"successCount"`
}

type GetClusterPodLogResponse struct {
	// Cluster ID
	ClusterId string `json:"clusterId"`
	// Pod ID used to create the cluster.
	PodId string `json:"podId"`
	// An array of log lines, returned in the same order as they appear in the original logs
	Logs []string `json:"logs"`
}

type PatchClusterRequest struct {
	// Whether Cluster is under protection, empty means do nothing
	IsProtected *bool `json:"isProtected,omitempty"`
	// Whether Cluster is a control plane, empty means do nothing
	IsControlPlane *bool `json:"isControlPlane,omitempty"`
	// Imported cluster policy toggles. Nil means do not change the value.
	AllowClusterResourceMutation *bool `json:"allowClusterResourceMutation,omitempty"`
	ManageAddons                 *bool `json:"manageAddons,omitempty"`
	// User-defined labels. Keys cannot start with "primus-safe."
	Labels *map[string]string `json:"labels,omitempty"`
}
