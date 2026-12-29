// @vitest-environment happy-dom

import axios from 'axios'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { message } = vi.hoisted(() => ({ message: vi.fn() }))
vi.mock('element-plus', () => ({ ElMessage: message }))
vi.mock('@/stores/cluster', () => ({ useClusterStore: vi.fn() }))

import { attachInterceptors } from '../request'

const rejectedClient = (errorFactory: (config: any) => unknown) => {
  const client = axios.create()
  attachInterceptors(client)
  client.defaults.adapter = (config) => Promise.reject(errorFactory(config))
  return client
}

describe('request error handling', () => {
  beforeEach(() => {
    message.mockClear()
    window.history.replaceState({}, '', '/')
  })

  it('does not toast for an intentionally cancelled request', async () => {
    const client = rejectedClient((config) => new axios.CanceledError('cancelled', config))
    await expect(client.get('/cancelled')).rejects.toBeInstanceOf(axios.CanceledError)
    expect(message).not.toHaveBeenCalled()
  })

  it('suppresses an ordinary background failure toast', async () => {
    const client = rejectedClient((config) => ({
      config,
      message: 'unavailable',
      response: { status: 503, data: {} },
    }))
    await expect(client.get('/poll', { suppressErrorToast: true })).rejects.toMatchObject({ message: 'unavailable' })
    expect(message).not.toHaveBeenCalled()
  })

  it('does not let toast suppression bypass HTTP 401 handling', async () => {
    window.history.replaceState({}, '', '/login')
    const client = rejectedClient((config) => ({
      config,
      message: 'unauthorized',
      response: { status: 401, data: { errorMessage: 'Unauthorized' } },
    }))
    await expect(client.get('/session', { suppressErrorToast: true })).rejects.toMatchObject({ message: 'unauthorized' })
    expect(message).toHaveBeenCalledWith(expect.objectContaining({ message: 'Unauthorized' }))
  })
})
