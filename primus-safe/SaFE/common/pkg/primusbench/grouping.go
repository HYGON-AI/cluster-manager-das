/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package primusbench

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	GroupPlanSchemaVersion = "primusbench.groups/v1"
	DefaultNodesPerGroup   = "all"
	MaxGroups              = 256
	MaxPlanBytes           = 32 * 1024

	EnvGroupPlan      = "PRIMUSBENCH_NODE_GROUP_PLAN"
	EnvNodesPerGroup  = "PRIMUSBENCH_NODES_PER_GROUP"
	EnvNodeGroupMode  = "PRIMUSBENCH_NODE_GROUP_MODE"
	EnvNodeGroups     = "PRIMUSBENCH_NODE_GROUPS"
	EnvSkippedNodes   = "PRIMUSBENCH_SKIPPED_NODES"
	EnvRequestedNodes = "PRIMUSBENCH_REQUESTED_NODES"
)

const (
	GroupModeAuto   = "auto"
	GroupModeManual = "manual"
)

// Group describes one independent model execution. Nodes are always sorted.
type Group struct {
	ID        string   `json:"id"`
	Nodes     []string `json:"nodes"`
	NodeCount int      `json:"nodeCount"`
	WorldSize int      `json:"worldSize"`
}

// Plan is persisted in the parent OpsJob environment and consumed by the
// preflight controller. The schema is private orchestration metadata; the
// public benchmark report uses primusbench.result/v2.
type Plan struct {
	SchemaVersion string   `json:"schemaVersion"`
	NodesPerGroup string   `json:"nodesPerGroup"`
	Mode          string   `json:"mode"`
	Groups        []Group  `json:"groups"`
	SkippedNodes  []string `json:"skippedNodes,omitempty"`
}

// BuildPlan validates and normalizes a model grouping request against the
// final usable node set. Automatic grouping is recomputed after filtering;
// manual grouping fails atomically when a listed node is no longer usable.
func BuildPlan(nodesPerGroup, mode string, requestedGroups [][]string, selected, usable []string, devicesPerNode int) (Plan, error) {
	selected, err := normalizeUniqueNodes(selected, "selected")
	if err != nil {
		return Plan{}, err
	}
	usable, err = normalizeUniqueNodes(usable, "usable")
	if err != nil {
		return Plan{}, err
	}
	if len(usable) == 0 {
		return Plan{}, fmt.Errorf("no usable nodes remain for model grouping")
	}
	if devicesPerNode <= 0 {
		return Plan{}, fmt.Errorf("devices per node must be a positive integer")
	}

	size, normalizedSize, err := normalizeSize(nodesPerGroup)
	if err != nil {
		return Plan{}, err
	}
	mode, err = normalizeMode(mode, normalizedSize, requestedGroups)
	if err != nil {
		return Plan{}, err
	}

	selectedSet := make(map[string]struct{}, len(selected))
	for _, node := range selected {
		selectedSet[node] = struct{}{}
	}
	usableSet := make(map[string]struct{}, len(usable))
	for _, node := range usable {
		if _, selectedNode := selectedSet[node]; !selectedNode {
			return Plan{}, fmt.Errorf("usable node %s was not selected", node)
		}
		usableSet[node] = struct{}{}
	}

	plan := Plan{
		SchemaVersion: GroupPlanSchemaVersion,
		NodesPerGroup: normalizedSize,
		Mode:          mode,
	}
	if mode == GroupModeManual {
		return buildManualPlan(plan, requestedGroups, size, selectedSet, usableSet, usable, devicesPerNode)
	}
	return buildAutomaticPlan(plan, usable, size, devicesPerNode)
}

func buildAutomaticPlan(plan Plan, usable []string, size, devicesPerNode int) (Plan, error) {
	sort.Strings(usable)
	if plan.NodesPerGroup == DefaultNodesPerGroup {
		plan.Groups = append(plan.Groups, newGroup(1, usable, devicesPerNode))
		return plan, nil
	}

	groupNumber := 1
	for start := 0; start+size <= len(usable); start += size {
		if groupNumber > MaxGroups {
			return Plan{}, fmt.Errorf("too many node groups; maximum is %d", MaxGroups)
		}
		plan.Groups = append(plan.Groups, newGroup(groupNumber, usable[start:start+size], devicesPerNode))
		groupNumber++
	}
	if len(plan.Groups) == 0 {
		return Plan{}, fmt.Errorf("at least %d usable nodes are required for nodesPerGroup=%s", size, plan.NodesPerGroup)
	}
	assigned := (len(usable) / size) * size
	plan.SkippedNodes = append(plan.SkippedNodes, usable[assigned:]...)
	return plan, nil
}

func buildManualPlan(plan Plan, requestedGroups [][]string, size int, selectedSet, usableSet map[string]struct{}, usable []string, devicesPerNode int) (Plan, error) {
	if len(requestedGroups) == 0 {
		return Plan{}, fmt.Errorf("at least one complete manual node group is required")
	}
	if len(requestedGroups) > MaxGroups {
		return Plan{}, fmt.Errorf("too many node groups; maximum is %d", MaxGroups)
	}

	seen := make(map[string]struct{})
	missing := make(map[string]struct{})
	for index, rawGroup := range requestedGroups {
		if len(rawGroup) != size {
			return Plan{}, fmt.Errorf("group %d must contain exactly %d nodes", index+1, size)
		}
		trimmedGroup := make([]string, 0, len(rawGroup))
		for _, rawNode := range rawGroup {
			trimmedGroup = append(trimmedGroup, strings.TrimSpace(rawNode))
		}
		nodes, err := normalizeUniqueNodes(trimmedGroup, fmt.Sprintf("group %d", index+1))
		if err != nil {
			return Plan{}, err
		}
		for _, node := range nodes {
			if _, selectedNode := selectedSet[node]; !selectedNode {
				return Plan{}, fmt.Errorf("group %d node %s is not selected", index+1, node)
			}
			if _, duplicate := seen[node]; duplicate {
				return Plan{}, fmt.Errorf("node %s appears in more than one manual group", node)
			}
			seen[node] = struct{}{}
			if _, available := usableSet[node]; !available {
				missing[node] = struct{}{}
			}
		}
		sort.Strings(nodes)
		plan.Groups = append(plan.Groups, newGroup(index+1, nodes, devicesPerNode))
	}
	if len(missing) > 0 {
		missingNodes := mapKeys(missing)
		return Plan{}, fmt.Errorf("manual node groups contain unavailable nodes: %s", strings.Join(missingNodes, ", "))
	}

	for _, node := range usable {
		if _, assigned := seen[node]; !assigned {
			plan.SkippedNodes = append(plan.SkippedNodes, node)
		}
	}
	sort.Strings(plan.SkippedNodes)
	return plan, nil
}

func normalizeSize(raw string) (int, string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" || raw == DefaultNodesPerGroup {
		return 0, DefaultNodesPerGroup, nil
	}
	size, err := strconv.Atoi(raw)
	if err != nil || (size != 1 && size != 2 && size != 4) {
		return 0, "", fmt.Errorf("nodesPerGroup must be one of 1, 2, 4, or all")
	}
	return size, strconv.Itoa(size), nil
}

func normalizeMode(raw, nodesPerGroup string, requestedGroups [][]string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		if len(requestedGroups) > 0 {
			mode = GroupModeManual
		} else {
			mode = GroupModeAuto
		}
	}
	if mode != GroupModeAuto && mode != GroupModeManual {
		return "", fmt.Errorf("nodeGroupMode must be auto or manual")
	}
	if mode == GroupModeManual && nodesPerGroup == DefaultNodesPerGroup {
		return "", fmt.Errorf("manual node groups require nodesPerGroup 1, 2, or 4")
	}
	return mode, nil
}

func normalizeUniqueNodes(nodes []string, kind string) ([]string, error) {
	result := make([]string, 0, len(nodes))
	seen := make(map[string]struct{}, len(nodes))
	for _, raw := range nodes {
		node := strings.TrimSpace(raw)
		if node == "" {
			return nil, fmt.Errorf("%s node name cannot be empty", kind)
		}
		if node != raw || strings.IndexFunc(node, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return nil, fmt.Errorf("%s node name must not contain surrounding whitespace or control characters", kind)
		}
		if _, duplicate := seen[node]; duplicate {
			return nil, fmt.Errorf("duplicate %s node: %s", kind, node)
		}
		seen[node] = struct{}{}
		result = append(result, node)
	}
	return result, nil
}

func newGroup(number int, nodes []string, devicesPerNode int) Group {
	groupNodes := append([]string(nil), nodes...)
	return Group{
		ID:        fmt.Sprintf("group-%d", number),
		Nodes:     groupNodes,
		NodeCount: len(groupNodes),
		WorldSize: len(groupNodes) * devicesPerNode,
	}
}

func mapKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

// NodeGroups returns a detached, controller-friendly representation of the
// normalized groups.
func (p Plan) NodeGroups() [][]string {
	groups := make([][]string, 0, len(p.Groups))
	for _, group := range p.Groups {
		groups = append(groups, append([]string(nil), group.Nodes...))
	}
	return groups
}

// MarshalBoundedJSON encodes orchestration metadata while keeping each env
// value bounded well below the Kubernetes object-size limit.
func MarshalBoundedJSON(value interface{}, field string) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	if len(data) > MaxPlanBytes {
		return "", fmt.Errorf("%s exceeds %d bytes", field, MaxPlanBytes)
	}
	return string(data), nil
}

func MarshalPlan(plan Plan) (string, error) {
	return MarshalBoundedJSON(plan, "node grouping plan")
}
