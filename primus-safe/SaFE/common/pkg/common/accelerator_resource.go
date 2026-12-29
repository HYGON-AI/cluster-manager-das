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
	// LegacyGpu is the resource advertised by the legacy GPU device plugin.
	LegacyGpu = v1.LegacyGpuResourceName
)
