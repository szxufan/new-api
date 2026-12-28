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
import { formatNumber } from '@/lib/format'
import type {
  ChannelCapabilityApplyAction,
  ChannelCapabilityApplyFields,
  ChannelCapabilityApplyModel,
  ChannelCapabilityApplyResult,
  ChannelCapabilityApplyTarget,
  ChannelCapabilityContextStep,
  ChannelCapabilityEndpointResult,
  ChannelCapabilityEndpointStatus,
  ChannelCapabilityLimitResult,
  ChannelCapabilityMatchedRule,
  ChannelCapabilityMetadataResult,
  ChannelCapabilityModalityResult,
  ChannelCapabilityProbeResult,
  ChannelCapabilityProbeStep,
  ChannelCapabilityReasoningResult,
  ChannelCapabilitySource,
} from '../types'
import type { Translate } from './channel-detailed-test'
import { getErrorMessage } from './channel-detailed-test-compare'

/** 探测项，顺序即执行顺序（最贵的上下文探测放在最后） */
export type CapabilityProbeItem =
  | 'metadata'
  | 'endpoints'
  | 'modality'
  | 'reasoning'
  | 'max_output'
  | 'context'

export const CAPABILITY_PROBE_ITEMS: readonly CapabilityProbeItem[] = [
  'metadata',
  'endpoints',
  'modality',
  'reasoning',
  'max_output',
  'context',
]

// 上下文探测默认开启，运行前有确认弹窗说明费用
export const DEFAULT_CAPABILITY_PROBE_ITEMS: readonly CapabilityProbeItem[] = [
  ...CAPABILITY_PROBE_ITEMS,
]

// 值即 i18n 键，展示时须经 t() 翻译
export const CAPABILITY_PROBE_ITEM_LABELS: Record<CapabilityProbeItem, string> =
  {
    metadata: 'Upstream model metadata',
    endpoints: 'Endpoints',
    modality: 'Image and video input',
    reasoning: 'Reasoning effort',
    max_output: 'Max output tokens',
    context: 'Context length',
  }

// 与后端 capabilityProbeEndpointTypes 一致；openai-video 没有测试请求体，不探测
export const CAPABILITY_PROBE_ENDPOINT_TYPES: readonly string[] = [
  'openai',
  'openai-response',
  'anthropic',
  'gemini',
  'embeddings',
  'jina-rerank',
  'image-generation',
  'tts',
  'asr',
  'systemone',
  'web-search',
  'web-fetch',
  'realtime',
  'openai-response-compact',
]

// 探测成功会产生真实费用的端点，运行前确认弹窗中列明
export const COSTED_PROBE_ENDPOINT_TYPES: readonly string[] = [
  'image-generation',
  'tts',
  'web-search',
  'web-fetch',
]

// 候选推理等级，按强度排序
export const CAPABILITY_REASONING_LEVELS: readonly string[] = [
  'none',
  'minimal',
  'low',
  'medium',
  'high',
  'xhigh',
  'max',
]

const SELECTED_ITEMS_STORAGE_KEY = 'channels-capability-probe-items'

export function loadCapabilityProbeItems(): CapabilityProbeItem[] {
  try {
    const raw = localStorage.getItem(SELECTED_ITEMS_STORAGE_KEY)
    if (!raw) return [...DEFAULT_CAPABILITY_PROBE_ITEMS]
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return [...DEFAULT_CAPABILITY_PROBE_ITEMS]
    const items = CAPABILITY_PROBE_ITEMS.filter((item) => parsed.includes(item))
    return items.length > 0 ? [...items] : [...DEFAULT_CAPABILITY_PROBE_ITEMS]
  } catch {
    return [...DEFAULT_CAPABILITY_PROBE_ITEMS]
  }
}

// 面板每次打开弹窗都会重新挂载，勾选状态需持久化；空选择不写入，避免下次无法运行
export function saveCapabilityProbeItems(items: CapabilityProbeItem[]) {
  try {
    if (items.length > 0) {
      localStorage.setItem(SELECTED_ITEMS_STORAGE_KEY, JSON.stringify(items))
    } else {
      localStorage.removeItem(SELECTED_ITEMS_STORAGE_KEY)
    }
  } catch {
    // 存储不可用时忽略
  }
}

// ---- 上下文上限搜索 ----

// 起始 16K token，倍增到 1M（1024 × 1024）为止；二分收敛到 1% 精度
export const CONTEXT_PROBE_START_TOKENS = 16384
export const CONTEXT_PROBE_CAP_TOKENS = 1048576
export const CAPABILITY_PROBE_PRECISION = 0.01
// 单次请求耗时达到该值后不再倍增：下一档的耗时会翻倍，很可能超过后端单次请求的 90 秒超时，
// 改为固定步长增长，每步只比上一次多一点点
export const CONTEXT_PROBE_SLOW_RESPONSE_MS = 30000
// 慢响应后每步增加的 token 数（触发时已验证值更小则按已验证值走，避免一步跨得比倍增还大）
export const CONTEXT_PROBE_FIXED_STEP_TOKENS = 32768
// 报错里解析出的上限至少要达到这个量级，才认为是上限而不是状态码等杂讯
export const MIN_CONTEXT_LIMIT = 1000
// 字符 → token 的初始比例（探测用的英文填充文本约 5 字符 / token）。
// 偏大只会低估上限（更安全）；上游返回 usage 后会按实际计数校准
export const DEFAULT_CHARS_PER_TOKEN = 5
function abortError() {
  return new DOMException('Aborted', 'AbortError')
}

const MIN_CHARS_PER_TOKEN = 2
const MAX_CHARS_PER_TOKEN = 12
// 与后端 capabilityContextMaxChars 对齐：单次请求的提示词长度上限。
// 不靠收紧比例来满足它（比例一旦被压低，请求实际到达的 token 数会低于目标，二分就失准了），
// 而是在生成请求长度时截断到此上限
const MAX_PROBE_CHARS = 8000000

// doubling 倍增、fixed 慢响应后的固定步长增长、binary 二分、confirm 对齐值确认
export type ContextTraceStage = 'doubling' | 'fixed' | 'binary' | 'confirm'

/** 搜索过程中的一次请求记录 */
export interface ContextTraceEntry {
  stage: ContextTraceStage
  // 本次请求的目标 token 数
  target: number
  chars: number
  accepted: boolean
  // 该请求折算的 token 数（优先取上游计数）
  tokens: number
  reportedLimit: number | null
  // 失败原因不是上下文超限（请求体过大、限流、网络错误）
  inconclusive?: boolean
  statusCode?: number
  message?: string
  durationMs: number
}

export type ContextSearchStatus = 'done' | 'inconclusive' | 'cap_reached'

export interface ContextSearchResult {
  /** null 表示未能确定上限 */
  value: number | null
  source: ChannelCapabilitySource | null
  /** 已验证可用的最小值；确定上限后为 0 */
  lowerBound: number
  status: ContextSearchStatus
  error?: string
  trace: ContextTraceEntry[]
}

export type ContextProbeRequest = (
  promptChars: number
) => Promise<ChannelCapabilityContextStep>

export interface ContextSearchOptions {
  signal?: AbortSignal
  // 每次请求发出前回调阶段与目标，调用方即可显示在飞的请求
  onProbe?: (stage: ContextTraceStage, target: number) => void
  // 每次请求后回调最新的轨迹与当前阶段
  onTrace?: (trace: ContextTraceEntry[], stage: ContextTraceStage) => void
  // 把请求抛出的异常转换为展示用的错误信息
  errorMessage?: (caught: unknown) => string
}

function isPowerOfTwo(value: number): boolean {
  return value > 0 && (value & (value - 1)) === 0
}

/**
 * 在 1% 精度内把数值对齐到最接近的 1024 或 1000 的整数倍，还原二分只能逼近的真实上限。
 * 两种整数倍都在 1% 以内时优先取更常见的形态：2 的幂次 × 1024，其次 1000 的整数倍，
 * 最后取距离最近者；距离相同取较小值；没有候选在 1% 以内时保留原值。与后端 snapNice 一致。
 */
export function snapNice(value: number): number {
  if (value < 1000) return value
  const tolerance = Math.ceil(value * CAPABILITY_PROBE_PRECISION)
  const candidates: Array<{ value: number; distance: number; rank: number }> =
    []
  const consider = (aligned: number, rank: number) => {
    if (aligned <= 0) return
    const distance = Math.abs(aligned - value)
    if (distance > tolerance) return
    const existing = candidates.find((candidate) => candidate.value === aligned)
    if (existing) {
      // 同一个值可能同时是两种整数倍，保留更好的形态
      existing.rank = Math.min(existing.rank, rank)
      return
    }
    candidates.push({ value: aligned, distance, rank })
  }
  for (const base of [1024, 1000]) {
    const quotient = Math.floor(value / base)
    for (const factor of [quotient - 1, quotient, quotient + 1]) {
      if (factor <= 0) continue
      let rank = 2
      if (base === 1000) {
        rank = 1
      } else if (isPowerOfTwo(factor)) {
        rank = 0
      }
      consider(factor * base, rank)
    }
  }
  if (candidates.length === 0) return value
  candidates.sort((a, b) => {
    if (a.rank !== b.rank) return a.rank - b.rank
    if (a.distance !== b.distance) return a.distance - b.distance
    return a.value - b.value
  })
  return candidates[0].value
}

function clampCharsPerToken(ratio: number): number {
  return Math.min(MAX_CHARS_PER_TOKEN, Math.max(MIN_CHARS_PER_TOKEN, ratio))
}

// 一次请求折算的 token 数：优先取上游计数，否则按字符比例估算
function stepTokens(
  step: ChannelCapabilityContextStep,
  charsPerToken: number
): number {
  const known = step.accepted ? step.prompt_tokens : step.reported_tokens
  if (known && known > 0) return known
  return Math.max(1, Math.round(step.prompt_chars / charsPerToken))
}

function nextCharsPerToken(
  current: number,
  step: ChannelCapabilityContextStep
): number {
  const known = step.accepted ? step.prompt_tokens : step.reported_tokens
  if (!known || known <= 0 || step.prompt_chars <= 0) return current
  return clampCharsPerToken(step.prompt_chars / known)
}

function charsForTokens(tokens: number, charsPerToken: number): number {
  return Math.max(1024, Math.round(tokens * charsPerToken))
}

/**
 * 上下文上限搜索：倍增（16K → 1M；某次响应耗时达到慢响应阈值后不再倍增，改为固定步长增长）→
 * 被拒报错含上限则直接采用 → 在最后接受值与首个拒绝值之间二分到 1% 精度 →
 * 对齐到 1024 / 1000 的整数倍 → 对齐值高于已验证值时再发一次确认请求。
 * 失败原因不是上下文超限（请求体过大、限流、网络错误、超时）时停止搜索并保留已验证值。
 */
export async function searchContextLimit(
  request: ContextProbeRequest,
  options: ContextSearchOptions = {}
): Promise<ContextSearchResult> {
  const signal = options.signal
  const trace: ContextTraceEntry[] = []
  let charsPerToken = DEFAULT_CHARS_PER_TOKEN
  // 已验证可用的 token 数
  let lowerBound = 0
  // 首个被拒请求的 token 数（倍增阶段只会经 break 退出，届时必然已赋值）
  let rejected: number

  const probe = async (
    stage: ContextTraceStage,
    target: number
  ): Promise<ContextTraceEntry> => {
    // 中止后不再发起请求，也不再把中途的响应计入结果
    if (signal?.aborted) throw abortError()
    const chars = Math.min(
      charsForTokens(target, charsPerToken),
      MAX_PROBE_CHARS
    )
    // 大请求可能持续数十秒，先报告目标让调用方显示进度
    options.onProbe?.(stage, target)
    let step: ChannelCapabilityContextStep
    try {
      step = await request(chars)
    } catch (caught: unknown) {
      if (signal?.aborted) throw caught
      step = {
        accepted: false,
        prompt_chars: chars,
        inconclusive: true,
        message: options.errorMessage
          ? options.errorMessage(caught)
          : getErrorMessage(caught, 'Context probe request failed'),
        duration_ms: 0,
      }
    }
    if (signal?.aborted) throw abortError()
    const entry: ContextTraceEntry = {
      stage,
      target,
      chars,
      accepted: step.accepted,
      tokens: stepTokens(step, charsPerToken),
      reportedLimit:
        step.reported_limit && step.reported_limit >= MIN_CONTEXT_LIMIT
          ? step.reported_limit
          : null,
      inconclusive: !step.accepted && Boolean(step.inconclusive),
      statusCode: step.status_code,
      message: step.message,
      durationMs: step.duration_ms,
    }
    trace.push(entry)
    charsPerToken = nextCharsPerToken(charsPerToken, step)
    options.onTrace?.(trace, stage)
    return entry
  }

  const finish = (value: number, source: ChannelCapabilitySource) => {
    const result: ContextSearchResult = {
      value,
      source,
      lowerBound: 0,
      status: 'done',
      trace,
    }
    return result
  }
  const stopInconclusive = (error?: string): ContextSearchResult => {
    if (lowerBound > 0) {
      return { ...finish(lowerBound, 'binary_search'), error }
    }
    return {
      value: null,
      source: null,
      lowerBound: 0,
      status: 'inconclusive',
      error,
      trace,
    }
  }

  // ① 倍增；某次耗时达到慢响应阈值后改为固定步长增长（阶段记为 fixed）
  let target = CONTEXT_PROBE_START_TOKENS
  // 0 表示仍在倍增阶段；大于 0 表示已切换为固定步长
  let fixedStep = 0
  for (;;) {
    const probed = Math.min(target, CONTEXT_PROBE_CAP_TOKENS)
    const entry = await probe(fixedStep > 0 ? 'fixed' : 'doubling', probed)
    if (entry.inconclusive) return stopInconclusive(entry.message)
    if (entry.accepted) {
      lowerBound = Math.max(lowerBound, entry.tokens)
      if (probed >= CONTEXT_PROBE_CAP_TOKENS) {
        // 直到探测上限都被接受：上下文不低于 1M，不再继续
        return {
          value: null,
          source: null,
          lowerBound,
          status: 'cap_reached',
          trace,
        }
      }
      if (
        fixedStep === 0 &&
        entry.durationMs >= CONTEXT_PROBE_SLOW_RESPONSE_MS
      ) {
        fixedStep = Math.min(CONTEXT_PROBE_FIXED_STEP_TOKENS, probed)
      }
      target = probed + (fixedStep > 0 ? fixedStep : probed)
      continue
    }
    // 被拒：报错里给出了上限就直接采用
    if (entry.reportedLimit && entry.reportedLimit > lowerBound) {
      return finish(entry.reportedLimit, 'error_message')
    }
    rejected = entry.tokens
    break
  }

  // ② 二分
  while (
    rejected > lowerBound &&
    rejected - lowerBound > CAPABILITY_PROBE_PRECISION * Math.max(lowerBound, 1)
  ) {
    const mid = Math.floor((lowerBound + rejected) / 2)
    if (mid <= lowerBound) break
    const entry = await probe('binary', mid)
    if (entry.inconclusive) return stopInconclusive(entry.message)
    if (entry.accepted) {
      // 请求实际到达的 token 数没有超过已验证值（比例被钳制、请求长度触顶或上游计数偏差）：
      // 继续二分只会重复同一个请求，以已验证值收尾
      if (entry.tokens <= lowerBound) break
      lowerBound = entry.tokens
      continue
    }
    if (
      entry.reportedLimit &&
      entry.reportedLimit > lowerBound &&
      entry.reportedLimit <= entry.tokens
    ) {
      return finish(entry.reportedLimit, 'error_message')
    }
    rejected = Math.min(rejected, entry.tokens)
  }

  // ③ 对齐到 1024 / 1000 的整数倍；对齐值高于已验证值时再发一次确认请求
  const estimate = Math.floor(lowerBound + (rejected - lowerBound) / 2)
  const snapped = snapNice(estimate)
  if (rejected > lowerBound && snapped > lowerBound && snapped < rejected) {
    const entry = await probe('confirm', snapped)
    // 请求必须确实带上了 snapped 个 token 才算确认；比例被钳制时实际到达的 token 数会偏少
    if (
      !entry.inconclusive &&
      entry.accepted &&
      entry.tokens >= snapped * (1 - CAPABILITY_PROBE_PRECISION)
    ) {
      return finish(snapped, 'binary_search')
    }
  }
  if (lowerBound > 0) return finish(lowerBound, 'binary_search')
  return {
    value: null,
    source: null,
    lowerBound: 0,
    status: 'inconclusive',
    trace,
  }
}

// ---- 单个模型的探测编排 ----

export type CapabilityProbeRequest = (
  step: ChannelCapabilityProbeStep
) => Promise<ChannelCapabilityProbeResult>

/** 单个模型各探测项的结果；null 表示该项未探测 */
export interface CapabilityModelResult {
  metadata: ChannelCapabilityMetadataResult | null
  metadataError: string | null
  context: ContextSearchResult | null
  maxOutput: ChannelCapabilityLimitResult | null
  maxOutputError: string | null
  image: ChannelCapabilityModalityResult | null
  video: ChannelCapabilityModalityResult | null
  modalityError: string | null
  reasoning: ChannelCapabilityReasoningResult | null
  reasoningError: string | null
  endpoints: ChannelCapabilityEndpointResult[] | null
  endpointsError: string | null
  upstreamModel: string | null
}

export type CapabilityProgress = {
  item: CapabilityProbeItem
  // 上下文搜索的阶段与目标
  stage?: ContextTraceStage
  target?: number
  // 多模态探测的子项
  modalityItem?: 'image' | 'video'
}

export type CapabilityModelEntry =
  | { state: 'pending' }
  | {
      state: 'running'
      progress: CapabilityProgress | null
      result: Partial<CapabilityModelResult>
    }
  | { state: 'done'; result: CapabilityModelResult }
  | { state: 'error'; error: string }
  | { state: 'canceled' }

export type CapabilityEntries = Record<string, CapabilityModelEntry>

export function createPendingCapabilityEntries(
  models: readonly string[]
): CapabilityEntries {
  const entries: CapabilityEntries = {}
  for (const model of models) {
    entries[model] = { state: 'pending' }
  }
  return entries
}

/** 取消后把尚未完成的模型标记为已取消；已完成的结果保留 */
export function cancelPendingCapabilityEntries(
  entries: CapabilityEntries
): CapabilityEntries {
  const next: CapabilityEntries = {}
  for (const [model, entry] of Object.entries(entries)) {
    next[model] =
      entry.state === 'pending' || entry.state === 'running'
        ? { state: 'canceled' }
        : entry
  }
  return next
}

function createEmptyResult(): CapabilityModelResult {
  return {
    metadata: null,
    metadataError: null,
    context: null,
    maxOutput: null,
    maxOutputError: null,
    image: null,
    video: null,
    modalityError: null,
    reasoning: null,
    reasoningError: null,
    endpoints: null,
    endpointsError: null,
    upstreamModel: null,
  }
}

export interface ProbeModelOptions {
  signal?: AbortSignal
  // 每个步骤前后回调最新结果；探测中途失败不抛出，只记录到对应项
  onUpdate: (
    result: Partial<CapabilityModelResult>,
    progress: CapabilityProgress | null
  ) => void
  // 把请求抛出的异常转换为展示用的错误信息；fallbackKey 为未取到服务端信息时的文案键
  errorMessage?: (caught: unknown, fallbackKey: string) => string
}

// 各步骤失败时的默认文案（i18n 键）
const PROBE_ERROR_KEYS: Partial<Record<CapabilityProbeItem, string>> = {
  metadata: 'Upstream metadata probe failed',
  endpoints: 'Endpoint probe failed',
  modality: 'Modality probe failed',
  reasoning: 'Reasoning probe failed',
  max_output: 'Max output probe failed',
}

/**
 * 依次对单个模型执行勾选的探测项。上游元数据已给出的上限直接采用，不再搜索；
 * 某一步失败只记录错误并继续后续步骤，signal 中止时立即抛出。
 */
export async function probeModelCapabilities(
  items: readonly CapabilityProbeItem[],
  request: CapabilityProbeRequest,
  options: ProbeModelOptions
): Promise<CapabilityModelResult> {
  const signal = options.signal
  const result = createEmptyResult()
  const update = (progress: CapabilityProgress | null) => {
    if (signal?.aborted) return
    options.onUpdate({ ...result }, progress)
  }
  const describeError = (caught: unknown, fallbackKey: string) =>
    options.errorMessage
      ? options.errorMessage(caught, fallbackKey)
      : getErrorMessage(caught, fallbackKey)

  const call = async (
    item: CapabilityProbeItem,
    step: ChannelCapabilityProbeStep,
    progress?: CapabilityProgress
  ): Promise<ChannelCapabilityProbeResult | null> => {
    if (signal?.aborted) return null
    update(progress ?? { item })
    try {
      const data = await request(step)
      if (!result.upstreamModel && data.upstream_model) {
        result.upstreamModel = data.upstream_model
      }
      return data
    } catch (caught: unknown) {
      if (signal?.aborted) throw caught
      const message = describeError(
        caught,
        PROBE_ERROR_KEYS[item] ?? 'Probe failed'
      )
      switch (item) {
        case 'metadata':
          result.metadataError = message
          break
        case 'modality':
          result.modalityError = message
          break
        case 'reasoning':
          result.reasoningError = message
          break
        case 'max_output':
          result.maxOutputError = message
          break
        case 'endpoints':
          result.endpointsError = message
          break
        default:
          break
      }
      return null
    }
  }

  const selected = new Set(items)

  if (selected.has('metadata')) {
    const data = await call('metadata', { kind: 'metadata' })
    if (signal?.aborted) throw abortError()
    if (data?.metadata) {
      result.metadata = data.metadata
      // 上游元数据直接给出上限：采用并跳过对应搜索
      if (data.metadata.hints.context_length > 0) {
        result.context = {
          value: data.metadata.hints.context_length,
          source: 'upstream_metadata',
          lowerBound: 0,
          status: 'done',
          trace: [],
        }
      }
      if (data.metadata.hints.max_output_tokens > 0) {
        result.maxOutput = {
          value: data.metadata.hints.max_output_tokens,
          source: 'upstream_metadata',
          lower_bound: 0,
          trace: [],
        }
      }
    }
    update(null)
  }

  if (selected.has('endpoints')) {
    const data = await call('endpoints', { kind: 'endpoint' })
    if (signal?.aborted) throw abortError()
    result.endpoints = data?.endpoints ?? null
    update(null)
  }

  if (selected.has('modality')) {
    const image = await call(
      'modality',
      { kind: 'modality', item: 'image' },
      { item: 'modality', modalityItem: 'image' }
    )
    if (signal?.aborted) throw abortError()
    result.image = image?.modality ?? null
    const video = await call(
      'modality',
      { kind: 'modality', item: 'video' },
      { item: 'modality', modalityItem: 'video' }
    )
    if (signal?.aborted) throw abortError()
    result.video = video?.modality ?? null
    update(null)
  }

  if (selected.has('reasoning')) {
    const data = await call('reasoning', { kind: 'reasoning' })
    if (signal?.aborted) throw abortError()
    result.reasoning = data?.reasoning ?? null
    update(null)
  }

  if (selected.has('max_output') && result.maxOutput === null) {
    const data = await call('max_output', { kind: 'max_output' })
    if (signal?.aborted) throw abortError()
    result.maxOutput = data?.max_output ?? null
    update(null)
  }

  if (selected.has('context') && result.context === null) {
    result.context = await searchContextLimit(
      async (promptChars) => {
        const data = await request({
          kind: 'context',
          prompt_chars: promptChars,
        })
        if (!data.context) {
          throw new Error('Context probe returned no data')
        }
        return data.context
      },
      {
        signal,
        errorMessage: options.errorMessage
          ? (caught) =>
              options.errorMessage!(caught, 'Context probe request failed')
          : undefined,
        onProbe: (stage, target) => update({ item: 'context', stage, target }),
      }
    )
    if (signal?.aborted) throw abortError()
  }

  update(null)
  return result
}

// ---- 一键写入 ----

export function supportedEndpointTypes(
  endpoints: ChannelCapabilityEndpointResult[] | null | undefined
): string[] {
  if (!endpoints) return []
  return endpoints
    .filter((endpoint) => endpoint.status === 'supported')
    .map((endpoint) => endpoint.type)
}

/** 多模态探测的结论：通过即支持；明确失败视为不支持；端点不适用等情况无法判断 */
export type ModalityConclusion = 'supported' | 'unsupported' | 'unknown'

export function modalityConclusion(
  modality: ChannelCapabilityModalityResult | null | undefined
): ModalityConclusion {
  if (!modality) return 'unknown'
  if (modality.supported || modality.status === 'passed') return 'supported'
  // 答案不符、输出被截断、上游拒绝都归为失败；skipped 表示端点不支持该类输入
  return modality.status === 'failed' ? 'unsupported' : 'unknown'
}

/**
 * 把探测结果转换成写入载荷：只包含有结论的字段。
 * 推理等级仅在「有证据」或「模型拒绝 reasoning_effort」时写入；端点只并入探测通过的。
 * 没有任何可写字段时返回 null。
 */
export function buildCapabilityApplyFields(
  result: Partial<CapabilityModelResult> | undefined
): ChannelCapabilityApplyFields | null {
  if (!result) return null
  const fields: ChannelCapabilityApplyFields = {}
  if (result.context?.value && result.context.value > 0) {
    fields.context_length = result.context.value
  }
  if (result.maxOutput?.value && result.maxOutput.value > 0) {
    fields.max_output_tokens = result.maxOutput.value
  }
  if (modalityConclusion(result.image) !== 'unknown') {
    fields.support_image_input =
      modalityConclusion(result.image) === 'supported'
  }
  if (modalityConclusion(result.video) !== 'unknown') {
    fields.support_video_input =
      modalityConclusion(result.video) === 'supported'
  }
  if (result.reasoning?.confidence === 'verified') {
    fields.reasoning_options = result.reasoning.options ?? []
  } else if (result.reasoning?.confidence === 'none') {
    fields.reasoning_options = []
  }
  const supported = supportedEndpointTypes(result.endpoints)
  if (supported.length > 0) fields.endpoints = supported
  return Object.keys(fields).length > 0 ? fields : null
}

export function buildCapabilityApplyModel(
  model: string,
  result: Partial<CapabilityModelResult> | undefined,
  target: ChannelCapabilityApplyTarget = 'auto'
): ChannelCapabilityApplyModel | null {
  const fields = buildCapabilityApplyFields(result)
  if (!fields) return null
  // 没有精确记录时一律允许新建：写到规则还是精确记录由 target 决定
  return { model_name: model, create_if_missing: true, target, fields }
}

/** 模型写入时会命中的记录：已有精确记录 / 只覆盖本模型的规则 / 覆盖多个模型的规则 / 需要新建 */
export type CapabilityWriteTarget = 'exact' | 'rule' | 'choice' | 'create'

/**
 * 根据探测到的元数据判断写入去向：
 * 有精确记录 → 更新它；没有精确记录但命中规则且规则只覆盖本模型 → 更新规则；
 * 规则覆盖多个模型 → 需要用户选择（更新规则还是新建）；都没有 → 新建精确记录。
 * 元数据尚未探测出来时返回 null。
 */
export function capabilityWriteTarget(
  result: Partial<CapabilityModelResult> | undefined
): CapabilityWriteTarget | null {
  const metadata = result?.metadata
  if (!metadata) return null
  if (metadata.existing) return 'exact'
  if (metadata.rule) return metadata.rule.only_this ? 'rule' : 'choice'
  return 'create'
}

/** 规则匹配类型的名称：与后端 NameRule 一致（1 前缀、2 包含、3 后缀） */
export function ruleKindLabel(nameRule: number, t: Translate): string {
  switch (nameRule) {
    case 1:
      return t('Prefix')
    case 2:
      return t('Contains')
    case 3:
      return t('Suffix')
    default:
      return t('Exact')
  }
}

/** 规则的展示文本，例如「前缀 gpt-4o」 */
export function ruleLabel(
  rule: ChannelCapabilityMatchedRule,
  t: Translate
): string {
  return `${ruleKindLabel(rule.name_rule, t)} ${rule.model_name}`
}

/** 规则覆盖范围的展示文本，例如「覆盖 3 个模型：gpt-a、gpt-b、gpt-c」 */
export function ruleCoverageLabel(
  rule: ChannelCapabilityMatchedRule,
  t: TranslateWithParams
): string {
  return t('Matches {{count}} models: {{models}}', {
    count: rule.matched_models.length,
    models: rule.matched_models.join(', '),
  })
}

export function countApplyFields(
  fields: ChannelCapabilityApplyFields | null
): number {
  if (!fields) return 0
  return Object.keys(fields).length
}

export function formatProbeValue(value: number | null | undefined): string {
  if (!value || value <= 0) return '-'
  return formatNumber(value)
}

export type ProbeValueSource = ChannelCapabilitySource | 'none' | 'uncertain'

export function sourceLabel(source: ProbeValueSource | null, t: Translate) {
  switch (source) {
    case 'upstream_metadata':
      return t('Upstream metadata')
    case 'error_message':
      return t('Error message')
    case 'binary_search':
      return t('Binary search')
    case 'functional_test':
      return t('Functional test')
    case 'none':
      return t('No reasoning levels')
    case 'uncertain':
      return t('Inconclusive')
    default:
      return ''
  }
}

// ---- 展示文案 ----

/** 状态徽标的样式，取值与 StatusBadge 的 variant 一致 */
export type CapabilityBadgeVariant =
  | 'success'
  | 'neutral'
  | 'info'
  | 'warning'
  | 'danger'

export interface CapabilityBadge {
  label: string
  variant: CapabilityBadgeVariant
}

// 上下文搜索各阶段的名称（i18n 键）
export const CONTEXT_STAGE_LABELS: Record<ContextTraceStage, string> = {
  doubling: 'Doubling',
  fixed: 'Fixed step',
  binary: 'Binary search',
  confirm: 'Confirm',
}

/** 当前探测进度的文案，例如「上下文长度 · 倍增 131,072」 */
export function formatProbeProgress(
  progress: CapabilityProgress | null,
  t: Translate
): string {
  if (!progress) return ''
  const item = t(CAPABILITY_PROBE_ITEM_LABELS[progress.item])
  if (progress.item === 'context' && progress.stage) {
    return `${item} · ${t(CONTEXT_STAGE_LABELS[progress.stage])} ${formatProbeValue(progress.target ?? 0)}`
  }
  if (progress.item === 'modality' && progress.modalityItem) {
    return `${item} · ${progress.modalityItem === 'image' ? t('Image input') : t('Video input')}`
  }
  return item
}

/** 端点探测状态的展示文案 */
export function endpointStatusLabel(
  status: ChannelCapabilityEndpointStatus,
  t: Translate
): string {
  if (status === 'supported') return t('Supported')
  if (status === 'inconclusive') return t('Inconclusive')
  return t('Not supported')
}

export function modalityBadge(
  modality: ChannelCapabilityModalityResult | null | undefined,
  t: Translate
): CapabilityBadge | null {
  switch (modalityConclusion(modality)) {
    case 'supported':
      return { label: t('Supported'), variant: 'success' }
    case 'unsupported':
      return { label: t('Not supported'), variant: 'neutral' }
    default:
      return modality ? { label: t('Inconclusive'), variant: 'warning' } : null
  }
}

export function applyActionBadge(
  action: ChannelCapabilityApplyAction,
  t: Translate
): CapabilityBadge {
  switch (action) {
    case 'created':
      return { label: t('Metadata created'), variant: 'success' }
    case 'updated':
      return { label: t('Metadata updated'), variant: 'success' }
    case 'unchanged':
      return { label: t('No changes'), variant: 'neutral' }
    case 'skipped':
      return { label: t('Skipped'), variant: 'warning' }
    default:
      return { label: t('Write failed'), variant: 'danger' }
  }
}

type TranslateWithParams = (
  key: string,
  options?: Record<string, unknown>
) => string

/** 写入结果的汇总文案，例如「2 updated · 1 unchanged」 */
export function describeApplyResults(
  results: ChannelCapabilityApplyResult[],
  t: TranslateWithParams
): string {
  const counts: Record<ChannelCapabilityApplyAction, number> = {
    created: 0,
    updated: 0,
    unchanged: 0,
    skipped: 0,
    error: 0,
  }
  for (const result of results) counts[result.action] += 1
  // 规则没有变化（unchanged）时不算更新，与表格徽标保持一致
  const ruleUpdated = results.filter(
    (result) => result.target === 'rule' && result.action === 'updated'
  ).length
  const parts: string[] = []
  if (counts.created > 0) {
    parts.push(t('{{count}} created', { count: counts.created }))
  }
  if (counts.updated > 0) {
    parts.push(t('{{count}} updated', { count: counts.updated }))
  }
  if (ruleUpdated > 0) {
    parts.push(t('{{count}} rules updated', { count: ruleUpdated }))
  }
  if (counts.unchanged > 0) {
    parts.push(t('{{count}} unchanged', { count: counts.unchanged }))
  }
  if (counts.skipped > 0) {
    parts.push(t('{{count}} skipped', { count: counts.skipped }))
  }
  if (counts.error > 0) {
    parts.push(t('{{count}} failed', { count: counts.error }))
  }
  return parts.join(' · ')
}
