export type NodeSelectionOption = {
  nodeId: string
  internalIP?: string
  available: boolean
  occupied: boolean
}

export type NodeSelectionState = {
  allSelected: boolean
  indeterminate: boolean
  disabled: boolean
}

export const isReadyNode = (node: NodeSelectionOption) => node.available && !node.occupied

export const matchesNodeQuery = (node: NodeSelectionOption, query: string) => {
  const normalizedQuery = query.trim().toLowerCase()
  if (!normalizedQuery) return true
  return [node.nodeId, node.internalIP].some((value) =>
    value?.toLowerCase().includes(normalizedQuery),
  )
}

export const filterNodeOptions = (
  nodes: NodeSelectionOption[],
  query: string,
) => nodes.filter((node) => matchesNodeQuery(node, query))

export const getReadyNodeOptions = (
  nodes: NodeSelectionOption[],
  query = '',
) => filterNodeOptions(nodes, query).filter(isReadyNode)

export const hasDuplicateNodeIds = (nodes: NodeSelectionOption[]) => {
  const seen = new Set<string>()
  return nodes.some(({ nodeId }) => {
    if (seen.has(nodeId)) return true
    seen.add(nodeId)
    return false
  })
}

export const getNodeSelectionState = (
  selectedNodeIds: string[],
  targetNodes: NodeSelectionOption[],
  allNodes: NodeSelectionOption[] = targetNodes,
): NodeSelectionState => {
  const disabled =
    targetNodes.length === 0 ||
    hasDuplicateNodeIds(allNodes) ||
    hasDuplicateNodeIds(targetNodes)
  if (disabled) {
    return { allSelected: false, indeterminate: false, disabled: true }
  }

  const selected = new Set(selectedNodeIds)
  const selectedCount = targetNodes.reduce(
    (count, node) => count + (selected.has(node.nodeId) ? 1 : 0),
    0,
  )
  return {
    allSelected: selectedCount === targetNodes.length,
    indeterminate: selectedCount > 0 && selectedCount < targetNodes.length,
    disabled: false,
  }
}

export const mergeNodeSelection = (
  selectedNodeIds: string[],
  targetNodes: NodeSelectionOption[],
  allNodes: NodeSelectionOption[] = targetNodes,
) => {
  if (
    targetNodes.length === 0 ||
    hasDuplicateNodeIds(allNodes) ||
    hasDuplicateNodeIds(targetNodes)
  ) {
    return selectedNodeIds
  }

  const selected = [...new Set(selectedNodeIds)]
  const selectedSet = new Set(selected)
  const targetIds = targetNodes.map((node) => node.nodeId)
  const allSelected = targetIds.every((nodeId) => selectedSet.has(nodeId))

  return allSelected
    ? selected.filter((nodeId) => !targetIds.includes(nodeId))
    : [...selected, ...targetIds.filter((nodeId) => !selectedSet.has(nodeId))]
}
