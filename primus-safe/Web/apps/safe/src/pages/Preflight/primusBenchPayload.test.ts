import { describe, expect, it } from 'vitest'
import { buildPrimusBenchModelPayload, buildPrimusBenchNodeGroupPlan } from './primusBenchPayload'

const model = { source: 'script' as const, scriptPath: '/workspace/train.sh', image: 'train:v1' }

describe('PrimusBench script model node grouping', () => {
  it('sends complete automatic groups and previews skipped nodes', () => {
    const plan = buildPrimusBenchNodeGroupPlan(['n03', 'n02', 'n01'], '2', '', '8')
    expect(plan.errors).toEqual([])
    expect(plan.skippedNodes).toEqual(['n03'])
    expect(plan.previewGroups[0].worldSize).toBe(16)
    expect(buildPrimusBenchModelPayload(model, plan)).toEqual({
      ...model,
      nodesPerGroup: '2',
      nodeGroupMode: 'auto',
      nodeGroups: [['n01', 'n02']],
    })
  })

  it('sends the manual membership and rejects reusing a node', () => {
    const nodes = ['n01', 'n02', 'n03', 'n04']
    const plan = buildPrimusBenchNodeGroupPlan(nodes, '2', 'n01,n04\nn02,n03')
    expect(plan.errors).toEqual([])
    expect(buildPrimusBenchModelPayload(model, plan)).toEqual({
      ...model,
      nodesPerGroup: '2',
      nodeGroupMode: 'manual',
      nodeGroups: [['n01', 'n04'], ['n02', 'n03']],
    })
    expect(buildPrimusBenchNodeGroupPlan(nodes, '2', 'n01,n02\nn01,n04').errors).toHaveLength(1)
  })
})
