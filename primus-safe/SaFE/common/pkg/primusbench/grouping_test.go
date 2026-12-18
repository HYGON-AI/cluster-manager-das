/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package primusbench

import (
	"strings"
	"testing"
)

func TestBuildPlanAutomaticGroupsFinalUsableNodes(t *testing.T) {
	plan, err := BuildPlan("4", GroupModeAuto, [][]string{{"stale"}},
		[]string{"n10", "n02", "n08", "n01", "n07", "n09", "n03", "n04", "n05", "n06"},
		[]string{"n10", "n02", "n08", "n01", "n07", "n09", "n03", "n04", "n05", "n06"}, 8)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	if got, want := len(plan.Groups), 2; got != want {
		t.Fatalf("group count = %d, want %d", got, want)
	}
	assertStrings(t, plan.Groups[0].Nodes, []string{"n01", "n02", "n03", "n04"})
	assertStrings(t, plan.Groups[1].Nodes, []string{"n05", "n06", "n07", "n08"})
	assertStrings(t, plan.SkippedNodes, []string{"n09", "n10"})
	if plan.Groups[0].WorldSize != 32 || plan.Groups[0].NodeCount != 4 {
		t.Fatalf("unexpected first group sizing: %#v", plan.Groups[0])
	}
}

func TestBuildPlanDefaultsToAll(t *testing.T) {
	plan, err := BuildPlan("", "", nil, []string{"n2", "n1"}, []string{"n2", "n1"}, 8)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	if plan.NodesPerGroup != DefaultNodesPerGroup || plan.Mode != GroupModeAuto {
		t.Fatalf("unexpected defaults: %#v", plan)
	}
	assertStrings(t, plan.Groups[0].Nodes, []string{"n1", "n2"})
	if plan.Groups[0].WorldSize != 16 {
		t.Fatalf("world size = %d, want 16", plan.Groups[0].WorldSize)
	}
}

func TestBuildPlanManualKeepsGroupOrderAndSortsMembers(t *testing.T) {
	plan, err := BuildPlan("2", GroupModeManual,
		[][]string{{"n4", "n2"}, {"n3", "n1"}},
		[]string{"n1", "n2", "n3", "n4", "n5"},
		[]string{"n1", "n2", "n3", "n4", "n5"}, 8)
	if err != nil {
		t.Fatalf("BuildPlan returned error: %v", err)
	}
	assertStrings(t, plan.Groups[0].Nodes, []string{"n2", "n4"})
	assertStrings(t, plan.Groups[1].Nodes, []string{"n1", "n3"})
	assertStrings(t, plan.SkippedNodes, []string{"n5"})
}

func TestBuildPlanManualReportsAllFilteredMembers(t *testing.T) {
	_, err := BuildPlan("2", GroupModeManual,
		[][]string{{"n1", "n2"}, {"n3", "n4"}},
		[]string{"n1", "n2", "n3", "n4"}, []string{"n1", "n3"}, 8)
	if err == nil || !strings.Contains(err.Error(), "n2, n4") {
		t.Fatalf("expected unavailable node error naming n2 and n4, got %v", err)
	}
}

func TestBuildPlanRejectsInvalidShapes(t *testing.T) {
	tests := []struct {
		name   string
		size   string
		mode   string
		groups [][]string
		want   string
	}{
		{name: "invalid size", size: "3", want: "nodesPerGroup"},
		{name: "manual all", size: "all", mode: GroupModeManual, groups: [][]string{{"n1"}}, want: "manual node groups require"},
		{name: "wrong manual size", size: "2", mode: GroupModeManual, groups: [][]string{{"n1"}}, want: "exactly 2"},
		{name: "duplicate across groups", size: "1", mode: GroupModeManual, groups: [][]string{{"n1"}, {"n1"}}, want: "more than one"},
		{name: "unselected", size: "1", mode: GroupModeManual, groups: [][]string{{"n2"}}, want: "not selected"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := BuildPlan(test.size, test.mode, test.groups, []string{"n1"}, []string{"n1"}, 8)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error containing %q, got %v", test.want, err)
			}
		})
	}
}

func TestBuildPlanRejectsNoCompleteAutomaticGroup(t *testing.T) {
	if _, err := BuildPlan("4", GroupModeAuto, nil, []string{"n1", "n2", "n3"}, []string{"n1", "n2", "n3"}, 8); err == nil {
		t.Fatal("expected no-complete-group error")
	}
}

func assertStrings(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
