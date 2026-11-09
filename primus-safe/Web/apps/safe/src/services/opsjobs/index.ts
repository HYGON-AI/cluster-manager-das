// Modified by Hygon Information Technology Co., Ltd., 2026.

import request from '@/services/request'
import type { AxiosRequestConfig } from 'axios'
import type {
  PrimusBenchModelCatalog,
  PrimusBenchReportResponse,
  SubmitOpsjobsRequest,
  SubmitPrimusBenchRequest,
  SubmitPrimusBenchResponse,
} from './type'

const LONG_TIMEOUT = 30_000

export const addOpsjobs = (data: SubmitOpsjobsRequest) => request.post('/opsjobs', data)

export const addPrimusBench = (data: SubmitPrimusBenchRequest): Promise<SubmitPrimusBenchResponse> =>
  request.post('/opsjobs/primusbench', data)

export const getPrimusBenchModels = (workspaceId: string): Promise<PrimusBenchModelCatalog> =>
  request.get('/opsjobs/primusbench/models', { params: { workspaceId } })

export interface GetOpsjobsParams {
  type: string
  workspaceId?: string
  page?: number
  limit?: number
  jobName?: string
  since?: string
  until?: string
}

export type GetOpsjobsRequestOptions = Pick<AxiosRequestConfig, 'signal' | 'timeout'> & {
  suppressErrorToast?: boolean
}

export const getOpsjobs = (
  params: GetOpsjobsParams,
  options: GetOpsjobsRequestOptions = {},
): Promise<any> =>
  request.get('/opsjobs', {
    params,
    timeout: options.timeout ?? LONG_TIMEOUT,
    signal: options.signal,
    suppressErrorToast: options.suppressErrorToast,
  })

// export const editWorkspace = (id: string, data: BaseSubmitWsData): Promise<any> =>
//   request.patch(`/workspaces/${id}`, data)

export const getOpsjobsDetail = (id: string): Promise<any> => request.get(`/opsjobs/${id}`)

export const getPrimusBenchReport = (id: string, signal?: AbortSignal): Promise<PrimusBenchReportResponse> =>
  request.get(`/opsjobs/${id}/primusbench-report`, { signal })

export const deleteOpsjobs = (id: string) => request.delete(`/opsjobs/${id}`)

export const stopOpsjob = (id: string) => request.post(`/opsjobs/${id}/stop`)
