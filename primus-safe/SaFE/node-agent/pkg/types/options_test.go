// Modified by Hygon Information Technology Co., Ltd., 2026.

// Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.

package types

import (
	"flag"
	"os"
	"path/filepath"
	"testing"
)

func TestOptionsRequireExplicitModeAndFence(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	flag.CommandLine = flag.NewFlagSet("test", flag.ContinueOnError)
	statePath := filepath.Join(t.TempDir(), "state")
	os.Args = []string{"test", "-node_name=n1", "-configmap_path=/config", "-script_path=/scripts", "-state_path=" + statePath}
	t.Setenv("DEPLOYMENT_MODE", "")
	if err := (&Options{}).Init(); err == nil {
		t.Fatal("expected missing deployment mode to fail")
	}

	flag.CommandLine = flag.NewFlagSet("test", flag.ContinueOnError)
	t.Setenv("DEPLOYMENT_MODE", DeploymentModeStandalone)
	t.Setenv("EXPECTED_CLUSTER_UID", "cluster")
	t.Setenv("EXPECTED_LOCK_TOKEN", "token")
	t.Setenv("EXPECTED_ANCHOR_NODE_NAME", "n1")
	t.Setenv("EXPECTED_ANCHOR_NODE_UID", "uid")
	t.Setenv("EXPECTED_SCRIPT_POLICY_DIGEST", "sha256:test")
	options := &Options{}
	if err := options.Init(); err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	if options.ExecutionLogPath != filepath.Join(statePath, "execution-errors.jsonl") {
		t.Fatalf("unexpected execution log path %q", options.ExecutionLogPath)
	}
}

func TestIntegratedRejectsWebhook(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	flag.CommandLine = flag.NewFlagSet("test", flag.ContinueOnError)
	os.Args = []string{"test", "-node_name=n1", "-configmap_path=/config", "-script_path=/scripts", "-state_path=" + filepath.Join(t.TempDir(), "state")}
	t.Setenv("DEPLOYMENT_MODE", DeploymentModeIntegrated)
	t.Setenv("EXPECTED_CLUSTER_UID", "cluster")
	t.Setenv("EXPECTED_LOCK_TOKEN", "token")
	t.Setenv("EXPECTED_ANCHOR_NODE_NAME", "n1")
	t.Setenv("EXPECTED_ANCHOR_NODE_UID", "uid")
	t.Setenv("EXPECTED_SCRIPT_POLICY_DIGEST", "sha256:test")
	t.Setenv("WEBHOOK_CONFIG_FILE", "/secret/webhook.env")
	if err := (&Options{}).Init(); err == nil {
		t.Fatal("integrated mode accepted webhook configuration")
	}
}

func TestIntegratedRequiresOnlyModeLockIdentity(t *testing.T) {
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()
	flag.CommandLine = flag.NewFlagSet("test", flag.ContinueOnError)
	os.Args = []string{"test", "-node_name=n1", "-configmap_path=/config", "-script_path=/scripts", "-state_path=" + filepath.Join(t.TempDir(), "state")}
	t.Setenv("DEPLOYMENT_MODE", DeploymentModeIntegrated)
	t.Setenv("EXPECTED_CLUSTER_UID", "cluster")
	t.Setenv("EXPECTED_LOCK_TOKEN", "token")
	t.Setenv("EXPECTED_ANCHOR_NODE_NAME", "n1")
	t.Setenv("EXPECTED_ANCHOR_NODE_UID", "uid")
	t.Setenv("EXPECTED_SCRIPT_POLICY_DIGEST", "sha256:test")
	if err := (&Options{}).Init(); err != nil {
		t.Fatalf("integrated mode-lock identity rejected: %v", err)
	}
}

func TestReadableLogPathsAreFixedBelowStatePath(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state")
	for _, test := range []struct {
		name string
		path string
		base string
		want bool
	}{
		{name: "process log", path: filepath.Join(statePath, "node-agent.log"), base: "node-agent.log", want: true},
		{name: "execution log", path: filepath.Join(statePath, "execution-errors.jsonl"), base: "execution-errors.jsonl", want: true},
		{name: "wrong parent", path: filepath.Join(filepath.Dir(statePath), "node-agent.log"), base: "node-agent.log"},
		{name: "wrong basename", path: filepath.Join(statePath, "private-key"), base: "node-agent.log"},
		{name: "nested path", path: filepath.Join(statePath, "logs", "node-agent.log"), base: "node-agent.log"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateReadableLogPath(statePath, test.path, test.base, "test-option")
			if (err == nil) != test.want {
				t.Fatalf("validateReadableLogPath(%q) error = %v, want success %v", test.path, err, test.want)
			}
		})
	}
}
