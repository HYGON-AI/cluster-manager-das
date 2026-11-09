// Modified by Hygon Information Technology Co., Ltd., 2026.

export interface InputsNV {
  name: string
  value: string
}

export interface SubmitOpsjobsRequest {
  name: string
  inputs?: InputsNV[]
  type: string
  timeoutSecond?: number
  excludedNodes?: string[]
  env?: Record<string, string>
  isTolerateAll?: boolean
  entryPoint?: string
  image?: string
  resource?: {
    cpu: string
    gpu: string
    memory: string
    ephemeralStorage: string
  }
}

export type PrimusBenchSuite = 'health' | 'network' | 'compute' | 'storage' | 'model' | 'stress'
export type PrimusBenchNodeGroupSize = '1' | '2' | '4' | 'all'
export type PrimusBenchNodeGroupMode = 'auto' | 'manual'

export type PrimusBenchResultSuite = PrimusBenchSuite
export type PrimusBenchResultStatus =
  | 'HEALTHY'
  | 'SUCCESS'
  | 'FAILED'
  | 'WARNING'
  | 'UNRATED'
  | 'SKIPPED'
  | 'NOT_PRODUCED'
  | 'TIMEOUT'
  | 'STOPPED'

export interface PrimusBenchCheckResult {
  name: string
  suite: PrimusBenchResultSuite
  status: PrimusBenchResultStatus
  summary?: string
  metrics?: Record<string, unknown>
  logPath?: string
  startedAt?: string
  finishedAt?: string
}

export interface PrimusBenchNodeResult {
  nodeRank: number
  nodeName?: string
  status: PrimusBenchResultStatus
  error?: string
  results: PrimusBenchCheckResult[]
}

export interface PrimusBenchStageResult {
  name: string
  status: PrimusBenchResultStatus
  results: PrimusBenchCheckResult[]
}

export interface PrimusBenchSkippedNode {
  node?: string
  nodeName?: string
  name?: string
  reason?: string
}

export interface PrimusBenchModelGroupResult {
  id?: string
  groupId?: string | number
  nodes?: string[]
  expectedNodes?: string[]
  actualNodes?: string[]
  expectedHosts?: string[]
  actualHosts?: string[]
  status: PrimusBenchResultStatus | string
  nodeCount?: number
  worldSize?: number
  throughput?: number
  unit?: string
  durationSeconds?: number
  reportPath?: string
  logPath?: string
  error?: string
  errors?: string[]
  nodeResults?: PrimusBenchNodeResult[]
  missingNodes?: string[]
  exitNodes?: string[]
  [key: string]: unknown
}

export interface PrimusBenchModelReport {
  nodesPerGroup?: PrimusBenchNodeGroupSize | string
  requestedNodesPerGroup?: PrimusBenchNodeGroupSize | string
  effectiveNodesPerGroup?: number | string
  mode?: PrimusBenchNodeGroupMode | string
  status?: PrimusBenchResultStatus | string
  completeGroupCount?: number
  completedCount?: number
  groups: PrimusBenchModelGroupResult[]
  skippedNodes?: Array<string | PrimusBenchSkippedNode>
  [key: string]: unknown
}

export interface PrimusBenchReport {
  schemaVersion?: string
  status: PrimusBenchResultStatus
  reportPath: string
  startedAt?: string
  finishedAt?: string
  trust: 'verified' | 'unsigned' | 'unverified-signature' | 'controller-aggregate'
  nodes?: PrimusBenchNodeResult[]
  stages?: PrimusBenchStageResult[]
  model?: PrimusBenchModelReport
}

export interface PrimusBenchReportResponse {
  state: 'pending' | 'ready' | 'legacy' | 'missing'
  requestedSuites: PrimusBenchSuite[]
  stressRequested: boolean
  reason?: string
  report?: PrimusBenchReport
  legacyOutput?: Record<string, unknown>
}

export interface PrimusBenchModelCase {
  id: string
  family: string
  label: string
  script: string
  sourceRevision?: string
  referenceAvailable?: boolean
  dimensions?: Record<string, unknown>
  references?: Array<{
    dimensions?: Record<string, unknown>
    throughput?: number
    unit?: string
    source?: string
  }>
}

export interface PrimusBenchModelCatalog {
  schemaVersion: 'primusbench.model-catalog/v1'
  generatedAt: string | null
  sourceRevision: string | null
  catalogSha256: string
  imageDigest: string
  cases: PrimusBenchModelCase[]
}

export interface SubmitPrimusBenchRequest {
  name: string
  workspaceId: string
  inputs: InputsNV[]
  suites: PrimusBenchSuite[]
  timeoutSecond?: number
  healthTimeoutSecond?: number
  networkTimeoutSecond?: number
  computeTimeoutSecond?: number
  storageTimeoutSecond?: number
  modelTimeoutSecond?: number
  resource: {
    cpu: string
    gpu: string
    memory: string
    ephemeralStorage: string
  }
  stress?: { enabled: boolean; minutes?: number }
  model?: {
    source: 'case' | 'script'
    caseId: string
    scriptPath?: string
    image?: string
    datasetPath: string
    tokenizerPath: string
    checkpointPath: string
    enableLoad: boolean
    enableSave: boolean
    nodesPerGroup?: PrimusBenchNodeGroupSize
    nodeGroupMode?: PrimusBenchNodeGroupMode
    nodeGroups?: string[][]
  }
}

export interface SubmitPrimusBenchResponse {
  jobId: string
}
