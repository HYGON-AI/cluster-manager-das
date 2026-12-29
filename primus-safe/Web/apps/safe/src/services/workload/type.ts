// Modified by Hygon Information Technology Co., Ltd., 2026.

export enum WorkloadPhase {
  Succeeded = 'Succeeded',
  Failed = 'Failed',
  Pending = 'Pending',
  Running = 'Running',
  Stopped = 'Stopped',
}
export const phaseFilters = Object.values(WorkloadPhase).map((p) => ({
  text: p,
  value: p,
}))

type WorkloadTagType = 'success' | 'danger' | 'info' | 'primary'

export const WorkloadPhaseButtonType: Record<string, { type: WorkloadTagType }> = {
  Succeeded: {
    type: 'success',
  },
  Failed: {
    type: 'danger',
  },
  Pending: {
    type: 'info',
  },
  Running: {
    type: 'primary',
  },
  Stopped: {
    type: 'info',
  },
}

export enum WorkloadKind {
  Deployment = 'Deployment',
  StatefulSet = 'StatefulSet',

  AutoscalingRunnerSet = 'AutoscalingRunnerSet',
  EphemeralRunner = 'EphemeralRunner',
  UnifiedJob = 'UnifiedJob',

  PyTorchJob = 'PyTorchJob',
  Authoring = 'Authoring',
  TorchFT = 'TorchFT',
  RayJob = 'RayJob',
  Sandbox = 'Sandbox',
  DynamoDeployment = 'DynamoDeployment',
  InferaDeployment = 'InferaDeployment',
}
// kind -> base path
export const KindPathMap: Record<WorkloadKind, `/${string}`> = {
  [WorkloadKind.PyTorchJob]: '/training',
  [WorkloadKind.Authoring]: '/authoring',
  [WorkloadKind.Deployment]: '/infer',
  [WorkloadKind.StatefulSet]: '/infer',
  [WorkloadKind.AutoscalingRunnerSet]: '/cicd',
  [WorkloadKind.EphemeralRunner]: '/cicd',
  [WorkloadKind.UnifiedJob]: '/cicd',
  [WorkloadKind.TorchFT]: '/torchft',
  [WorkloadKind.RayJob]: '/rayjob',
  [WorkloadKind.Sandbox]: '/sandbox-workload',
  [WorkloadKind.DynamoDeployment]: '/dynamo',
  [WorkloadKind.InferaDeployment]: '/infera',
} as const

export type PriorityValue = 0 | 1 | 2

export type RdmaMode = 'Auto' | 'Selected' | 'Disabled'

export interface WorkloadRdma {
  schemaVersion: 'v1'
  mode: RdmaMode
  resourceNames?: string[]
}

export interface TensorBoardSpec {
  enabled: boolean
  logDir?: string
}

export interface TensorBoardStatus {
  enabled: boolean
  phase:
    | 'Disabled'
    | 'Idle'
    | 'WaitingForDispatch'
    | 'Starting'
    | 'Ready'
    | 'Unavailable'
    | 'Revoking'
    | 'Stopped'
    | 'Expired'
    | 'CleanupPending'
  message?: string
  logDir?: string
  viewerAvailable: boolean
  resourceVersion?: string
  canUpdateTensorBoard: boolean
}

export interface DiagnosisSourceStatus {
  available: boolean
  message?: string
}

export interface TrainingAnalysisSession {
  name: string
  dispatch: string
  phase: 'Running' | 'Draining' | 'Sealed' | string
  pytorchJobName: string
  pytorchJobUID: string
  dispatchStart: string
  committedUntil?: string
  lastSuccessfulPoll?: string
  lastSourceError?: string
  expectedPods: number
  observedPods: number
  committedEpoch: number
  snapshotRevision: number
}

export interface TrainingAnalysisEventSample {
  evidenceId: string
  eventTime: string
  message: string
  pod: string
  podUid: string
  node?: string
  role?: string
  rank?: number
}

export interface TrainingAnalysisEvent {
  id: string
  sessionRef: string
  dispatch: string
  pytorchJobName: string
  pytorchJobUID: string
  rule: string
  category: string
  severity: 'Info' | 'Warning' | 'Error' | 'Critical' | string
  message: string
  pod?: string
  node?: string
  role?: string
  rank?: number
  firstSeen: string
  lastSeen: string
  detectedAt: string
  lastDetectedAt: string
  occurrences: number
  overflow: boolean
  executedActions: string[]
  suggestedActions: string[]
  affectedPodCount: number
  affectedNodeCount: number
  masterCount: number
  workerCount: number
  rankCount: number
  nodeSamples: string[]
  samples: TrainingAnalysisEventSample[]
  open: boolean
  supersededBy?: string
}

export interface TrainingNodeFault {
  id: string
  nodeId: string
  monitorId: string
  message: string
  action: string
  phase: string
  clusterId: string
  creationTime: string
  deletionTime?: string
  open: boolean
}

export interface TrainingOperatorEvent {
  id: string
  type: string
  reason: string
  message: string
  severity: string
  lastTransitionTime: string
}

export interface TrainingProgress {
  eventTime: string
  iteration?: number
  totalIterations?: number
  epoch?: number
  consumedSamples?: number
  loss?: number
  gradNorm?: number
  tflopsPerHCU?: number
  stepTimeMs?: number
  wordsPerSecond?: number
  updatesPerSecond?: number
  learningRate?: number
}

export interface TrainingDiagnosisResponse {
  generatedAt: string
  hasFault: boolean
  analysisAvailable: boolean
  progress?: TrainingProgress
  sources: Record<string, DiagnosisSourceStatus>
  sessions: TrainingAnalysisSession[]
  trainingEvents: TrainingAnalysisEvent[]
  nodeFaults: TrainingNodeFault[]
  operatorEvents: TrainingOperatorEvent[]
}

export interface RdmaDiscoveryRequest {
  workspace: string
  cluster?: string
  nodeFlavor?: string
  nodesAffinity?: 'required' | 'preferred'
  specifiedNodes?: string[]
  excludedNodes?: string[]
  customerLabels?: Record<string, string>
  tolerateAllTaints?: boolean
}

export interface RdmaDiscoveryResponse {
  schemaVersion: 'v1'
  observedAt: string
  candidateCount: number
  resources: Array<{ name: string; minAllocatable: string; requestPerGpuPod: 1 }>
}

export const PRIORITY_LABEL_MAP: Record<PriorityValue, 'Low' | 'Medium' | 'High'> = {
  0: 'Low',
  1: 'Medium',
  2: 'High',
}

export interface WorkloadParams {
  workspaceId?: string
  clusterId?: string
  kind?: WorkloadKind | string

  phase?: WorkloadPhase | string | string[]
  userName?: string
  description?: string

  offset?: number
  limit?: number
  sortBy?: string
  order?: 'asc' | 'desc'

  since?: string
  until?: string

  workloadId?: string
  userId?: string
  scaleRunnerSet?: string
  scaleRunnerId?: string
}

export interface GetWorkloadPodLogResponse {
  workloadId: string
  podId: string
  namespace: string
  logs: string[]
}
// Edit + Create
export interface EditWorkloadRequest {
  githubAuth?: GitHubAuthPayload
  description?: string
  entryPoint?: string
  entryPoints?: string[]
  image?: string
  images?: string[]
  priority?: number
  env?: Record<string, string>
  resources?: Array<{
    replica?: number
    cpu: string
    gpu?: string
    memory: string
    ephemeralStorage?: string
    sharedMemory?: string
  }>
  service?: {
    protocol: string
    port: number | null
    targetPort: number | null
    serviceType: string
    nodePort?: number | null
  }
  dynamoOptions?: {
    backendFramework?: string
    kvTransferBackend?: string
    serviceRoles?: string[]
    multinodeRoles?: string[]
  }
  inferaOptions?: {
    kvTransferBackend?: string
    serviceRoles?: string[]
    multinodeRoles?: string[]
  }
  maxRetry?: number
  excludedNodes?: string[]
  privileged?: boolean
}

export type GitHubAuthPayload =
  | {
      type: 'github_app'
      appId: string
      installationId: string
      privateKey: string
    }
  | {
      type: 'pat'
      token: string
    }

export interface SubmitWorkloadRequest {
  rdma?: WorkloadRdma
  tensorBoard?: TensorBoardSpec
  notification?: TrainingNotificationRequest
  workspace?: string
  workspaceId?: string
  githubAuth?: GitHubAuthPayload
  displayName: string
  groupVersionKind: {
    kind: string
    version: string
  }
  description?: string
  entryPoint?: string
  entryPoints?: string[]
  isSupervised?: boolean
  image?: string
  images?: string[]
  maxRetry?: number
  priority?: number
  resources?: Array<{
    replica?: number
    cpu: string
    gpu?: string
    memory: string
    ephemeralStorage?: string
    sharedMemory?: string
  }>
  service?: {
    protocol: string
    port: number | null
    targetPort: number | null
    serviceType: string
    nodePort?: number | null
  }
  dynamoOptions?: {
    backendFramework?: string
    kvTransferBackend?: string
    serviceRoles?: string[]
    multinodeRoles?: string[]
  }
  inferaOptions?: {
    kvTransferBackend?: string
    serviceRoles?: string[]
    multinodeRoles?: string[]
  }
  specifiedNodes?: string[]
  env?: Record<string, string>
  customerLabels?: Record<string, string>
  isTolerateAll?: boolean
  workloadId?: string
  dependencies?: string[]
  excludedNodes?: string[]
  stickyNodes?: boolean | string[]
  nodesAffinity?: 'required' | 'preferred'
  privileged?: boolean
  useWorkspaceStorage?: boolean
}

export interface TrainingNotificationRequest {
  enabled: boolean
  type?: 'webhook' | 'feishu'
  webhookUrl?: string
  intervalMinutes?: number
}

export interface TrainingNotificationStatus extends TrainingNotificationRequest {
  available: boolean
  phase?: string
  message?: string
  lastDeliveryAt?: string
  lastDelivery?: string
  resourceVersion?: string
  editable: boolean
}

export interface TrainingNotificationCapabilities {
  available: boolean
  types: string[]
  message?: string
}

export type ResumeWorkloadRequest = Omit<SubmitWorkloadRequest, 'workloadId'>

// workload-detail-log
export interface GetLogParams {
  since?: string
  until?: string
  offset?: number
  limit?: number
  order?: 'asc' | 'desc'
  keywords?: string[]
  dispatchCount?: number
  nodeNames?: string
}

export interface GetLogResponse {
  took: number
  hits: {
    total: {
      value: number
    }
    hits: LogHit[]
  }
}

export interface LogHit {
  _id: string
  _source: LogSource // Log content
}

export interface LogSource {
  '@timestamp': string
  stream: string
  line?: number // Negative for preceding lines, positive for following lines
  message: string
  kubernetes: {
    pod_name: string
    labels: Record<string, string>
    host: string
    container_name: string
  }
}

export interface LogTableRow {
  id: string
  timestamp: string
  message: string
  pod_name: string
  host: string
}
export interface LogTableResult {
  rows: LogTableRow[]
  total: number
  took: number
}

// download
interface DownloadInputs {
  name: string
  value: string
}
export interface DownloadParams {
  name: string
  inputs: DownloadInputs[]
  type: string
  timeoutSecond: number
}

// Root Cause Analysis
export interface RootCauseStep {
  step_name: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  started_at?: string
  completed_at?: string
  duration?: number
  progress: number
}

export interface RootCauseAnalysisResult {
  job_id: string
  workload_name: string
  problem_description: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  progress: number
  current_step: string
  created_at?: string
  started_at?: string
  completed_at?: string
  steps: RootCauseStep[]
  result?: {
    success: boolean
    workload_name: string
    problem_description: string
    report: string
    total_analysis_time: number
    task_times: Record<string, any>
  }
}

// Pending Cause Analysis
export interface PendingCauseStep {
  step_name: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  started_at?: string
  completed_at?: string
  duration?: number
  progress: number
}

export interface PendingCauseAnalysisResult {
  job_id: string
  workload_id: string
  problem_description: string
  status: 'pending' | 'running' | 'completed' | 'failed'
  progress: number
  current_step: string
  created_at?: string
  started_at?: string
  completed_at?: string
  steps: PendingCauseStep[]
  result?: {
    success: boolean
    workload_id: string
    problem_description: string
    report: string
    total_analysis_time: number
    task_times: Record<string, any>
    task_outputs?: {
      event_collection?: string
      workload_collection?: string
      [key: string]: any
    }
    early_exit?: string
  }
}

export interface CreatePendingCauseJobRequest {
  workload_id: string
}

export interface CreatePendingCauseJobResponse {
  job_id: string
}
