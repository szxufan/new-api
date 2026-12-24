/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { AxiosRequestConfig } from 'axios'
import { api } from '@/lib/api'
import type {
  ActiveRequestData,
  PerformanceMetricsData,
  PerfSummaryAllData,
} from './types'

interface PerfMetricsApiConfig extends AxiosRequestConfig {
  disableDuplicate?: boolean
  skipBusinessError?: boolean
}

export async function getPerfMetricsSummary(
  hours = 24,
  config: PerfMetricsApiConfig = {}
): Promise<PerfSummaryAllData> {
  const res = await api.get<PerfSummaryAllData>('/api/perf-metrics/summary', {
    ...config,
    params: { hours },
  })
  return res.data
}

export async function getPerfMetrics(
  modelName: string,
  hours = 24
): Promise<PerformanceMetricsData> {
  const res = await api.get<PerformanceMetricsData>('/api/perf-metrics', {
    params: {
      model: modelName,
      hours,
    },
  })
  return res.data
}

export async function getActiveRequests(): Promise<ActiveRequestData> {
  const res = await api.get<ActiveRequestData>('/api/perf-metrics/active')
  return res.data
}

export interface PerfMetricsPurgeData {
  success: boolean
  message?: string
  data?: { deleted: number }
}

export async function purgePerfMetrics(
  modelName: string
): Promise<PerfMetricsPurgeData> {
  const res = await api.delete<PerfMetricsPurgeData>('/api/perf-metrics', {
    params: { model: modelName },
    skipBusinessError: true,
  } as PerfMetricsApiConfig)
  return res.data
}

export async function purgeAllPerfMetrics(): Promise<PerfMetricsPurgeData> {
  const res = await api.delete<PerfMetricsPurgeData>('/api/perf-metrics', {
    params: { all: 'true' },
    skipBusinessError: true,
  } as PerfMetricsApiConfig)
  return res.data
}
