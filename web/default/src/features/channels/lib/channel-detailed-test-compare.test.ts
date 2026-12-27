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
import { describe, expect, it, vi } from 'vitest'
import type {
  ChannelDetailedPerformanceResult,
  ChannelDetailedTestResult,
} from '../types'
import {
  buildCompareRows,
  cancelPendingEntries,
  createPendingEntries,
  findBestModels,
  getErrorMessage,
  orderSelectedModels,
  runModelComparison,
  type CompareEntries,
} from './channel-detailed-test-compare'

const identity = (key: string) => key

function result(
  overrides: Partial<ChannelDetailedTestResult> = {}
): ChannelDetailedTestResult {
  return {
    model: 'model',
    status: 'passed',
    total_duration_ms: 1000,
    performance: {
      status: 'passed',
      first_event_ms: 10,
      first_token_ms: 100,
      generation_ms: 500,
      total_duration_ms: 600,
      prompt_tokens: 1000,
      completion_tokens: 50,
      prefill_tokens_per_second: 100,
      decode_tokens_per_second: 100,
      usage_source: 'adapter',
    },
    tool_call: {
      status: 'passed',
      duration_ms: 300,
      expected_function: 'get_current_weather',
      arguments_valid: true,
    },
    ...overrides,
  }
}

// 等待已 resolve 的请求的后续逻辑（下一个模型开始）执行完毕
const flush = () => new Promise<void>((resolve) => setTimeout(resolve, 0))

describe('runModelComparison', () => {
  it('runs models one after another, starting each only after the previous one settles', async () => {
    const events: string[] = []
    const gates = new Map<string, (value: ChannelDetailedTestResult) => void>()
    const request = vi.fn((model: string) => {
      events.push(`start ${model}`)
      return new Promise<ChannelDetailedTestResult>((resolve) => {
        gates.set(model, resolve)
      })
    })
    const done: string[] = []

    const promise = runModelComparison(['a', 'b', 'c'], request, {
      signal: new AbortController().signal,
      errorMessage: (caught) => String(caught),
      onModelDone: (model) => done.push(model),
    })

    expect(events).toEqual(['start a'])
    gates.get('a')!(result())
    await flush()
    expect(events).toEqual(['start a', 'start b'])
    gates.get('b')!(result())
    await flush()
    expect(events).toEqual(['start a', 'start b', 'start c'])
    gates.get('c')!(result())
    await promise

    expect(done).toEqual(['a', 'b', 'c'])
  })

  it('records a failed model and continues with the remaining models', async () => {
    const request = vi.fn(async (model: string) => {
      if (model === 'b') throw new Error('boom')
      return result()
    })
    const done: string[] = []
    const errors: Array<[string, string]> = []

    await runModelComparison(['a', 'b', 'c'], request, {
      signal: new AbortController().signal,
      errorMessage: (caught) => (caught as Error).message,
      onModelDone: (model) => done.push(model),
      onModelError: (model, error) => errors.push([model, error]),
    })

    expect(request).toHaveBeenCalledTimes(3)
    expect(done).toEqual(['a', 'c'])
    expect(errors).toEqual([['b', 'boom']])
  })

  it('stops on abort without reporting the in-flight model as failed', async () => {
    const controller = new AbortController()
    const started: string[] = []
    const request = vi.fn(async (model: string) => {
      started.push(model)
      controller.abort()
      throw new Error('canceled')
    })
    const onModelError = vi.fn()

    await runModelComparison(['a', 'b'], request, {
      signal: controller.signal,
      errorMessage: (caught) => (caught as Error).message,
      onModelError,
    })

    expect(started).toEqual(['a'])
    expect(onModelError).not.toHaveBeenCalled()
  })

  it('does not send any request when the signal is already aborted', async () => {
    const controller = new AbortController()
    controller.abort()
    const request = vi.fn()

    await runModelComparison(['a', 'b'], request, {
      signal: controller.signal,
      errorMessage: (caught) => String(caught),
    })

    expect(request).not.toHaveBeenCalled()
  })
})

describe('orderSelectedModels', () => {
  it('follows the candidate order regardless of the selection order', () => {
    expect(orderSelectedModels(['c', 'a'], ['a', 'b', 'c', 'd'])).toEqual([
      'a',
      'c',
    ])
  })

  it('drops models that are no longer available', () => {
    expect(orderSelectedModels(['a', 'removed'], ['a', 'b'])).toEqual(['a'])
  })
})

describe('createPendingEntries / cancelPendingEntries', () => {
  it('creates a pending entry for every model', () => {
    expect(createPendingEntries(['a', 'b'])).toEqual({
      a: { state: 'pending' },
      b: { state: 'pending' },
    })
  })

  it('marks pending and running models as canceled while keeping finished ones', () => {
    const entries: CompareEntries = {
      a: { state: 'done', result: result() },
      b: { state: 'running' },
      c: { state: 'pending' },
      d: { state: 'error', error: 'boom' },
    }
    const canceled = cancelPendingEntries(entries)
    expect(canceled.a).toBe(entries.a)
    expect(canceled.b).toEqual({ state: 'canceled' })
    expect(canceled.c).toEqual({ state: 'canceled' })
    expect(canceled.d).toBe(entries.d)
  })
})

describe('getErrorMessage', () => {
  it('prefers the server message, then the error message, then the fallback', () => {
    expect(
      getErrorMessage(
        { response: { data: { message: 'server said no' } }, message: 'x' },
        'fallback'
      )
    ).toBe('server said no')
    expect(getErrorMessage(new Error('network down'), 'fallback')).toBe(
      'network down'
    )
    expect(getErrorMessage({}, 'fallback')).toBe('fallback')
  })
})

describe('buildCompareRows', () => {
  it('always starts with the overall row and only adds rows for selected items', () => {
    const rows = buildCompareRows(['performance'], identity)
    expect(rows[0]).toMatchObject({ id: 'overall', kind: 'item' })
    expect(rows.map((row) => row.id)).toEqual([
      'overall',
      'performance-group',
      'performance',
      'first-token',
      'prefill-speed',
      'decode-speed',
      'generation-time',
      'performance-total-time',
      'prompt-tokens',
      'completion-tokens',
    ])
    expect(
      buildCompareRows(['tool_call', 'pdf'], identity).map((row) => row.id)
    ).toEqual(['overall', 'tool-call', 'multimodal-group', 'pdf'])
  })

  it('marks the rows that take part in best-value highlighting', () => {
    const rows = buildCompareRows(['performance'], identity)
    const directionById = Object.fromEntries(
      rows
        .filter((row) => row.kind !== 'group')
        .map((row) => [row.id, row.best])
    )
    expect(directionById).toMatchObject({
      overall: 'min',
      'first-token': 'min',
      'prefill-speed': 'max',
      'decode-speed': 'max',
      // 生成耗时取决于输出长度，不参与高亮
      'generation-time': undefined,
      'prompt-tokens': undefined,
    })
  })

  it('reads every modality item from the optional multimodal payload', () => {
    const rows = buildCompareRows(['image', 'video'], identity)
    const video = rows.find((row) => row.id === 'video')
    expect(video?.kind).toBe('item')
    if (video?.kind !== 'item') throw new Error('expected an item row')
    // 旧版本后端不返回 multimodal 字段：按“不适用、已跳过”展示
    expect(video.item(result())).toEqual({
      status: 'skipped',
      failureReason: 'unsupported_endpoint',
      durationMs: 0,
    })
    expect(
      video.item({
        ...result(),
        multimodal: {
          image: { status: 'passed', duration_ms: 1 },
          pdf: { status: 'passed', duration_ms: 1 },
          audio: { status: 'passed', duration_ms: 1 },
          video: { status: 'failed', duration_ms: 5, error: 'no video' },
        },
      })
    ).toEqual({ status: 'failed', durationMs: 5, error: 'no video' })
  })
})

describe('findBestModels', () => {
  const rows = buildCompareRows(['performance'], identity)
  const firstToken = rows.find((row) => row.id === 'first-token')!
  const decodeSpeed = rows.find((row) => row.id === 'decode-speed')!

  type EntryOverrides = Partial<
    Omit<ChannelDetailedTestResult, 'performance'>
  > & {
    // 性能指标允许只覆盖参与比较的字段
    performance?: Partial<ChannelDetailedPerformanceResult>
  }

  function entry(overrides: EntryOverrides = {}): CompareEntries[number] {
    const base = result()
    return {
      state: 'done',
      result: {
        ...base,
        ...overrides,
        performance: { ...base.performance, ...overrides.performance },
      },
    }
  }

  it('picks the lowest value for min rows and the highest for max rows', () => {
    const entries: CompareEntries = {
      a: entry({
        performance: { first_token_ms: 200, decode_tokens_per_second: 50 },
      }),
      b: entry({
        performance: { first_token_ms: 100, decode_tokens_per_second: 120 },
      }),
    }
    expect(findBestModels(['a', 'b'], entries, firstToken, 'min')).toEqual([
      'b',
    ])
    expect(findBestModels(['a', 'b'], entries, decodeSpeed, 'max')).toEqual([
      'b',
    ])
  })

  it('returns every model when the best value is tied', () => {
    const entries: CompareEntries = {
      a: entry({ performance: { first_token_ms: 100 } }),
      b: entry({ performance: { first_token_ms: 100 } }),
    }
    expect(findBestModels(['a', 'b'], entries, firstToken, 'min')).toEqual([
      'a',
      'b',
    ])
  })

  it('does not highlight when fewer than two models are comparable', () => {
    // 一个模型未完成、一个模型没有值，只剩一个可比较的模型
    const entries: CompareEntries = {
      a: { state: 'running' },
      b: entry({ performance: { first_token_ms: null } }),
      c: entry({ performance: { first_token_ms: 100 } }),
    }
    expect(findBestModels(['a', 'b', 'c'], entries, firstToken, 'min')).toEqual(
      []
    )
  })

  it('ignores models whose overall status is not passed', () => {
    const overall = rows.find((row) => row.id === 'overall')!
    const entries: CompareEntries = {
      a: entry({ status: 'failed', total_duration_ms: 10 }),
      b: entry({ status: 'partial', total_duration_ms: 900 }),
      c: entry({ status: 'passed', total_duration_ms: 800 }),
    }
    expect(findBestModels(['a', 'b', 'c'], entries, overall, 'min')).toEqual([
      'c',
    ])
  })
})
