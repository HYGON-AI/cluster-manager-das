/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package rdma

import (
	"fmt"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
	"github.com/HYGON-AI-DAS/SAFE/common/pkg/common"
	commonconfig "github.com/HYGON-AI-DAS/SAFE/common/pkg/config"
	commonquantity "github.com/HYGON-AI-DAS/SAFE/common/pkg/quantity"
	commonworkload "github.com/HYGON-AI-DAS/SAFE/common/pkg/workload"
)

const (
	CodeNoEligibleCandidateNodes = "NoEligibleCandidateNodes"
	CodeRdmaSnapshotStale        = "RdmaSnapshotStale"
	CodeNoCommonRdmaResources    = "NoCommonRdmaResources"
	CodeInvalidRdmaSelection     = "InvalidRdmaSelection"
)

// DiscoveryError is deliberately machine-readable so admission, REST and Web
// can preserve one error contract.
type DiscoveryError struct {
	Code      string
	Resources []string
	Message   string
}

func (e *DiscoveryError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

type CandidateOptions struct {
	Cluster            string
	Workspace          string
	NodeFlavor         string
	NodesAffinity      string
	SpecifiedNodes     []string
	ExcludedNodes      []string
	CustomerLabels     map[string]string
	TolerateAllTaints  bool
	SnapshotMaxAge     time.Duration
	Now                time.Time
}

type NodeIdentity struct {
	AdminNodeName      string `json:"adminNodeName"`
	AdminNodeUID       string `json:"adminNodeUID"`
	KubernetesNodeName string `json:"kubernetesNodeName"`
	KubernetesNodeUID  string `json:"kubernetesNodeUID"`
}

type Discovery struct {
	Nodes          []NodeIdentity       `json:"nodes"`
	ResourceNames  []string             `json:"resourceNames"`
	MinAllocatable corev1.ResourceList  `json:"minAllocatable"`
	ObservedAt     time.Time            `json:"observedAt"`
}

// CanonicalizeResourceNames validates, de-duplicates and sorts an API
// resource-name list. Duplicate input is rejected rather than silently folded.
func CanonicalizeResourceNames(names []string) ([]string, error) {
	seen := make(map[string]struct{}, len(names))
	result := make([]string, 0, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if !commonconfig.IsRdmaResourceName(name) || len(validation.IsQualifiedName(name)) > 0 {
			return nil, &DiscoveryError{Code: CodeInvalidRdmaSelection,
				Resources: []string{raw}, Message: fmt.Sprintf("invalid RDMA resource name %q", raw)}
		}
		if _, ok := seen[name]; ok {
			return nil, &DiscoveryError{Code: CodeInvalidRdmaSelection,
				Resources: []string{name}, Message: fmt.Sprintf("duplicate RDMA resource name %q", name)}
		}
		seen[name] = struct{}{}
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}

// Discover resolves eligible Admin Nodes and intersects positive matching
// allocatable resources from their resource-manager-owned snapshots.
func Discover(nodes []v1.Node, opts CandidateOptions) (*Discovery, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.SnapshotMaxAge <= 0 {
		opts.SnapshotMaxAge = 15 * time.Minute
	}
	candidates := EligibleCandidates(nodes, opts)
	if len(candidates) == 0 {
		return nil, &DiscoveryError{Code: CodeNoEligibleCandidateNodes,
			Message: "no eligible candidate Nodes match the workload scheduling constraints"}
	}

	result := &Discovery{MinAllocatable: make(corev1.ResourceList)}
	commonNames := make(map[string]resource.Quantity)
	oldest := opts.Now
	for index, node := range candidates {
		snapshot := node.Status.RdmaSnapshot
		expectedCluster := v1.GetClusterId(node)
		expectedKubernetesNode := node.GetK8sNodeName()
		if snapshot == nil || snapshot.SchemaVersion != v1.RdmaSchemaVersionV1 ||
			snapshot.ObservedAt == nil || snapshot.ObservedAt.Time.After(opts.Now.Add(time.Minute)) ||
			opts.Now.Sub(snapshot.ObservedAt.Time) > opts.SnapshotMaxAge ||
			snapshot.Cluster != expectedCluster ||
			snapshot.AdminNodeName != node.Name || snapshot.AdminNodeUID != string(node.UID) ||
			expectedKubernetesNode == "" || snapshot.KubernetesNodeName != expectedKubernetesNode ||
			snapshot.KubernetesNodeUID == "" || snapshot.KubernetesResourceVersion == "" {
			return nil, &DiscoveryError{Code: CodeRdmaSnapshotStale,
				Message: fmt.Sprintf("RDMA resource snapshot for Node %s is missing or stale", node.Name)}
		}
		if snapshot.ObservedAt.Time.Before(oldest) {
			oldest = snapshot.ObservedAt.Time
		}
		positive := make(map[string]resource.Quantity)
		for name, quantity := range snapshot.Allocatable {
			if commonconfig.IsRdmaResourceName(string(name)) && quantity.Sign() > 0 {
				positive[string(name)] = quantity.DeepCopy()
			}
		}
		if index == 0 {
			for name, quantity := range positive {
				commonNames[name] = quantity
			}
		} else {
			for name, minimum := range commonNames {
				quantity, ok := positive[name]
				if !ok {
					delete(commonNames, name)
					continue
				}
				if quantity.Cmp(minimum) < 0 {
					commonNames[name] = quantity
				}
			}
		}
		result.Nodes = append(result.Nodes, NodeIdentity{
			AdminNodeName: node.Name, AdminNodeUID: string(node.UID),
			KubernetesNodeName: snapshot.KubernetesNodeName,
			KubernetesNodeUID: snapshot.KubernetesNodeUID,
		})
	}
	for name, minimum := range commonNames {
		result.ResourceNames = append(result.ResourceNames, name)
		result.MinAllocatable[corev1.ResourceName(name)] = minimum
	}
	sort.Strings(result.ResourceNames)
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].AdminNodeName < result.Nodes[j].AdminNodeName })
	result.ObservedAt = oldest
	return result, nil
}

// EligibleCandidates applies the shared cluster/workspace/flavor/availability
// projection without consulting RDMA freshness. Admission uses it to decide
// whether a workload can fit on one Node before requiring RDMA discovery.
func EligibleCandidates(nodes []v1.Node, opts CandidateOptions) []*v1.Node {
	specified := stringSet(opts.SpecifiedNodes)
	excluded := stringSet(opts.ExcludedNodes)
	candidates := make([]*v1.Node, 0, len(nodes))
	for i := range nodes {
		node := &nodes[i]
		if opts.Cluster != "" && v1.GetClusterId(node) != opts.Cluster {
			continue
		}
		workspace := node.GetSpecWorkspace()
		if workspace == "" {
			workspace = v1.GetWorkspaceId(node)
		}
		if opts.Workspace != "" && workspace != opts.Workspace {
			continue
		}
		if opts.NodeFlavor != "" && v1.GetNodeFlavorId(node) != opts.NodeFlavor &&
			node.GetSpecNodeFlavor() != opts.NodeFlavor {
			continue
		}
		if ok, _ := node.CheckAvailable(opts.TolerateAllTaints); !ok {
			continue
		}
		k8sName := node.GetK8sNodeName()
		if excluded.has(node.Name) || excluded.has(k8sName) {
			continue
		}
		if opts.NodesAffinity == common.NodesAffinityRequired && len(specified) > 0 &&
			!specified.has(node.Name) && !specified.has(k8sName) {
			continue
		}
		if !matchesCustomerLabels(node.Status.RdmaSnapshot, opts.CustomerLabels) {
			continue
		}
		candidates = append(candidates, node)
	}
	return candidates
}

func ValidateSelected(selected []string, discovered *Discovery) ([]string, error) {
	canonical, err := CanonicalizeResourceNames(selected)
	if err != nil {
		return nil, err
	}
	if len(canonical) == 0 {
		return nil, &DiscoveryError{Code: CodeInvalidRdmaSelection, Message: "Selected RDMA mode requires at least one resource name"}
	}
	allowed := stringSet(discovered.ResourceNames)
	var invalid []string
	for _, name := range canonical {
		if !allowed.has(name) {
			invalid = append(invalid, name)
		}
	}
	if len(invalid) > 0 {
		return nil, &DiscoveryError{Code: CodeInvalidRdmaSelection, Resources: invalid,
			Message: fmt.Sprintf("selected RDMA resources are unavailable on every candidate Node: %s", strings.Join(invalid, ", "))}
	}
	return canonical, nil
}

// CanPlaceWorkload verifies that every GPU-bearing Pod can be placed on one
// eligible Node with CPU, memory, HCU and every selected RDMA resource present
// together. It is shared by the scheduler and the final pre-dispatch gate.
func CanPlaceWorkload(workload *v1.Workload, nodes []v1.Node, discovered *Discovery,
	scheduledWorkloads []*v1.Workload) (bool, string, error) {
	if workload == nil || workload.Spec.Rdma == nil || discovered == nil {
		return false, "eligible-node capacity", fmt.Errorf("workload and RDMA discovery are required")
	}
	eligible := make(map[string]struct{}, len(discovered.Nodes))
	for _, identity := range discovered.Nodes {
		eligible[identity.AdminNodeName] = struct{}{}
	}
	type nodeCapacity struct {
		name      string
		remaining corev1.ResourceList
	}
	capacities := make([]nodeCapacity, 0, len(eligible))
	for i := range nodes {
		node := &nodes[i]
		if _, ok := eligible[node.Name]; !ok {
			continue
		}
		remaining := commonquantity.NonNegative(commonquantity.GetAvailableResource(node.Status.Resources))
		if node.Status.RdmaSnapshot != nil {
			for _, resourceName := range workload.Spec.Rdma.ResourceNames {
				if value, ok := node.Status.RdmaSnapshot.Allocatable[corev1.ResourceName(resourceName)]; ok {
					remaining[corev1.ResourceName(resourceName)] = value.DeepCopy()
				}
			}
		}
		capacities = append(capacities, nodeCapacity{name: node.Name, remaining: remaining})
	}
	for _, scheduled := range scheduledWorkloads {
		if scheduled == nil || v1.IsWorkloadPreempted(scheduled) {
			continue
		}
		usage, err := commonworkload.GetResourcesPerNode(scheduled, "")
		if err != nil {
			return false, "", err
		}
		for i := range capacities {
			if used := usage[capacities[i].name]; len(used) > 0 {
				capacities[i].remaining = commonquantity.NonNegative(
					commonquantity.SubResource(capacities[i].remaining, used))
			}
		}
	}
	type podDemand struct {
		role      int
		replica   int
		gpu       resource.Quantity
		resources corev1.ResourceList
	}
	demands := make([]podDemand, 0)
	for role := range workload.Spec.Resources {
		if !workload.Spec.Resources[role].HasGpu() {
			continue
		}
		resources, err := commonworkload.GetPodResourceListForWorkload(workload, role)
		if err != nil {
			return false, "", err
		}
		gpu := resources[corev1.ResourceName(workload.Spec.Resources[role].GPUName)]
		for replica := 0; replica < workload.Spec.Resources[role].Replica; replica++ {
			demands = append(demands, podDemand{
				role: role, replica: replica, gpu: gpu.DeepCopy(), resources: resources.DeepCopy(),
			})
		}
	}
	sort.SliceStable(demands, func(i, j int) bool {
		if demands[i].gpu.Cmp(demands[j].gpu) != 0 {
			return demands[i].gpu.Cmp(demands[j].gpu) > 0
		}
		if demands[i].resources.Cpu().MilliValue() != demands[j].resources.Cpu().MilliValue() {
			return demands[i].resources.Cpu().MilliValue() > demands[j].resources.Cpu().MilliValue()
		}
		return demands[i].role < demands[j].role ||
			(demands[i].role == demands[j].role && demands[i].replica < demands[j].replica)
	})
	sort.Slice(capacities, func(i, j int) bool { return capacities[i].name < capacities[j].name })
	for _, demand := range demands {
		placed := false
		missing := make(map[string]struct{})
		for i := range capacities {
			fits, key := commonquantity.IsSubResource(demand.resources, capacities[i].remaining)
			if !fits {
				missing[key] = struct{}{}
				continue
			}
			capacities[i].remaining = commonquantity.NonNegative(
				commonquantity.SubResource(capacities[i].remaining, demand.resources))
			placed = true
			break
		}
		if !placed {
			keys := make([]string, 0, len(missing))
			for key := range missing {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			if len(keys) > 0 {
				return false, keys[0], nil
			}
			return false, "eligible-node capacity", nil
		}
	}
	return true, "", nil
}

type stringsSet map[string]struct{}

func stringSet(values []string) stringsSet {
	result := make(stringsSet, len(values))
	for _, value := range values {
		for _, part := range strings.Fields(value) {
			result[part] = struct{}{}
		}
	}
	return result
}

func (s stringsSet) has(value string) bool { _, ok := s[value]; return ok }

func matchesCustomerLabels(snapshot *v1.RdmaResourceSnapshot, labels map[string]string) bool {
	for key, value := range labels {
		if key == common.SpecifiedNodes || key == common.ExcludedNodes || key == string(corev1.LabelHostname) {
			continue
		}
		if snapshot == nil || snapshot.Labels[key] != value {
			return false
		}
	}
	return true
}
