// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package main

import (
	"fmt"
	"os"

	"github.com/HYGON-AI-DAS/SAFE/node-agent/pkg/daemon"
)

var (
	version      = "dev"
	sourceDigest = "unknown"
	buildDigest  = "unknown"
)

const stateCompatibility = "utf8-wal-v1"

func versionOutput() string {
	return fmt.Sprintf("version=%s sourceDigest=%s buildDigest=%s stateCompatibility=%s",
		version, sourceDigest, buildDigest, stateCompatibility)
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(versionOutput())
		return
	}
	daemon.SetBuildIdentity(version, sourceDigest, buildDigest)
	d, err := daemon.NewDaemon()
	if err == nil {
		err = d.Start()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "node-agent:", err)
		os.Exit(1)
	}
}
