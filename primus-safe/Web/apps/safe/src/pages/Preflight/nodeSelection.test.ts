import { describe, expect, it } from 'vitest'
import {
  filterNodeOptions,
  getNodeSelectionState,
  getReadyNodeOptions,
  mergeNodeSelection,
  type NodeSelectionOption,
} from './nodeSelection'

const nodes: NodeSelectionOption[] = [
  { nodeId: 'node-a', internalIP: '10.0.0.1', available: true, occupied: false },
  { nodeId: 'node-b', internalIP: '10.0.0.2', available: true, occupied: false },
  { nodeId: 'node-c', internalIP: '10.0.0.3', available: true, occupied: true },
  { nodeId: 'node-d', internalIP: '10.0.0.4', available: false, occupied: false },
]

describe('PrimusBench node selection', () => {
  it('selects every Ready node without a search query', () => {
    const readyNodes = getReadyNodeOptions(nodes)

    expect(readyNodes.map((node) => node.nodeId)).toEqual(['node-a', 'node-b'])
    expect(mergeNodeSelection([], readyNodes, nodes)).toEqual(['node-a', 'node-b'])
  })

  it('excludes Unavailable and Occupied nodes from bulk selection', () => {
    expect(getReadyNodeOptions(nodes).map((node) => node.nodeId)).not.toContain('node-c')
    expect(getReadyNodeOptions(nodes).map((node) => node.nodeId)).not.toContain('node-d')
  })

  it('filters by node name and internal IP case-insensitively', () => {
    expect(filterNodeOptions(nodes, 'NODE-B').map((node) => node.nodeId)).toEqual(['node-b'])
    expect(filterNodeOptions(nodes, '10.0.0.3').map((node) => node.nodeId)).toEqual(['node-c'])
  })

  it('reports a partially selected target as indeterminate', () => {
    expect(getNodeSelectionState(['node-a'], getReadyNodeOptions(nodes), nodes)).toEqual({
      allSelected: false,
      indeterminate: true,
      disabled: false,
    })
  })

  it('cancels only the current filtered set while preserving other selections', () => {
    const firstBatch = getReadyNodeOptions(nodes, 'node-a')
    const secondBatch = getReadyNodeOptions(nodes, 'node-b')
    const selected = mergeNodeSelection([], firstBatch, nodes)
    const combined = mergeNodeSelection(selected, secondBatch, nodes)

    expect(combined).toEqual(['node-a', 'node-b'])
    expect(mergeNodeSelection(combined, firstBatch, nodes)).toEqual(['node-b'])
  })

  it('leaves the selection unchanged when the filter has no matches', () => {
    const selected = ['node-a']

    expect(mergeNodeSelection(selected, getReadyNodeOptions(nodes, 'missing'), nodes)).toEqual(
      selected,
    )
  })

  it('fails closed when node IDs are duplicated', () => {
    const duplicatedNodes = [
      ...nodes,
      { nodeId: 'node-a', internalIP: '10.0.0.9', available: true, occupied: false },
    ]
    const targetNodes = getReadyNodeOptions(duplicatedNodes)

    expect(getNodeSelectionState([], targetNodes, duplicatedNodes)).toEqual({
      allSelected: false,
      indeterminate: false,
      disabled: true,
    })
    expect(mergeNodeSelection(['node-b'], targetNodes, duplicatedNodes)).toEqual(['node-b'])
  })
})
