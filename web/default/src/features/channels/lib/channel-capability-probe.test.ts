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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type {
  ChannelCapabilityContextStep,
  ChannelCapabilityProbeResult,
  ChannelCapabilityProbeStep,
} from '../types'
import {
  CAPABILITY_PROBE_ITEMS,
  buildCapabilityApplyModel,
  capabilityWriteTarget,
  describeApplyResults,
  loadCapabilityProbeItems,
  probeModelCapabilities,
  ruleCoverageLabel,
  ruleLabel,
  saveCapabilityProbeItems,
  searchContextLimit,
  snapNice,
  supportedEndpointTypes,
  type CapabilityModelResult,
} from './channel-capability-probe'

// 假上游：默认每 5 个字符记 1 个 token（与初始比例一致），超过上限时拒绝
const CHARS_PER_TOKEN = 5

type FakeUpstreamOptions = {
  limit: number
  // 上游真实的字符 / token 比例
  charsPerToken?: number
  // 拒绝时是否在报错里给出上限
  reportLimit?: boolean
  // 拒绝时是否在报错里给出本次 token 数
  reportTokens?: boolean
  // 接受时是否返回 usage 的 prompt_tokens
  usageTokens?: boolean
  // 超过该字符数时返回「请求体过大」
  bodyTooLargeAbove?: number
}

function createFakeUpstream(options: FakeUpstreamOptions) {
  const requested: number[] = []
  const charsPerToken = options.charsPerToken ?? CHARS_PER_TOKEN
  const request = async (promptChars: number) => {
    requested.push(promptChars)
    const tokens = Math.round(promptChars / charsPerToken)
    const step: ChannelCapabilityContextStep = {
      accepted: false,
      prompt_chars: promptChars,
      duration_ms: 10,
    }
    if (options.bodyTooLargeAbove && promptChars > options.bodyTooLargeAbove) {
      return {
        ...step,
        accepted: false,
        status_code: 413,
        inconclusive: true,
        message: 'request body too large',
      }
    }
    if (tokens <= options.limit) {
      return {
        ...step,
        accepted: true,
        prompt_tokens: options.usageTokens === false ? undefined : tokens,
      }
    }
    return {
      ...step,
      accepted: false,
      status_code: 400,
      reported_limit: options.reportLimit ? options.limit : undefined,
      reported_tokens: options.reportTokens === false ? undefined : tokens,
      message: 'maximum context length exceeded',
    }
  }
  return { request, requested }
}

describe('snapNice', () => {
  it.each([
    [131072, 131072],
    [131000, 131072],
    [199700, 200000],
    [200150, 200000],
    [200600, 201000],
    [199500, 199000],
    [128500, 128000],
    [127900, 128000],
    [1048576, 1048576],
    [1048500, 1048576],
    [1000400, 1000000],
    [32768, 32768],
    [16384, 16384],
    [8192, 8192],
    [150000, 150000],
    [12345, 12288],
    [999, 999],
  ])('aligns %d to %d', (value, expected) => {
    expect(snapNice(value)).toBe(expected)
  })
})

describe('searchContextLimit', () => {
  it('doubles, binary searches to one percent and aligns to a nice value', async () => {
    const upstream = createFakeUpstream({ limit: 200000 })
    const result = await searchContextLimit(upstream.request)
    expect(result.status).toBe('done')
    expect(result.source).toBe('binary_search')
    expect(result.value).toBe(200000)
    // 倍增阶段：16K → 32K → 64K → 128K 接受，256K 被拒
    const doubling = result.trace.filter((entry) => entry.stage === 'doubling')
    expect(doubling.map((entry) => entry.target)).toEqual([
      16384, 32768, 65536, 131072, 262144,
    ])
    expect(doubling.map((entry) => entry.accepted)).toEqual([
      true,
      true,
      true,
      true,
      false,
    ])
    // 确认请求命中对齐值
    const confirm = result.trace.filter((entry) => entry.stage === 'confirm')
    expect(confirm).toHaveLength(1)
    expect(confirm[0].target).toBe(200000)
    expect(confirm[0].accepted).toBe(true)
    // 所有被接受的请求都不超过真实上限，所有被拒的请求都超过真实上限
    for (const entry of result.trace) {
      if (entry.accepted) expect(entry.tokens).toBeLessThanOrEqual(200000)
      else expect(entry.tokens).toBeGreaterThan(200000)
    }
    expect(upstream.requested.length).toBe(result.trace.length)
  })

  it('adopts the limit reported in the error message', async () => {
    const upstream = createFakeUpstream({ limit: 128000, reportLimit: true })
    const result = await searchContextLimit(upstream.request)
    expect(result.value).toBe(128000)
    expect(result.source).toBe('error_message')
    expect(result.status).toBe('done')
    expect(result.trace).toHaveLength(4)
  })

  it('estimates conservatively when the upstream never reports token counts', async () => {
    const upstream = createFakeUpstream({
      limit: 131072,
      // 上游每 4 字符记 1 个 token，比初始比例更“费”token，只能靠估算
      charsPerToken: 4,
      usageTokens: false,
      reportTokens: false,
    })
    const result = await searchContextLimit(upstream.request)
    expect(result.status).toBe('done')
    expect(result.value).not.toBeNull()
    // 没有计数时结果只是估算：宁可低估，不能超过真实上限
    expect(result.value!).toBeLessThanOrEqual(131072)
    expect(result.value!).toBeGreaterThanOrEqual(131072 * 0.7)
    // 被接受的请求按上游真实比例折算都不超过上限
    for (const entry of result.trace) {
      if (entry.accepted) {
        expect(entry.chars / 4).toBeLessThanOrEqual(131072)
      }
    }
  })

  it('stops with the verified value when the request body is too large', async () => {
    const upstream = createFakeUpstream({
      limit: 200000,
      bodyTooLargeAbove: 300000,
    })
    const result = await searchContextLimit(upstream.request)
    expect(result.value).not.toBeNull()
    expect(result.value!).toBeLessThanOrEqual(60000)
    expect(result.error).toBe('request body too large')
    expect(result.trace.at(-1)?.inconclusive).toBe(true)
    expect(result.trace.at(-1)?.statusCode).toBe(413)
  })

  it('reports inconclusive when even the first request cannot be judged', async () => {
    const upstream = createFakeUpstream({
      limit: 200000,
      bodyTooLargeAbove: 1000,
    })
    const result = await searchContextLimit(upstream.request)
    expect(result.value).toBeNull()
    expect(result.status).toBe('inconclusive')
    expect(result.error).toBe('request body too large')
  })

  it('stops at the cap when every request is accepted', async () => {
    const upstream = createFakeUpstream({ limit: Number.POSITIVE_INFINITY })
    const result = await searchContextLimit(upstream.request)
    expect(result.value).toBeNull()
    expect(result.status).toBe('cap_reached')
    // 比例校准带来的舍入误差不超过几个 token
    expect(Math.abs(result.lowerBound - CONTEXT_CAP)).toBeLessThanOrEqual(2)
    expect(result.trace).toHaveLength(7)
    expect(result.trace.at(-1)?.target).toBe(CONTEXT_CAP)
  })

  it('handles a model smaller than the first probe', async () => {
    const upstream = createFakeUpstream({ limit: 8000 })
    const result = await searchContextLimit(upstream.request)
    expect(result.value).toBeLessThanOrEqual(8000)
    expect(result.value!).toBeGreaterThanOrEqual(8000 * 0.98)
    expect(result.status).toBe('done')
  })

  it('never requests more chars than the backend limit when the ratio is large', async () => {
    // 上游每 12 个字符才记 1 个 token：探测上限 1,048,576 token 需要约 1,258 万字符，
    // 请求长度被截断到后端的 8,000,000 字符上限，并按实际到达的 token 数报告下界
    const upstream = createFakeUpstream({
      limit: Number.POSITIVE_INFINITY,
      charsPerToken: 12,
    })
    const result = await searchContextLimit(upstream.request)
    expect(Math.max(...upstream.requested)).toBe(8000000)
    expect(result.status).toBe('cap_reached')
    expect(Math.abs(result.lowerBound - 8000000 / 12)).toBeLessThanOrEqual(2)
  })

  it('keeps the binary search exact when the ratio is at the clamp', async () => {
    // 比例 12 不被钳制：二分每次都能到达目标 token 数，精确收敛而不是重复同一请求
    const upstream = createFakeUpstream({
      limit: 100000,
      charsPerToken: 12,
    })
    const result = await searchContextLimit(upstream.request)
    expect(result.status).toBe('done')
    expect(result.value).toBe(100000)
    const binaryTargets = result.trace
      .filter((entry) => entry.stage === 'binary')
      .map((entry) => entry.target)
    expect(new Set(binaryTargets).size).toBe(binaryTargets.length)
  })

  it('stops instead of repeating a request when the ratio exceeds the clamp', async () => {
    // 比例被钳制到 12 后，请求实际到达的 token 数只有目标的 12/40：
    // 二分不会原地打转，确认请求带不够 token 也不算确认，结果保守且不超过真实上限
    for (const limit of [100000, 5000000]) {
      const upstream = createFakeUpstream({ limit, charsPerToken: 40 })
      const result = await searchContextLimit(upstream.request)
      expect(Math.max(...upstream.requested)).toBeLessThanOrEqual(8000000)
      expect(upstream.requested.length).toBeLessThanOrEqual(9)
      for (const entry of result.trace) {
        if (entry.accepted) {
          expect(entry.chars / 40).toBeLessThanOrEqual(limit)
        }
      }
      if (limit === 100000) {
        expect(result.status).toBe('done')
        expect(result.value).toBeLessThanOrEqual(limit)
        expect(result.value).toBeGreaterThanOrEqual(limit * 0.7)
      } else {
        expect(result.status).toBe('cap_reached')
        expect(result.lowerBound).toBeLessThanOrEqual(limit)
      }
    }
  })

  it('stops immediately when aborted', async () => {
    const controller = new AbortController()
    const upstream = createFakeUpstream({ limit: 200000 })
    const request = vi.fn(async (chars: number) => {
      controller.abort()
      return upstream.request(chars)
    })
    await expect(
      searchContextLimit(request, { signal: controller.signal })
    ).rejects.toThrow()
    expect(request).toHaveBeenCalledTimes(1)
  })

  it('reports every request before it is sent', async () => {
    const upstream = createFakeUpstream({ limit: 200000 })
    const started: Array<[string, number]> = []
    const result = await searchContextLimit(upstream.request, {
      onProbe: (stage, target) => started.push([stage, target]),
    })
    // 发出前的报告与最终轨迹一一对应
    expect(started).toEqual(
      result.trace.map((entry) => [entry.stage, entry.target])
    )
  })

  it('reports the in-flight request before it completes', async () => {
    let resolve!: (step: ChannelCapabilityContextStep) => void
    const pending = new Promise<ChannelCapabilityContextStep>((res) => {
      resolve = res
    })
    const onProbe = vi.fn()
    const run = searchContextLimit(() => pending, { onProbe })
    await Promise.resolve()
    // 大请求可能持续数十秒：发出后立即报告目标，不必等响应
    expect(onProbe).toHaveBeenCalledTimes(1)
    expect(onProbe).toHaveBeenCalledWith('doubling', 16384)

    resolve({
      accepted: true,
      prompt_chars: 81920,
      prompt_tokens: 16384,
      duration_ms: 1,
    })
    await run
    expect(onProbe).toHaveBeenLastCalledWith('doubling', 1048576)
  })
})

const CONTEXT_CAP = 1048576

describe('probeModelCapabilities', () => {
  function probeResult(
    overrides: Partial<ChannelCapabilityProbeResult>
  ): ChannelCapabilityProbeResult {
    return { model: 'm', kind: 'metadata', duration_ms: 1, ...overrides }
  }

  it('adopts upstream hints and skips the corresponding searches', async () => {
    const kinds: string[] = []
    const request = async (step: ChannelCapabilityProbeStep) => {
      kinds.push(step.kind)
      switch (step.kind) {
        case 'metadata':
          return probeResult({
            kind: 'metadata',
            metadata: {
              hints: { context_length: 200000, max_output_tokens: 8192 },
            },
          })
        case 'endpoint':
          return probeResult({
            kind: 'endpoint',
            endpoints: [
              { type: 'openai', status: 'supported', duration_ms: 1 },
              {
                type: 'tts',
                status: 'unsupported',
                status_code: 404,
                duration_ms: 1,
              },
            ],
          })
        case 'modality':
          return probeResult({
            kind: 'modality',
            modality: {
              item: step.item ?? 'image',
              supported: true,
              status: 'passed',
              duration_ms: 1,
            },
          })
        case 'reasoning':
          return probeResult({
            kind: 'reasoning',
            reasoning: {
              levels: [],
              options: ['low', 'high'],
              confidence: 'verified',
            },
          })
        default:
          throw new Error(`unexpected step ${step.kind}`)
      }
    }
    const updates: Array<{ progress: unknown }> = []
    const result = await probeModelCapabilities(
      CAPABILITY_PROBE_ITEMS,
      request,
      {
        onUpdate: (_result, progress) => updates.push({ progress }),
      }
    )
    expect(kinds).toEqual([
      'metadata',
      'endpoint',
      'modality',
      'modality',
      'reasoning',
    ])
    expect(result.context).toMatchObject({
      value: 200000,
      source: 'upstream_metadata',
    })
    expect(result.maxOutput).toMatchObject({
      value: 8192,
      source: 'upstream_metadata',
    })
    expect(result.image?.supported).toBe(true)
    expect(result.video?.supported).toBe(true)
    expect(result.reasoning?.options).toEqual(['low', 'high'])
    expect(supportedEndpointTypes(result.endpoints)).toEqual(['openai'])
    // 多模态的两次请求分别报告子项；执行顺序与探测项顺序一致
    expect(
      updates
        .map(
          (update) =>
            (update.progress as { modalityItem?: string })?.modalityItem
        )
        .filter((item): item is string => Boolean(item))
    ).toEqual(['image', 'video'])
    expect(
      updates
        .map((update) => (update.progress as { item?: string })?.item)
        .filter((item): item is string => Boolean(item))
    ).toEqual(['metadata', 'endpoints', 'modality', 'modality', 'reasoning'])
  })

  it('records step failures and keeps going', async () => {
    const request = async (step: ChannelCapabilityProbeStep) => {
      if (step.kind === 'metadata')
        throw new Error('upstream /models unavailable')
      if (step.kind === 'endpoint') throw new Error('boom')
      if (step.kind === 'modality') {
        return probeResult({
          kind: 'modality',
          modality: {
            item: step.item ?? 'image',
            supported: false,
            status: 'failed',
            duration_ms: 1,
          },
        })
      }
      return probeResult({
        kind: step.kind as ChannelCapabilityProbeResult['kind'],
        reasoning: { levels: [], options: null, confidence: 'uncertain' },
        max_output: { value: null, trace: [] },
      })
    }
    const result = await probeModelCapabilities(
      ['metadata', 'endpoints', 'modality', 'reasoning', 'max_output'],
      request,
      {
        onUpdate: () => {},
        errorMessage: (caught) => (caught as Error).message,
      }
    )
    expect(result.metadataError).toBe('upstream /models unavailable')
    expect(result.endpointsError).toBe('boom')
    expect(result.image?.supported).toBe(false)
    expect(result.reasoning?.confidence).toBe('uncertain')
    expect(result.maxOutput).toEqual({ value: null, trace: [] })
  })

  it('throws immediately when aborted', async () => {
    const controller = new AbortController()
    const request = vi.fn(async () => {
      controller.abort()
      return probeResult({ kind: 'metadata' })
    })
    await expect(
      probeModelCapabilities(['metadata', 'endpoints'], request, {
        signal: controller.signal,
        onUpdate: () => {},
      })
    ).rejects.toThrow()
    expect(request).toHaveBeenCalledTimes(1)
  })
})

describe('buildCapabilityApplyModel', () => {
  it('only includes fields with evidence', () => {
    const result: CapabilityModelResult = {
      metadata: null,
      metadataError: null,
      context: {
        value: 128000,
        source: 'binary_search',
        lowerBound: 0,
        status: 'done',
        trace: [],
      },
      maxOutputError: null,
      maxOutput: {
        value: 0,
        source: undefined,
        lower_bound: 0,
        trace: [],
      },
      image: {
        item: 'image',
        supported: false,
        status: 'failed',
        duration_ms: 1,
      },
      video: null,
      modalityError: null,
      // 证据不足：不写入
      reasoning: { levels: [], options: null, confidence: 'uncertain' },
      reasoningError: null,
      endpoints: [
        { type: 'openai', status: 'supported', duration_ms: 1 },
        { type: 'tts', status: 'inconclusive', duration_ms: 1 },
      ],
      endpointsError: null,
      upstreamModel: 'upstream',
    }
    expect(buildCapabilityApplyModel('m', result)).toEqual({
      model_name: 'm',
      create_if_missing: true,
      target: 'auto',
      fields: {
        context_length: 128000,
        support_image_input: false,
        endpoints: ['openai'],
      },
    })
  })

  it('passes the chosen write target through and always allows creating', () => {
    const result = {
      reasoning: { levels: [], options: [], confidence: 'none' as const },
    }
    expect(buildCapabilityApplyModel('m', result)).toEqual({
      model_name: 'm',
      create_if_missing: true,
      target: 'auto',
      fields: { reasoning_options: [] },
    })
    expect(buildCapabilityApplyModel('m', result, 'rule')).toMatchObject({
      target: 'rule',
      create_if_missing: true,
    })
    expect(buildCapabilityApplyModel('m', result, 'exact')).toMatchObject({
      target: 'exact',
    })
  })

  it('returns null when nothing can be written', () => {
    expect(buildCapabilityApplyModel('m', undefined)).toBeNull()
    expect(buildCapabilityApplyModel('m', { metadata: null })).toBeNull()
  })
})

describe('capabilityWriteTarget', () => {
  const rule = (onlyThis: boolean) => ({
    id: 7,
    model_name: 'gpt-',
    name_rule: 1,
    matched_models: onlyThis ? ['gpt-a'] : ['gpt-a', 'gpt-b'],
    only_this: onlyThis,
  })

  it('prefers the exact record, then a rule that only covers this model', () => {
    // 元数据还没探测出来：不做判断
    expect(capabilityWriteTarget({ metadata: null })).toBeNull()
    expect(capabilityWriteTarget(undefined)).toBeNull()
    expect(
      capabilityWriteTarget({
        metadata: { hints: { context_length: 0, max_output_tokens: 0 } },
      })
    ).toBe('create')
    expect(
      capabilityWriteTarget({
        metadata: {
          hints: { context_length: 0, max_output_tokens: 0 },
          rule: rule(true),
        },
      })
    ).toBe('rule')
    // 覆盖多个模型的规则需要用户选择
    expect(
      capabilityWriteTarget({
        metadata: {
          hints: { context_length: 0, max_output_tokens: 0 },
          rule: rule(false),
        },
      })
    ).toBe('choice')
    expect(
      capabilityWriteTarget({
        metadata: {
          hints: { context_length: 0, max_output_tokens: 0 },
          existing: {
            id: 1,
            context_length: 0,
            max_output_tokens: 0,
            support_image_input: false,
            support_video_input: false,
            reasoning_options: [],
            endpoints: [],
            status: 1,
            sync_official: 1,
          },
          rule: rule(false),
        },
      })
    ).toBe('exact')
  })

  it('labels the rule kind and its coverage', () => {
    const t = (key: string) => key
    expect(ruleLabel(rule(true), t)).toBe('Prefix gpt-')
    expect(ruleLabel({ ...rule(true), name_rule: 3 }, t)).toBe('Suffix gpt-')
    expect(ruleLabel({ ...rule(true), name_rule: 2 }, t)).toBe('Contains gpt-')
    expect(
      ruleCoverageLabel(
        rule(false),
        (key, options) => `${key}|${JSON.stringify(options)}`
      )
    ).toBe(
      'Matches {{count}} models: {{models}}|{"count":2,"models":"gpt-a, gpt-b"}'
    )
  })
})

describe('describeApplyResults', () => {
  it('counts rule updates separately from record updates', () => {
    const t = (key: string, options?: Record<string, unknown>) =>
      options ? `${key}|${options.count}` : key
    expect(
      describeApplyResults(
        [
          { model_name: 'a', action: 'updated', target: 'rule' },
          { model_name: 'b', action: 'updated', target: 'exact' },
          { model_name: 'c', action: 'created', target: 'exact' },
          { model_name: 'd', action: 'error', target: 'rule' },
        ],
        t
      )
    ).toBe(
      '{{count}} created|1 · {{count}} updated|2 · {{count}} rules updated|1 · {{count}} failed|1'
    )
    expect(describeApplyResults([], t)).toBe('')
  })

  it('does not count an unchanged rule as updated', () => {
    const t = (key: string, options?: Record<string, unknown>) =>
      options ? `${key}|${options.count}` : key
    expect(
      describeApplyResults(
        [
          { model_name: 'a', action: 'unchanged', target: 'rule' },
          { model_name: 'b', action: 'unchanged', target: 'exact' },
        ],
        t
      )
    ).toBe('{{count}} unchanged|2')
  })
})

describe('capability probe item persistence', () => {
  beforeEach(() => {
    localStorage.clear()
  })
  afterEach(() => {
    localStorage.clear()
  })

  it('defaults to every item and persists the selection in item order', () => {
    expect(loadCapabilityProbeItems()).toEqual([...CAPABILITY_PROBE_ITEMS])
    saveCapabilityProbeItems(['context', 'metadata'])
    expect(loadCapabilityProbeItems()).toEqual(['metadata', 'context'])
  })

  it('falls back to defaults for an empty or invalid selection', () => {
    saveCapabilityProbeItems([])
    expect(loadCapabilityProbeItems()).toEqual([...CAPABILITY_PROBE_ITEMS])
    localStorage.setItem('channels-capability-probe-items', '{bad json')
    expect(loadCapabilityProbeItems()).toEqual([...CAPABILITY_PROBE_ITEMS])
  })
})
