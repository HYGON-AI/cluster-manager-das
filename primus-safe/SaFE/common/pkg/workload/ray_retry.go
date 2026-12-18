// Copyright (C) 2026 Hygon Information Technology Co., Ltd.
// See LICENSE for license information.

package workload

import (
	"encoding/json"
	"fmt"

	v1 "github.com/HYGON-AI-DAS/SAFE/apis/pkg/apis/hygon/v1"
)

const RayRetryAnnotation = "primus-safe.hygon.com/ray-retry-budget"

// Each dispatch owns one immutable native allocation. Native failures reserve
// the retry KubeRay selected, capped at that allocation: the last, terminal
// failure does not count as another restart. Reservations never decrease.
// A deletion finalizer settles the last counter before another UID is allowed.
type RayRetryAttempt struct {
	Dispatch      int    `json:"dispatch"`
	UID           string `json:"uid,omitempty"`
	NativeLimit   int    `json:"nativeLimit"`
	NativeRetries int    `json:"nativeRetries"`
	Fallback      bool   `json:"fallback,omitempty"`
	Closed        bool   `json:"closed,omitempty"`
}
type RayRetryBudget struct {
	Version  int               `json:"version"`
	Limit    int               `json:"limit"`
	Attempts []RayRetryAttempt `json:"attempts"`
}

func (s *RayRetryBudget) Used() (native, fallback int) {
	for i, a := range s.Attempts {
		native += a.NativeRetries
		if i > 0 {
			fallback++
		}
	}
	return
}
func (s *RayRetryBudget) Remaining() int {
	n, f := s.Used()
	return max(0, s.Limit-n-f)
}
func ReadRayRetryBudget(w *v1.Workload) (*RayRetryBudget, error) {
	raw := w.Annotations[RayRetryAnnotation]
	if raw == "" {
		return nil, nil
	}
	var s RayRetryBudget
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return nil, fmt.Errorf("invalid Ray retry ledger: %w", err)
	}
	if s.Version != 1 || s.Limit < 0 || len(s.Attempts) == 0 {
		return nil, fmt.Errorf("invalid Ray retry ledger header")
	}
	for i, a := range s.Attempts {
		if a.Dispatch != i+1 || a.NativeLimit < 0 || a.NativeRetries < 0 || a.NativeRetries > a.NativeLimit {
			return nil, fmt.Errorf("invalid Ray retry attempt %d", i+1)
		}
		if i > 0 && (!s.Attempts[i-1].Closed || !s.Attempts[i-1].Fallback) {
			return nil, fmt.Errorf("unsettled Ray retry history")
		}
	}
	return &s, nil
}
