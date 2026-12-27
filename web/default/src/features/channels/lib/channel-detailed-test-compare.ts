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
import type {
  ChannelDetailedTestItem,
  ChannelDetailedTestResult,
  ChannelDetailedTestStatus,
} from '../types'
import {
  ITEM_LABELS,
  MODALITY_ITEMS,
  type Translate,
} from './channel-detailed-test'

/** 对比模式下单个模型的执行状态 */
export type CompareModelEntry =
  // 已加入本次对比、尚未开始
  | { state: 'pending' }
  | { state: 'running' }
  | { state: 'done'; result: ChannelDetailedTestResult }
  // 请求本身失败（网络 / 服务端错误），没有可展示的详细结果
  | { state: 'error'; error: string }
  // 取消后未执行
  | { state: 'canceled' }

export type CompareEntries = Record<string, CompareModelEntry>

/** 状态行对应的子结果摘要 */
export type CompareItemSummary = {
  status: ChannelDetailedTestStatus
  error?: string
  failureReason?: string
  // 0 表示耗时不可用，不展示
  durationMs: number
}

export type CompareRow =
  // 分组标题行
  | { id: string; kind: 'group'; label: string }
  // 状态行：状态徽标 + 耗时（或未通过的原因）
  | {
      id: string
      kind: 'item'
      label: string
      item: (result: ChannelDetailedTestResult) => CompareItemSummary
      // 耗时参与最优值高亮的方向；省略表示不高亮
      best?: 'min' | 'max'
    }
  // 数值行
  | {
      id: string
      kind: 'metric'
      label: string
      format: 'duration' | 'speed' | 'count'
      value: (result: ChannelDetailedTestResult) => number | null
      best?: 'min' | 'max'
    }

// 0 表示不可用（例如请求在建立中继信息前就失败），按“无值”处理
function toPositiveOrNull(value: number): number | null {
  return value > 0 ? value : null
}

/**
 * buildCompareRows 生成对比表的行：指标为行、模型为列。
 * 只为勾选的子项生成行，未勾选的子项不占表格空间。
 */
export function buildCompareRows(
  items: readonly ChannelDetailedTestItem[],
  t: Translate
): CompareRow[] {
  const selected = new Set(items)
  const rows: CompareRow[] = [
    {
      id: 'overall',
      kind: 'item',
      label: t('Overall'),
      best: 'min',
      item: (result) => ({
        status: result.status,
        durationMs: result.total_duration_ms,
      }),
    },
  ]
  if (selected.has('performance')) {
    rows.push(
      {
        id: 'performance-group',
        kind: 'group',
        label: t('Streaming performance'),
      },
      {
        id: 'performance',
        kind: 'item',
        label: t('Status'),
        item: (result) => ({
          status: result.performance.status,
          error: result.performance.error,
          failureReason: result.performance.failure_reason,
          durationMs: 0,
        }),
      },
      {
        id: 'first-token',
        kind: 'metric',
        label: t('Time to first token (TTFT)'),
        format: 'duration',
        best: 'min',
        value: (result) => result.performance.first_token_ms,
      },
      {
        id: 'prefill-speed',
        kind: 'metric',
        label: t('Prefill speed (estimated)'),
        format: 'speed',
        best: 'max',
        value: (result) => result.performance.prefill_tokens_per_second,
      },
      {
        id: 'decode-speed',
        kind: 'metric',
        label: t('Decode speed (estimated)'),
        format: 'speed',
        best: 'max',
        value: (result) => result.performance.decode_tokens_per_second,
      },
      {
        id: 'generation-time',
        kind: 'metric',
        label: t('Generation time'),
        format: 'duration',
        value: (result) => result.performance.generation_ms,
      },
      {
        id: 'performance-total-time',
        kind: 'metric',
        label: t('Total time'),
        format: 'duration',
        value: (result) =>
          toPositiveOrNull(result.performance.total_duration_ms),
      },
      {
        id: 'prompt-tokens',
        kind: 'metric',
        label: t('Prompt tokens'),
        format: 'count',
        value: (result) => toPositiveOrNull(result.performance.prompt_tokens),
      },
      {
        id: 'completion-tokens',
        kind: 'metric',
        label: t('Completion tokens'),
        format: 'count',
        value: (result) =>
          toPositiveOrNull(result.performance.completion_tokens),
      }
    )
  }
  if (selected.has('tool_call')) {
    rows.push({
      id: 'tool-call',
      kind: 'item',
      label: t('Tool calling'),
      item: (result) => ({
        status: result.tool_call.status,
        error: result.tool_call.error,
        failureReason: result.tool_call.failure_reason,
        durationMs: result.tool_call.duration_ms,
      }),
    })
  }
  const modalityItems = MODALITY_ITEMS.filter((item) => selected.has(item))
  if (modalityItems.length > 0) {
    rows.push({
      id: 'multimodal-group',
      kind: 'group',
      label: t('Multimodal input'),
    })
    for (const item of modalityItems) {
      rows.push({
        id: item,
        kind: 'item',
        label: t(ITEM_LABELS[item]),
        item: (result) => {
          // 旧版本后端不返回 multimodal 字段
          const summary = result.multimodal?.[item]
          if (!summary) {
            return {
              status: 'skipped',
              failureReason: 'unsupported_endpoint',
              durationMs: 0,
            }
          }
          return {
            status: summary.status,
            error: summary.error,
            failureReason: summary.failure_reason,
            durationMs: summary.duration_ms,
          }
        },
      })
    }
  }
  return rows
}

/** 某一行里可参与最优值比较的数值；不可比较（未通过 / 无值）时为 null */
export function getComparableValue(
  row: CompareRow,
  result: ChannelDetailedTestResult
): number | null {
  if (row.kind === 'item') {
    const summary = row.item(result)
    if (summary.status !== 'passed' && summary.status !== 'partial') {
      return null
    }
    return toPositiveOrNull(summary.durationMs)
  }
  if (row.kind === 'metric') {
    const value = row.value(result)
    return value === null ? null : toPositiveOrNull(value)
  }
  return null
}

/**
 * 找出某一行里最优值所在的模型（并列时全部返回）。
 * 可比较的模型不足两个时不高亮：单独一个值谈不上“最优”。
 */
export function findBestModels(
  models: readonly string[],
  entries: CompareEntries,
  row: CompareRow,
  direction: 'min' | 'max'
): string[] {
  let bestValue: number | null = null
  let bestModels: string[] = []
  let comparable = 0
  for (const model of models) {
    const entry = entries[model]
    if (entry?.state !== 'done') continue
    const value = getComparableValue(row, entry.result)
    if (value === null) continue
    comparable += 1
    if (
      bestValue === null ||
      (direction === 'min' ? value < bestValue : value > bestValue)
    ) {
      bestValue = value
      bestModels = [model]
    } else if (value === bestValue) {
      bestModels.push(model)
    }
  }
  return comparable >= 2 ? bestModels : []
}

/** 按候选顺序排列选中的模型，保证执行顺序与表格列顺序稳定（与勾选先后无关） */
export function orderSelectedModels(
  selected: readonly string[],
  candidates: readonly string[]
): string[] {
  const selectedSet = new Set(selected)
  return candidates.filter((model) => selectedSet.has(model))
}

export function createPendingEntries(
  models: readonly string[]
): CompareEntries {
  const entries: CompareEntries = {}
  for (const model of models) {
    entries[model] = { state: 'pending' }
  }
  return entries
}

/** 取消后把尚未完成的模型标记为已取消；已完成的结果保留 */
export function cancelPendingEntries(entries: CompareEntries): CompareEntries {
  const next: CompareEntries = {}
  for (const [model, entry] of Object.entries(entries)) {
    next[model] =
      entry.state === 'pending' || entry.state === 'running'
        ? { state: 'canceled' }
        : entry
  }
  return next
}

/** 从请求异常中提取展示用的错误信息（优先服务端返回的 message） */
export function getErrorMessage(caught: unknown, fallback: string): string {
  const apiError = caught as {
    response?: { data?: { message?: string } }
    message?: string
  } | null
  return apiError?.response?.data?.message || apiError?.message || fallback
}

export type ModelCompareRequest = (
  model: string,
  signal: AbortSignal
) => Promise<ChannelDetailedTestResult>

export type ModelCompareOptions = {
  signal: AbortSignal
  // 把请求抛出的异常转换为展示用的错误信息
  errorMessage: (caught: unknown) => string
  onModelStart?: (model: string) => void
  onModelDone?: (model: string, result: ChannelDetailedTestResult) => void
  onModelError?: (model: string, error: string) => void
}

/**
 * 依次对每个模型执行详细测试：前一个模型结束后才开始下一个。
 * 单个模型失败只记录该模型的错误，不中断后续模型；
 * signal 中止（取消）后立即返回，尚未开始的模型不再执行，
 * 正在执行的模型也不记为失败。
 */
export async function runModelComparison(
  models: readonly string[],
  request: ModelCompareRequest,
  options: ModelCompareOptions
): Promise<void> {
  for (const model of models) {
    if (options.signal.aborted) return
    options.onModelStart?.(model)

    let result: ChannelDetailedTestResult | null = null
    let error: string | null = null
    try {
      result = await request(model, options.signal)
    } catch (caught: unknown) {
      // 取消导致的中止不是测试失败
      if (options.signal.aborted) return
      error = options.errorMessage(caught)
    }

    if (result !== null) {
      options.onModelDone?.(model, result)
    } else if (error !== null) {
      options.onModelError?.(model, error)
    }
  }
}
