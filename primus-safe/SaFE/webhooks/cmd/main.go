// Modified by Hygon Information Technology Co., Ltd., 2026.

/*
 * Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
 * See LICENSE for license information.
 */

package main

import (
	"fmt"

	webhooks "github.com/HYGON-AI-DAS/SAFE/webhooks/pkg"
)

func main() {
	s, err := webhooks.NewServer()
	if err != nil {
		fmt.Println("failed to new server ")
		return
	}
	s.Start()
}
