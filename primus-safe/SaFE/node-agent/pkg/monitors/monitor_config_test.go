// Modified by Hygon Information Technology Co., Ltd., 2026.

// Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.

package monitors

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCanonicalBundleLoadsAllScripts(t *testing.T) {
	configDir := filepath.Clean(filepath.Join("..", "..", "config"))
	scriptDir := filepath.Clean("scripts")
	bundle, err := LoadBundle(configDir, filepath.Join(configDir, "fault-policy.yaml"), scriptDir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Monitors) != ExpectedMonitorCount || len(bundle.Policies) != ExpectedMonitorCount {
		t.Fatalf("unexpected bundle size %d/%d", len(bundle.Monitors), len(bundle.Policies))
	}
	if bundle.ScriptPolicyDigest == "" || bundle.Revision == "" {
		t.Fatal("bundle identity missing")
	}
	if bundle.ScriptPolicyDigest != "sha256:4356fcd8cf67dc77ff33bbdc9b49b6d342db15e2e96d9ab7236fb0fcade65dba" ||
		bundle.Revision != "sha256:071243954add0ea05f934ec01620198d7f306eae589686441a87749a83158449" {
		t.Fatalf("canonical digest drift: %s %s", bundle.ScriptPolicyDigest, bundle.Revision)
	}
}

func TestNHCDeploymentInterval(t *testing.T) {
	for _, tc := range []struct {
		name, id, value, want string
		invalid               bool
	}{
		{"default", "211", "", "@every 1200s", false},
		{"custom", "211", "45", "@every 45m", false},
		{"other monitor", "001", "45", "@every 1200s", false},
		{"zero", "211", "0", "", true},
		{"fraction", "211", "1.5", "", true},
		{"overflow", "211", "153722868", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := monitorSchedule(MonitorConfig{ID: tc.id, Cronjob: "@every 1200s"}, tc.value)
			if got != tc.want || (err != nil) != tc.invalid {
				t.Fatalf("schedule=%q error=%v, want schedule=%q invalid=%t", got, err, tc.want, tc.invalid)
			}
		})
	}
}

func TestBundleRejectsForgedContentAndValidatesFlatIntegratedPolicy(t *testing.T) {
	moduleConfig := filepath.Clean(filepath.Join("..", "..", "config"))
	policyData, err := os.ReadFile(filepath.Join(moduleConfig, "fault-policy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Policies           map[string]json.RawMessage `json:"policies"`
		ScriptPolicyDigest string                     `json:"scriptPolicyDigest"`
	}
	if err := json.Unmarshal(policyData, &document); err != nil {
		t.Fatal(err)
	}
	flat := filepath.Join(t.TempDir(), "live")
	if err := os.MkdirAll(flat, 0700); err != nil {
		t.Fatal(err)
	}
	for name, raw := range document.Policies {
		if err := os.WriteFile(filepath.Join(flat, name), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(flat, "NotReady"), []byte(`{"id":"NotReady","action":"taint","toggle":"on"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ValidateIntegratedPolicyDirectory(flat, document.ScriptPolicyDigest); err != nil {
		t.Fatalf("valid flat policy rejected: %v", err)
	}

	tampered := filepath.Join(t.TempDir(), "config")
	if err := os.MkdirAll(tampered, 0700); err != nil {
		t.Fatal(err)
	}
	monitorData, _ := os.ReadFile(filepath.Join(moduleConfig, "monitors.yaml"))
	if err := os.WriteFile(filepath.Join(tampered, "monitors.yaml"), monitorData, 0600); err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(policyData, []byte(`"action": "taint"`), []byte(`"action": ""`), 1)
	if err := os.WriteFile(filepath.Join(tampered, "fault-policy.yaml"), changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBundle(tampered, filepath.Join(tampered, "fault-policy.yaml"), "scripts", ""); err == nil {
		t.Fatal("tampered policy content was accepted with stale embedded digest")
	}
}

func TestStrictConfigRejectsUnknownAndDuplicateKeys(t *testing.T) {
	for _, data := range []string{
		`{"schemaVersion":"v","schemaVersion":"again","revision":"r","scriptPolicyDigest":"d","monitors":{}}`,
		`{"schemaVersion":"v","revision":"r","scriptPolicyDigest":"d","unknown":true,"monitors":{}}`,
	} {
		var document monitorDocument
		if err := strictUnmarshal([]byte(data), &document); err == nil {
			t.Fatalf("unsafe JSON accepted: %s", data)
		}
	}
}

func TestBundleRejectsExplicitInvalidDefaultsAndMissingSensitivity(t *testing.T) {
	configDir := filepath.Clean(filepath.Join("..", "..", "config"))
	monitorData, err := os.ReadFile(filepath.Join(configDir, "monitors.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	policyData, err := os.ReadFile(filepath.Join(configDir, "fault-policy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for name, changed := range map[string][]byte{
		"explicit-zero-timeout": bytes.Replace(monitorData, []byte(`"timeoutSecond": 165`), []byte(`"timeoutSecond": 0`), 1),
		"missing-sensitivity":   bytes.Replace(monitorData, []byte(`"argumentSensitivity": [],`), nil, 1),
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "config")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "monitors.yaml"), changed, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "fault-policy.yaml"), policyData, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadBundle(dir, filepath.Join(dir, "fault-policy.yaml"), "scripts", ""); err == nil {
				t.Fatal("invalid explicit config was silently defaulted/accepted")
			}
		})
	}
}

func TestHotChangeRejectsChipMutation(t *testing.T) {
	oldBundle := &Bundle{
		Monitors: map[string]MonitorConfig{"gpu_check": {ID: "001", Script: "gpu_hy_smi_001.sh", Chip: "hcu", Toggle: "on"}},
		Policies: map[string]Policy{"gpu_check": {ID: "001", Toggle: "on"}},
	}
	newBundle := &Bundle{
		Monitors: map[string]MonitorConfig{"gpu_check": {ID: "001", Script: "gpu_hy_smi_001.sh", Chip: "amd", Toggle: "on"}},
		Policies: map[string]Policy{"gpu_check": {ID: "001", Toggle: "on"}},
	}
	if err := validateHotChange(oldBundle, newBundle); err == nil {
		t.Fatal("hot chip mutation was accepted")
	}
}
