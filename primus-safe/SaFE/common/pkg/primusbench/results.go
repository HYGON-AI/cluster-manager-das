/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package primusbench

import "os"

// ResultsRoot is the shared path visible to the benchmark pod and its controllers.
func ResultsRoot() string {
	if root := os.Getenv("PRIMUSBENCH_RESULT_ROOT"); root != "" {
		return root
	}
	return "/var/lib/primus-safe/primusbench-results"
}
