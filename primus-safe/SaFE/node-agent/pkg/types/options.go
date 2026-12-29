// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package types

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Options struct {
	NodeName          string
	ConfigMapPath     string
	ScriptPath        string
	LogfilePath       string
	LogFileSize       int // unit: MB
	StatePath         string
	ExecutionLogPath  string
	FaultPolicyPath   string
	HealthAddress     string
	WebhookConfigFile string

	DeploymentMode       string
	ExpectedClusterUID   string
	ExpectedLockToken    string
	ExpectedAnchorName   string
	ExpectedAnchorUID    string
	ExpectedPolicyDigest string
}

// Init parses flags and validates the immutable deployment identity. The mode
// intentionally has no default: accidentally starting standalone semantics in
// an integrated install would permit a second taint writer.
func (opt *Options) Init() error {
	if opt == nil {
		return fmt.Errorf("the options is not initialized")
	}
	flag.StringVar(&opt.NodeName, "node_name", "", "Kubernetes Node name")
	flag.StringVar(&opt.ConfigMapPath, "configmap_path", "", "projected configuration directory")
	flag.StringVar(&opt.ScriptPath, "script_path", "", "monitor scripts directory")
	flag.StringVar(&opt.LogfilePath, "log_file_path", "", "process log file (empty writes to stderr)")
	flag.IntVar(&opt.LogFileSize, "log_file_size", 10, "process log rotation size in MiB")
	flag.StringVar(&opt.StatePath, "state_path", "/var/lib/primus-node-agent", "persistent state directory")
	flag.StringVar(&opt.ExecutionLogPath, "execution_log_path", "", "execution error JSONL path")
	flag.StringVar(&opt.FaultPolicyPath, "fault_policy_path", "", "fault policy file")
	flag.StringVar(&opt.HealthAddress, "health_addr", ":18080", "health and metrics listen address")
	flag.StringVar(&opt.WebhookConfigFile, "webhook_config_file", "", "optional standalone webhook env file")
	flag.Parse()

	opt.DeploymentMode = strings.TrimSpace(os.Getenv("DEPLOYMENT_MODE"))
	opt.ExpectedClusterUID = strings.TrimSpace(os.Getenv("EXPECTED_CLUSTER_UID"))
	opt.ExpectedLockToken = strings.TrimSpace(os.Getenv("EXPECTED_LOCK_TOKEN"))
	opt.ExpectedAnchorName = strings.TrimSpace(firstEnv("EXPECTED_ANCHOR_NODE_NAME", "EXPECTED_ANCHOR_NAME"))
	opt.ExpectedAnchorUID = strings.TrimSpace(os.Getenv("EXPECTED_ANCHOR_NODE_UID"))
	opt.ExpectedPolicyDigest = strings.TrimSpace(os.Getenv("EXPECTED_SCRIPT_POLICY_DIGEST"))
	if opt.WebhookConfigFile == "" {
		opt.WebhookConfigFile = strings.TrimSpace(os.Getenv("WEBHOOK_CONFIG_FILE"))
	}

	if opt.NodeName == "" {
		return fmt.Errorf("-node_name is not found")
	}
	if opt.ConfigMapPath == "" {
		return fmt.Errorf("-configmap_path is not found")
	}
	if opt.ScriptPath == "" {
		return fmt.Errorf("-script_path is not found")
	}
	if opt.DeploymentMode != DeploymentModeStandalone && opt.DeploymentMode != DeploymentModeIntegrated {
		return fmt.Errorf("DEPLOYMENT_MODE must be explicitly set to standalone or integrated")
	}
	for name, value := range map[string]string{
		"EXPECTED_CLUSTER_UID":          opt.ExpectedClusterUID,
		"EXPECTED_LOCK_TOKEN":           opt.ExpectedLockToken,
		"EXPECTED_ANCHOR_NODE_NAME":     opt.ExpectedAnchorName,
		"EXPECTED_ANCHOR_NODE_UID":      opt.ExpectedAnchorUID,
		"EXPECTED_SCRIPT_POLICY_DIGEST": opt.ExpectedPolicyDigest,
	} {
		if value == "" {
			return fmt.Errorf("%s is required", name)
		}
	}
	if opt.StatePath == "" || !filepath.IsAbs(opt.StatePath) {
		return fmt.Errorf("-state_path must be an absolute path")
	}
	if opt.LogFileSize <= 0 || opt.LogFileSize > 1024 {
		return fmt.Errorf("-log_file_size must be between 1 and 1024 MiB")
	}
	if opt.LogfilePath != "" && !filepath.IsAbs(opt.LogfilePath) {
		return fmt.Errorf("-log_file_path must be absolute when set")
	}
	if opt.ExecutionLogPath == "" {
		opt.ExecutionLogPath = filepath.Join(opt.StatePath, "execution-errors.jsonl")
	}
	if opt.LogfilePath != "" {
		if err := validateReadableLogPath(opt.StatePath, opt.LogfilePath, "node-agent.log", "-log_file_path"); err != nil {
			return err
		}
	}
	if err := validateReadableLogPath(opt.StatePath, opt.ExecutionLogPath, "execution-errors.jsonl", "-execution_log_path"); err != nil {
		return err
	}
	if opt.FaultPolicyPath == "" {
		opt.FaultPolicyPath = filepath.Join(opt.ConfigMapPath, FaultPolicy)
	}
	if opt.DeploymentMode == DeploymentModeIntegrated && opt.WebhookConfigFile != "" {
		return fmt.Errorf("webhook configuration is forbidden in integrated mode")
	}
	return nil
}

// validateReadableLogPath prevents the public-read permission migration from
// ever being redirected to an arbitrary file. Only the two fixed log names
// directly below the Node Agent's own state directory may become 0644.
func validateReadableLogPath(statePath, logPath, expectedBase, optionName string) error {
	statePath = filepath.Clean(statePath)
	logPath = filepath.Clean(logPath)
	if !filepath.IsAbs(logPath) || filepath.Dir(logPath) != statePath || filepath.Base(logPath) != expectedBase {
		return fmt.Errorf("%s must be %s directly below -state_path", optionName, expectedBase)
	}
	return nil
}

func firstEnv(names ...string) string {
	for _, name := range names {
		if value := os.Getenv(name); value != "" {
			return value
		}
	}
	return ""
}
