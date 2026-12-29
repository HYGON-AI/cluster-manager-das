// SPDX-License-Identifier: Apache-2.0

// Copyright (C) 2026 Hygon Information Technology Co., Ltd.

import { ref, watch } from 'vue'
import { messages, type MessageKey } from './messages'

export type SafeLocale = 'zh-CN' | 'en-US'
export type MessageParams = Record<string, string | number>

const STORAGE_KEY = 'primus-safe-locale'

function readSavedLocale(): SafeLocale {
  try {
    return window.localStorage.getItem(STORAGE_KEY) === 'en-US' ? 'en-US' : 'zh-CN'
  } catch {
    return 'zh-CN'
  }
}

export const safeLocale = ref<SafeLocale>(readSavedLocale())

const sourceMessages = new Map<string, (typeof messages)[MessageKey]>()
for (const message of Object.values(messages)) {
  sourceMessages.set(message.en, message)
  sourceMessages.set(message.zh, message)
}

export function t(key: MessageKey, params: MessageParams = {}): string {
  const message = messages[key]
  const source = safeLocale.value === 'zh-CN' ? message.zh : message.en
  return source.replace(/\{([A-Za-z0-9_]+)\}/g, (placeholder, name: string) =>
    Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : placeholder,
  )
}

// Used only at explicit UI render sites whose labels come from local config
// objects (for example menu definitions). Never pass API/user/log data here.
export function uiText(source: string): string {
  const message = sourceMessages.get(source)
  if (!message) return source
  return safeLocale.value === 'zh-CN' ? message.zh : message.en
}

export function toggleSafeLocale() {
  safeLocale.value = safeLocale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
}

export function installSafeLocale() {
  const apply = (value: SafeLocale) => {
    document.documentElement.lang = value
    try {
      window.localStorage.setItem(STORAGE_KEY, value)
    } catch {
      // Storage can be unavailable in hardened/private browser contexts.
    }
  }
  apply(safeLocale.value)
  watch(safeLocale, apply)
}
