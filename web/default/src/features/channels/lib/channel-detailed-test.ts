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
import type { StatusBadgeProps } from '@/components/status-badge'
import type {
  ChannelDetailedModalityItem,
  ChannelDetailedTestItem,
  ChannelDetailedTestStatus,
} from '../types'
import { formatResponseTime } from './channel-utils'

export type Translate = (key: string) => string

// 子项顺序即后端的执行顺序
export const DETAILED_TEST_ITEMS: readonly ChannelDetailedTestItem[] = [
  'performance',
  'tool_call',
  'image',
  'pdf',
  'audio',
  'video',
]

// PDF / 音频 / 视频只有少数模型支持，默认不勾选，避免总体状态恒为“部分通过”
export const DEFAULT_SELECTED_ITEMS: readonly ChannelDetailedTestItem[] = [
  'performance',
  'tool_call',
  'image',
]

export const MODALITY_ITEMS: readonly ChannelDetailedModalityItem[] = [
  'image',
  'pdf',
  'audio',
  'video',
]

// 值即 i18n 键，展示时须经 t() 翻译
export const ITEM_LABELS: Record<ChannelDetailedTestItem, string> = {
  performance: 'Streaming performance',
  tool_call: 'Tool calling',
  image: 'Image understanding',
  pdf: 'PDF document',
  audio: 'Audio input',
  video: 'Video Input',
}

const SELECTED_ITEMS_STORAGE_KEY = 'channels-detailed-test-items'

export function loadSelectedItems(): ChannelDetailedTestItem[] {
  try {
    const raw = localStorage.getItem(SELECTED_ITEMS_STORAGE_KEY)
    if (!raw) return [...DEFAULT_SELECTED_ITEMS]
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return [...DEFAULT_SELECTED_ITEMS]
    const items = DETAILED_TEST_ITEMS.filter((item) => parsed.includes(item))
    return items.length > 0 ? [...items] : [...DEFAULT_SELECTED_ITEMS]
  } catch {
    return [...DEFAULT_SELECTED_ITEMS]
  }
}

// 面板每次打开弹窗都会重新挂载，勾选状态需持久化；空选择不写入，避免下次无法运行
export function saveSelectedItems(items: ChannelDetailedTestItem[]) {
  try {
    localStorage.setItem(SELECTED_ITEMS_STORAGE_KEY, JSON.stringify(items))
  } catch {
    /* ignore */
  }
}

export function statusDisplay(
  status: ChannelDetailedTestStatus,
  t: Translate
): { label: string; variant: StatusBadgeProps['variant'] } {
  switch (status) {
    case 'passed':
      return { label: t('Passed'), variant: 'success' }
    case 'partial':
      return { label: t('Partially passed'), variant: 'warning' }
    case 'skipped':
      return { label: t('Skipped'), variant: 'neutral' }
    default:
      return { label: t('Failed'), variant: 'danger' }
  }
}

export function formatMilliseconds(value: number | null, t: Translate) {
  return value === null ? '-' : formatDuration(value, t)
}

// formatResponseTime 会把 0 渲染为“Not tested”（渠道列表的响应时间列语义）；
// 这里 0 表示耗时不可用，例如在建立中继信息前就失败，应显示为“-”
export function formatDuration(value: number, t: Translate) {
  return value > 0 ? formatResponseTime(value, t) : '-'
}

export function formatSpeed(value: number | null) {
  return value === null ? '-' : `${value.toFixed(2)} tokens/s`
}

export function formatArguments(value?: string) {
  if (!value) return ''
  try {
    return JSON.stringify(JSON.parse(value), null, 2)
  } catch {
    return value
  }
}

// 未勾选的子项以中性文案说明，而不是展示后端的英文原因
export function skippedMessage(
  failureReason: string | undefined,
  error: string | undefined,
  t: Translate
) {
  if (failureReason === 'not_selected') return t('Not selected')
  return error || t('Skipped')
}

export function modalityFailureHint(reason: string | undefined, t: Translate) {
  switch (reason) {
    case 'answer_mismatch':
      return t(
        'The request succeeded, but the answer does not contain the expected content. The media input may have been dropped or ignored.'
      )
    case 'truncated':
      return t(
        'The output was cut off by the max_tokens limit before the answer completed.'
      )
    case 'empty_response':
      return t('The response does not contain any text.')
    case 'upstream_error':
      return t(
        'The upstream rejected the request; the model or channel may not support this input type.'
      )
    default:
      return ''
  }
}
