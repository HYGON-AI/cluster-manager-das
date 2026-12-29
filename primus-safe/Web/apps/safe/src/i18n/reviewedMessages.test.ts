// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest'
import { isIP } from 'node:net'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { messages } from './messages'
import { safeLocale, t, uiText } from './locale'

afterEach(() => { safeLocale.value = 'zh-CN' })
describe('reviewed UI translations', () => {
  it('provides a copyable MCP JSON example with the expected protocol keys', () => {
    safeLocale.value = 'zh-CN'
    const text = t('tools.pages_tools_components_adddialog.n_mcpservers_n_server_name_n_url_https_bfea73c9')
    const config = JSON.parse(text)
    expect(config.mcpServers['server-name'].url).toBe('https://.../sse')
    expect(config.mcpServers['server-name'].headers.Authorization).toBe('Bearer <token>')
    expect(config.mcpServers['server-name']).not.toHaveProperty('URL')
  })
  it('keeps valid IPv4, CIDR and IPv6 examples in the whitelist help', () => {
    safeLocale.value = 'zh-CN'
    const text = t('apikeys.pages_apikeys_components_adddialog.enter_ip_addresses_or_cidr_one_per_line_098bf78b')
    const examples = text.split('\n').filter(line => /^[\d]/.test(line))
    expect(examples).toHaveLength(3)
    for (const value of examples) {
      expect(value).not.toMatch(/\s|：/)
      const [address, prefix] = value.split('/')
      expect(isIP(address)).toBeGreaterThan(0)
      if (prefix !== undefined) expect(Number(prefix)).toBeLessThanOrEqual(isIP(address) === 4 ? 32 : 128)
    }
  })
  it('preserves copyable paths instead of translating their directory names', () => {
    safeLocale.value = 'zh-CN'
    expect(t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_shared_aig_models_my_custom_llm_6b4dd8c1')).toContain('/shared_aig/models/my-custom-llm')
    expect(t('infer.pages_infer_components_adddialog.e_g_health_4be875d7')).toContain('/health')
  })
  it('uses corrected source lookup for call counts and keeps language switching functional', () => {
    safeLocale.value = 'zh-CN'
    expect(uiText('Call Volume (24h)')).toBe('调用量（近 24 小时）')
    expect(uiText('Failed to load video.')).toBe('加载视频失败。')
    safeLocale.value = 'en-US'
    expect(uiText('Call Volume (24h)')).toBe('Call Volume (24h)')
  })
  it('keeps interpolation parameters consistent across both languages', () => {
    for (const message of Object.values(messages)) {
      const params = (value: string) => [...value.matchAll(/\{([A-Za-z0-9_]+)\}/g)].map(x => x[1]).sort()
      expect(params(message.zh)).toEqual(params(message.en))
    }
    safeLocale.value = 'zh-CN'
    expect(t('login.sso.group_sync_duration', { duration: '2 小时' })).toBe('Okta 最多需要 2 小时来同步你的用户组成员信息。')
  })
  it('uses consistent resource units and technical labels while preserving source lookup', () => {
    safeLocale.value = 'zh-CN'
    expect(uiText('card')).toBe('卡')
    expect(uiText('core')).toBe('核')
    expect(uiText('Namespace')).toBe('命名空间')
    safeLocale.value = 'en-US'
    expect(uiText('card')).toBe('card')
    expect(uiText('Namespace')).toBe('Namespace')
  })
  it('does not send CSS or HTML tag names through the translation lookup', () => {
    const source = readFileSync(resolve(process.cwd(), 'src/pages/Dynamo/index.vue'), 'utf-8')
    expect(source).not.toContain('localizeUiText("color:')
    expect(source).not.toContain('localizeUiText("span")')
    expect(source.match(/style: 'color: var\(--el-color-primary\); font-weight: 600'/g)).toHaveLength(2)
  })
})
