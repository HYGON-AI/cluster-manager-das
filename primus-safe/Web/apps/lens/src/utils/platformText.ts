// SPDX-License-Identifier: Apache-2.0

// Copyright (C) 2026 Hygon Information Technology Co., Ltd.

/** Display-only selection. Resource keys, URLs and provider identities are unchanged. */
export function platformText(legacy: string, hcu: string): string {
  return import.meta.env.VITE_PRIMUS_SAFE_PLATFORM === 'legacy' ? legacy : hcu
}
