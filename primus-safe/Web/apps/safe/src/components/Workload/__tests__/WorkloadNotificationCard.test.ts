// @vitest-environment happy-dom
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import WorkloadNotificationCard from '../WorkloadNotificationCard.vue'
import { getTrainingNotification } from '@/services/workload'

vi.mock('@/services/workload', () => ({
  getTrainingNotification: vi.fn(),
  createTrainingNotificationTest: vi.fn(),
  disableTrainingNotification: vi.fn(),
  getTrainingNotificationTest: vi.fn(),
  updateTrainingNotification: vi.fn(),
}))

const slot = { template: '<div><slot /></div>' }
const mountCard = () => mount(WorkloadNotificationCard, {
  props: { workloadId: 'test-verl-qbkwl' },
  global: {
    mocks: { $t: (key: string) => key },
    stubs: {
      ElCard: slot, ElForm: slot, ElFormItem: slot, ElTag: slot,
      ElSwitch: true, ElAlert: true, ElInput: true, ElInputNumber: true,
      ElButton: true, ElEmpty: true,
    },
  },
})

describe('notification last delivery time', () => {
  beforeEach(() => vi.clearAllMocks())

  it.each([
    ['2026-11-20T01:27:38.932577687Z', '2026-11-20 09:27:38'],
    ['2026-11-20T19:27:38.932577687Z', '2026-11-21 03:27:38'],
    ['2026-11-20T09:27:38.932577687+08:00', '2026-11-20 09:27:38'],
  ])('renders %s in Shanghai without changing the API timestamp', async (raw, expected) => {
    const status = {
      available: true, enabled: true, editable: false, phase: 'Active',
      intervalMinutes: 20, lastDelivery: 'Verl', lastDeliveryAt: raw,
    }
    vi.mocked(getTrainingNotification).mockResolvedValue(status)
    const card = mountCard()
    await flushPromises()
    expect(card.text()).toContain(`Verl · ${expected}（UTC+8）`)
    expect(card.text()).not.toContain(raw)
    expect(status.lastDeliveryAt).toBe(raw)
    expect(getTrainingNotification).toHaveBeenCalledWith('test-verl-qbkwl')
    card.unmount()
  })

  it('does not show a delivery time before the first notification', async () => {
    vi.mocked(getTrainingNotification).mockResolvedValue({
      available: true, enabled: true, editable: false, phase: 'Active', intervalMinutes: 20,
    })
    const card = mountCard()
    await flushPromises()
    expect(card.text()).not.toContain('UTC+8')
    card.unmount()
  })
})
