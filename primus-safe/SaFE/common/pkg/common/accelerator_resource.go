// SPDX-License-Identifier: Apache-2.0

/*
 * Copyright (C) 2026 Hygon Information Technology Co., Ltd.
 * See LICENSE for license information.
 */

package common

import v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"

const (
	// HygonHcu is the resource advertised by hcu-device-plugin.
	HygonHcu = v1.HygonHcuResourceName
	// HygonDcu is retained as a source compatibility alias.
	// Deprecated: use HygonHcu.
	HygonDcu = HygonHcu
	// AmdGpu is kept for legacy AMD cluster and manifest compatibility.
	AmdGpu = v1.LegacyAmdGpuResourceName
)
