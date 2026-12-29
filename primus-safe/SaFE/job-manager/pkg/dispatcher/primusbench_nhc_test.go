/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package dispatcher

import (
	"strings"
	"testing"
)

func TestPrimusBenchNHCWrapperContract(t *testing.T) {
	required := []string{
		`"/usr/bin/timeout", "--signal=TERM", "--kill-after=120s", "300s"`,
		`"/usr/bin/env", "-i"`,
		`"--mount=/host/proc/1/ns/mnt"`,
		`"--root=/host/proc/1/root"`,
		`"--wd=/host/proc/1/root"`,
		`"/usr/local/bin/run_nhc",`,
		`LIMIT = 8388608`,
		`fcntl.LOCK_EX | fcntl.LOCK_NB`,
	}
	for _, value := range required {
		if !strings.Contains(primusBenchNHCWrapper, value) {
			t.Fatalf("fixed wrapper lacks %q", value)
		}
	}
	for _, forbidden := range []string{"--k8s", "--alarm", "--offline", "--force", "--toredis", "--pid=/host/proc/1/ns/pid"} {
		if strings.Contains(primusBenchNHCWrapper, forbidden) {
			t.Fatalf("fixed wrapper contains forbidden NHC flag %q", forbidden)
		}
	}
	if strings.Contains(primusBenchNHCWrapper, `"--wd=/",`) {
		t.Fatal("working directory must be opened from the host root before chroot")
	}
	if strings.Count(primusBenchNHCWrapper, `"/usr/local/bin/run_nhc",`) != 1 {
		t.Fatal("host run_nhc argv must occur exactly once and have zero arguments")
	}
}

func TestConfiguredPrimusBenchNHCRejectsIncompleteRelease(t *testing.T) {
	t.Setenv(primusBenchNHCInitImageEnv, "primus-safe/node-agent:test")
	t.Setenv(primusBenchNHCImageEnv, "primusbench:test")
	t.Setenv(primusBenchNHCHostSHAEnv, strings.Repeat("a", 64))
	t.Setenv(primusBenchNHCCapabilityEnv, "images-1234")
	config, err := configuredPrimusBenchNHC()
	if err != nil {
		t.Fatal(err)
	}
	if config.hostSHA256 != strings.Repeat("a", 64) || config.capabilityValue != "images-1234" {
		t.Fatal("trusted release configuration was not preserved")
	}
	t.Setenv(primusBenchNHCHostSHAEnv, "not-a-sha")
	if _, err = configuredPrimusBenchNHC(); err == nil {
		t.Fatal("invalid host executable checksum was accepted")
	}
	t.Setenv(primusBenchNHCHostSHAEnv, strings.Repeat("0", 64))
	if _, err = configuredPrimusBenchNHC(); err == nil {
		t.Fatal("all-zero placeholder checksum was accepted")
	}
}

func TestPrimusBenchNetworkEnvIsPinned(t *testing.T) {
	envs := []interface{}{
		map[string]interface{}{"name": "NCCL_SOCKET_IFNAME", "value": "eno0"},
		map[string]interface{}{"name": "GLOO_SOCKET_IFNAME", "value": "eno0"},
	}
	for _, setting := range []struct{ name, value string }{
		{name: "NCCL_SOCKET_IFNAME", value: primusBenchSocketIfname},
		{name: "GLOO_SOCKET_IFNAME", value: primusBenchGLOOSocketIfname},
		{name: "NCCL_IB_HCA", value: primusBenchIBHCA},
		{name: "IP_INTERFACE", value: primusBenchSocketIfname},
	} {
		var err error
		envs, err = upsertPrimusBenchEnv(envs, setting.name, setting.value)
		if err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]string{}
	for _, raw := range envs {
		env := raw.(map[string]interface{})
		seen[env["name"].(string)] = env["value"].(string)
	}
	if seen["NCCL_SOCKET_IFNAME"] != "eth0" || seen["GLOO_SOCKET_IFNAME"] != "eth0" ||
		seen["IP_INTERFACE"] != "eth0" || seen["NCCL_IB_HCA"] != "shca_0,shca_1,shca_2,shca_3" {
		t.Fatalf("unexpected PrimusBench network env: %#v", seen)
	}
}

func TestPrimusBenchSuiteSelected(t *testing.T) {
	if !primusBenchSuiteSelected("compute,health,network", "health") {
		t.Fatal("health suite was not detected")
	}
	if !primusBenchSuiteSelected("full", "health") {
		t.Fatal("legacy full suite was not detected")
	}
	if primusBenchSuiteSelected("compute,network", "health") {
		t.Fatal("non-health suite activated NHC")
	}
}
