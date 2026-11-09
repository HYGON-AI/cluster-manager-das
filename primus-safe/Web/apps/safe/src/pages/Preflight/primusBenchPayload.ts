import type { PrimusBenchNodeGroupSize, SubmitPrimusBenchRequest } from '@/services/opsjobs/type'

export const PRIMUS_BENCH_NODE_GROUP_SIZES: readonly PrimusBenchNodeGroupSize[] = [
  '1',
  '2',
  '4',
  'all',
]

export interface PrimusBenchNodeGroupPreview {
  groupId: number
  nodes: string[]
  worldSize: number | null
}

export interface PrimusBenchNodeGroupPlan {
  nodesPerGroup: PrimusBenchNodeGroupSize
  groups: string[][]
  previewGroups: PrimusBenchNodeGroupPreview[]
  skippedNodes: string[]
  errors: string[]
  completeGroupCount: number
  manual: boolean
}

export interface PrimusBenchModelFormValues {
  source: 'case' | 'script'
  caseId: string
  scriptPath: string
  image: string
  datasetPath: string
  tokenizerPath: string
  checkpointPath: string
  enableLoad: boolean
  enableSave: boolean
}

const compareNodeNames = (left: string, right: string) => (left < right ? -1 : left > right ? 1 : 0)
const normalizedNodes = (nodes: readonly string[]) =>
  nodes.map((node) => node.trim()).filter(Boolean)

const duplicateValues = (values: readonly string[]) => {
  const seen = new Set<string>()
  const duplicates = new Set<string>()
  for (const value of values) {
    if (seen.has(value)) duplicates.add(value)
    seen.add(value)
  }
  return [...duplicates].sort(compareNodeNames)
}

const groupWorldSize = (nodes: readonly string[], devicesPerNode?: string | number) => {
  const devices = typeof devicesPerNode === 'number' ? devicesPerNode : Number(devicesPerNode)
  return Number.isFinite(devices) && devices > 0 ? nodes.length * devices : null
}

const automaticGroups = (
  selectedNodes: readonly string[],
  nodesPerGroup: PrimusBenchNodeGroupSize,
) => {
  const nodes = [...selectedNodes].sort(compareNodeNames)
  if (nodesPerGroup === 'all') return nodes.length ? [nodes] : []
  const size = Number(nodesPerGroup)
  const completeCount = Math.floor(nodes.length / size)
  return Array.from({ length: completeCount }, (_, index) =>
    nodes.slice(index * size, (index + 1) * size),
  )
}

export function buildPrimusBenchNodeGroupPlan(
  selectedNodes: readonly string[],
  nodesPerGroup: PrimusBenchNodeGroupSize,
  manualText = '',
  devicesPerNode?: string | number,
): PrimusBenchNodeGroupPlan {
  const nodes = normalizedNodes(selectedNodes)
  const errors: string[] = []
  if (!PRIMUS_BENCH_NODE_GROUP_SIZES.includes(nodesPerGroup)) {
    errors.push(`Unsupported node group size: ${String(nodesPerGroup)}`)
  }
  const duplicateSelected = duplicateValues(nodes)
  if (duplicateSelected.length)
    errors.push(`Selected nodes contain duplicates: ${duplicateSelected.join(', ')}`)

  const uniqueSelected = [...new Set(nodes)]
  const selectedSet = new Set(uniqueSelected)
  const hasManualLines = manualText.split(/\r?\n/).some((line) => line.trim().length > 0)
  const manual = nodesPerGroup !== 'all' && hasManualLines
  let groups: string[][] = []

  if (!PRIMUS_BENCH_NODE_GROUP_SIZES.includes(nodesPerGroup)) {
    groups = []
  } else if (!nodes.length) {
    errors.push('至少选择一个节点')
  } else if (manual) {
    const size = Number(nodesPerGroup)
    const used = new Set<string>()
    let lineNumber = 0
    for (const rawLine of manualText.split(/\r?\n/)) {
      lineNumber += 1
      if (!rawLine.trim()) continue
      const parts = rawLine.split(',').map((node) => node.trim())
      const lineErrors: string[] = []
      if (parts.some((node) => !node)) lineErrors.push('contains a blank node name')
      const duplicates = duplicateValues(parts)
      if (duplicates.length) lineErrors.push(`duplicate node(s): ${duplicates.join(', ')}`)
      const unselected = parts
        .filter((node) => node && !selectedSet.has(node))
        .sort(compareNodeNames)
      if (unselected.length) lineErrors.push(`unselected node(s): ${unselected.join(', ')}`)
      const alreadyUsed = [...new Set(parts.filter((node) => node && used.has(node)))].sort(
        compareNodeNames,
      )
      if (alreadyUsed.length) lineErrors.push(`node(s) already assigned: ${alreadyUsed.join(', ')}`)
      if (parts.length !== size)
        lineErrors.push(`expected exactly ${size} nodes, got ${parts.length}`)
      if (lineErrors.length) {
        errors.push(`Line ${lineNumber}: ${lineErrors.join('; ')}`)
        continue
      }
      const group = [...parts].sort(compareNodeNames)
      groups.push(group)
      for (const node of group) used.add(node)
    }
  } else {
    groups = automaticGroups(uniqueSelected, nodesPerGroup)
  }

  const assigned = new Set(groups.flat())
  const skippedNodes = uniqueSelected.filter((node) => !assigned.has(node)).sort(compareNodeNames)
  if (!groups.length) errors.push('至少需要一个完整的节点组')

  return {
    nodesPerGroup,
    groups,
    previewGroups: groups.map((group, index) => ({
      groupId: index + 1,
      nodes: [...group],
      worldSize: groupWorldSize(group, devicesPerNode),
    })),
    skippedNodes,
    errors,
    completeGroupCount: groups.length,
    manual,
  }
}

export function buildPrimusBenchModelPayload(
  values: PrimusBenchModelFormValues,
  plan: PrimusBenchNodeGroupPlan,
): NonNullable<SubmitPrimusBenchRequest['model']> {
  return {
    ...values,
    nodesPerGroup: plan.nodesPerGroup,
    nodeGroupMode: plan.manual ? 'manual' : 'auto',
    nodeGroups: plan.groups,
  }
}
