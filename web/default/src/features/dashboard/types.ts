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
import type { TimeGranularity } from '@/lib/time'

// ============================================================================
// Quota & Usage Data Types
// ============================================================================

export interface QuotaDataItem {
  id?: number
  user_id?: number
  username?: string
  model_name?: string
  created_at: number
  token_used?: number
  count?: number
  quota?: number
  // 缓存命中率维度：cache_tokens 缓存读（命中）、cache_creation_tokens 缓存写、
  // prompt_tokens 归一化分母（OpenAI 语义 = 原始 prompt；Claude 语义 = input + cache_read），
  // 命中率 = cache_tokens / prompt_tokens；历史行可能为 0/缺省
  cache_tokens?: number
  cache_creation_tokens?: number
  prompt_tokens?: number
}

// 渠道调用分析数据：与 QuotaDataItem 同构（count/quota/token_used/created_at），
// 额外携带渠道维度；created_at 为后端小时桶起点。
export interface ChannelQuotaDataItem extends QuotaDataItem {
  channel_id: number
  channel_name?: string
}

// 看板统计数据获取器：模型看板默认走 /api/data（/self），渠道看板注入 /api/data/channels
export type QuotaDataFetcher = (params: {
  start_timestamp: number
  end_timestamp: number
  default_time?: string
  username?: string
}) => Promise<{ success: boolean; data: QuotaDataItem[] }>

// ============================================================================
// Uptime Monitoring Types
// ============================================================================

export interface UptimeMonitor {
  name: string
  uptime: number
  status: number
  group?: string
}

export interface UptimeGroupResult {
  categoryName: string
  monitors: UptimeMonitor[]
}

// ============================================================================
// Dashboard Filter Types
// ============================================================================

export interface DashboardFilters {
  start_timestamp?: Date
  end_timestamp?: Date
  time_granularity?: TimeGranularity
  username?: string
}

export type ConsumptionDistributionChartType = 'bar' | 'area'

export type ModelAnalyticsChartTab = 'trend' | 'proportion' | 'top' | 'quota_proportion'

export interface DashboardChartPreferences {
  consumptionDistributionChart: ConsumptionDistributionChartType
  modelAnalyticsChart: ModelAnalyticsChartTab
  defaultTimeRangeDays: number
  defaultTimeGranularity: TimeGranularity
}

// ============================================================================
// API Info Types
// ============================================================================

export interface ApiInfoItem {
  url: string
  route: string
  description: string
  color: string
}

export interface PingStatus {
  latency: number | null
  testing: boolean
  error: boolean
}

export type PingStatusMap = Record<string, PingStatus>

// ============================================================================
// Chart Types
// ============================================================================

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type VChartSpec = Record<string, any>

export interface ProcessedChartData {
  spec_pie: VChartSpec
  spec_line: VChartSpec
  spec_area: VChartSpec
  spec_model_line: VChartSpec
  spec_rank_bar: VChartSpec
  spec_quota_pie: VChartSpec
  totalQuotaDisplay: string
  totalCountDisplay: string
}

export interface ProcessedUserChartData {
  spec_user_rank: VChartSpec
  spec_user_trend: VChartSpec
  spec_user_model_quota_rank: VChartSpec
  spec_user_model_count_rank: VChartSpec
}

// 渠道模型排行（渠道调用分析看板）：与用户模型排行同构，
// Y 轴为 Top N 渠道（datum 字段 Channel），系列为模型
export interface ProcessedChannelModelChartData {
  spec_channel_model_quota_rank: VChartSpec
  spec_channel_model_count_rank: VChartSpec
}

// ============================================================================
// Announcement Types
// ============================================================================

export interface AnnouncementItem {
  id?: number
  content: string
  publishDate?: string
  type?: 'default' | 'ongoing' | 'success' | 'warning' | 'error'
  extra?: string
}

// ============================================================================
// FAQ Types
// ============================================================================

export interface FAQItem {
  id?: number
  question: string
  answer: string
}
