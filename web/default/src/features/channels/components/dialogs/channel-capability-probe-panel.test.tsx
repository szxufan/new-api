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
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { formatNumber } from '@/lib/format'
import { modelsQueryKeys } from '@/features/models/lib/query-keys'
import { applyChannelCapability, probeChannelCapability } from '../../api'
import type {
  ChannelCapabilityProbeResponse,
  ChannelCapabilityProbeStep,
} from '../../types'
import { ChannelCapabilityProbePanel } from './channel-capability-probe-panel'

// 支持插值：按钮与进度文案带有 {{count}} / {{model}} 等变量
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      Object.entries(options ?? {}).reduce(
        (text, [name, value]) => text.replaceAll(`{{${name}}}`, String(value)),
        key
      ),
  }),
}))

vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => false }))

vi.mock('../../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api')>()
  return {
    ...actual,
    probeChannelCapability: vi.fn(),
    applyChannelCapability: vi.fn(),
  }
})

const mockToast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }))
vi.mock('sonner', () => ({ toast: mockToast }))

const mockedProbe = vi.mocked(probeChannelCapability)
const mockedApply = vi.mocked(applyChannelCapability)

type ProbeCall = Parameters<typeof probeChannelCapability>[1]

// 假上游：上下文上限 100K token，每 5 个字符记 1 个 token，被拒时在报错里给出上限
const CONTEXT_LIMIT_TOKENS = 100000
const CHARS_PER_TOKEN = 5
const CONTEXT_LIMIT_MESSAGE = `maximum context length is ${CONTEXT_LIMIT_TOKENS} tokens`

const EXISTING_META = {
  id: 11,
  context_length: 0,
  max_output_tokens: 0,
  support_image_input: false,
  support_video_input: false,
  reasoning_options: [],
  endpoints: [],
  status: 1,
  sync_official: 1,
}

function stepResponse(
  model: string,
  step: ChannelCapabilityProbeStep
): ChannelCapabilityProbeResponse {
  const base = { model, upstream_model: `upstream/${model}`, duration_ms: 1 }
  switch (step.kind) {
    case 'metadata':
      return {
        success: true,
        data: {
          ...base,
          kind: 'metadata',
          // 上游元数据给出最大输出；上下文未给出
          metadata: {
            hints: { context_length: 0, max_output_tokens: 8192 },
            existing: model === 'gpt-4o' ? EXISTING_META : undefined,
            // 没有精确记录的模型：命中的规则要么只覆盖本模型，要么同时覆盖另一个模型
            rule:
              model === 'gpt-rule-solo'
                ? {
                    id: 21,
                    model_name: 'gpt-rule-solo',
                    name_rule: 1,
                    matched_models: [model],
                    only_this: true,
                  }
                : model === 'gpt-rule-shared'
                  ? {
                      id: 22,
                      model_name: 'gpt-rule-',
                      name_rule: 1,
                      matched_models: [model, 'gpt-rule-other'],
                      only_this: false,
                    }
                  : undefined,
          },
        },
      }
    case 'endpoint':
      return {
        success: true,
        data: {
          ...base,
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
        },
      }
    case 'modality':
      return {
        success: true,
        data: {
          ...base,
          kind: 'modality',
          modality: {
            item: step.item ?? 'image',
            supported: step.item === 'image',
            status: step.item === 'image' ? 'passed' : 'failed',
            duration_ms: 1,
          },
        },
      }
    case 'reasoning':
      return {
        success: true,
        data: {
          ...base,
          kind: 'reasoning',
          reasoning: {
            levels: [
              { level: 'low', accepted: true, reasoning_tokens: 12 },
              { level: 'high', accepted: true, reasoning_tokens: 40 },
            ],
            options: ['low', 'high'],
            confidence: 'verified',
          },
        },
      }
    case 'max_output':
      return {
        success: true,
        data: {
          ...base,
          kind: 'max_output',
          max_output: { value: null, lower_bound: 0, trace: [] },
        },
      }
    default: {
      const promptChars = step.prompt_chars ?? 0
      const accepted = promptChars / CHARS_PER_TOKEN <= CONTEXT_LIMIT_TOKENS
      return {
        success: true,
        data: {
          ...base,
          kind: 'context',
          context: accepted
            ? {
                accepted: true,
                prompt_chars: promptChars,
                prompt_tokens: promptChars / CHARS_PER_TOKEN,
                duration_ms: 1,
              }
            : {
                accepted: false,
                prompt_chars: promptChars,
                status_code: 400,
                reported_limit: CONTEXT_LIMIT_TOKENS,
                duration_ms: 1,
                message: CONTEXT_LIMIT_MESSAGE,
              },
        },
      }
    }
  }
}

// 全部勾选时的请求顺序：元数据给出最大输出后不再搜索，上下文在首个被拒请求的报错里拿到上限
const ALL_ITEM_KINDS = [
  'metadata',
  'endpoint',
  'modality',
  'modality',
  'reasoning',
  'context',
  'context',
  'context',
  'context',
] as const

function mockUpstream() {
  mockedProbe.mockImplementation(async (_id, data: ProbeCall) =>
    stepResponse(data.model ?? '', data.step)
  )
}

const kinds = () => mockedProbe.mock.calls.map(([, data]) => data.step.kind)

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => {
    resolve = res
  })
  return { promise, resolve }
}

function renderPanel({
  models = ['gpt-4o-mini'],
  endpointType = 'auto',
  onRunningChange,
}: {
  models?: string[]
  endpointType?: string
  onRunningChange?: (running: boolean) => void
} = {}) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const view = render(
    <QueryClientProvider client={queryClient}>
      <ChannelCapabilityProbePanel
        key='open'
        channelId={7}
        modelOptions={models}
        defaultModel={models[0] ?? ''}
        endpointType={endpointType}
        onRunningChange={onRunningChange}
      />
    </QueryClientProvider>
  )
  return { ...view, invalidate }
}

// 数据行（跳过表头）
const dataRows = () => screen.getAllByRole('row').slice(1)

// 打开确认弹窗并开始探测
async function startProbe(label: string) {
  fireEvent.click(screen.getByRole('button', { name: label }))
  fireEvent.click(await screen.findByRole('button', { name: 'Start probe' }))
}

describe('ChannelCapabilityProbePanel', () => {
  beforeAll(() => {
    // cmdk 在选中项变化时调用 scrollIntoView，jsdom 未实现
    Element.prototype.scrollIntoView = vi.fn()
  })

  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.removeItem('channels-capability-probe-items')
  })

  it('asks for confirmation before sending real requests', async () => {
    mockUpstream()
    renderPanel()

    fireEvent.click(screen.getByRole('button', { name: 'Probe 1 model' }))
    expect(
      await screen.findByText('Start capability probe?')
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        /^Probe 1 models with these items: Upstream model metadata, Endpoints, Image and video input, Reasoning effort, Max output tokens, Context length\. /
      )
    ).toBeInTheDocument()
    // 上下文探测与按次计费的端点在确认前说明费用
    expect(
      screen.getByText(/Context probing sends large prompts/)
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        'These endpoint probes are billed per call by the upstream: image-generation, tts, web-search, web-fetch.'
      )
    ).toBeInTheDocument()
    expect(mockedProbe).not.toHaveBeenCalled()

    // 取消确认不发起任何请求
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await waitFor(() =>
      expect(
        screen.queryByText('Start capability probe?')
      ).not.toBeInTheDocument()
    )
    expect(mockedProbe).not.toHaveBeenCalled()
  })

  it('runs every item in order and reports each result with its source', async () => {
    const onRunningChange = vi.fn()
    mockUpstream()
    renderPanel({ onRunningChange })

    await startProbe('Probe 1 model')
    expect(onRunningChange).toHaveBeenLastCalledWith(true)
    expect(await screen.findByText('Done')).toBeInTheDocument()
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
    expect(screen.queryByRole('button', { name: 'Cancel probe' })).toBeNull()

    expect(kinds()).toEqual(ALL_ITEM_KINDS)
    for (const [, data] of mockedProbe.mock.calls) {
      expect(data.model).toBe('gpt-4o-mini')
      // 自动端点：不传 endpoint_type
      expect(data.endpoint_type).toBeUndefined()
    }
    // 上下文倍增：16K → 32K → 64K → 128K（被拒，报错给出上限）
    expect(
      mockedProbe.mock.calls
        .filter(([, data]) => data.step.kind === 'context')
        .map(([, data]) => data.step.prompt_chars)
    ).toEqual([81920, 163840, 327680, 655360])

    const row = dataRows()[0]
    expect(within(row).getByText('→ upstream/gpt-4o-mini')).toBeInTheDocument()
    expect(
      within(row).getByText(formatNumber(CONTEXT_LIMIT_TOKENS))
    ).toBeInTheDocument()
    expect(within(row).getByText('Error message')).toBeInTheDocument()
    expect(within(row).getByText(formatNumber(8192))).toBeInTheDocument()
    expect(within(row).getByText('Upstream metadata')).toBeInTheDocument()
    expect(within(row).getByText('Supported')).toBeInTheDocument()
    expect(within(row).getByText('Not supported')).toBeInTheDocument()
    expect(within(row).getByText('low')).toBeInTheDocument()
    expect(within(row).getByText('high')).toBeInTheDocument()
    expect(within(row).getByText('1 / 2 supported')).toBeInTheDocument()
    expect(within(row).getByText('No metadata yet')).toBeInTheDocument()
  })

  it('uses the selected endpoint for text steps and leaves the endpoint step uncovered', async () => {
    mockUpstream()
    renderPanel({ endpointType: 'openai' })

    await startProbe('Probe 1 model')
    await screen.findByText('Done')

    for (const [, data] of mockedProbe.mock.calls) {
      expect(data.endpoint_type).toBe(
        data.step.kind === 'endpoint' ? undefined : 'openai'
      )
    }
  })

  it('sends only the selected items and persists the selection', async () => {
    mockUpstream()
    renderPanel()

    for (const name of ['Context length', 'Endpoints', 'Max output tokens']) {
      fireEvent.click(screen.getByRole('checkbox', { name }))
    }
    fireEvent.click(screen.getByRole('button', { name: 'Probe 1 model' }))
    await screen.findByText('Start capability probe?')
    // 未勾选上下文与端点时，确认弹窗不再列出这两类费用
    expect(
      screen.queryByText(/Context probing sends large prompts/)
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText(/These endpoint probes are billed per call/)
    ).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Start probe' }))
    await screen.findByText('Done')

    expect(kinds()).toEqual(['metadata', 'modality', 'modality', 'reasoning'])
    expect(
      JSON.parse(
        localStorage.getItem('channels-capability-probe-items') ?? 'null'
      )
    ).toEqual(['metadata', 'modality', 'reasoning'])
  })

  it('blocks running when nothing is selected', () => {
    renderPanel()

    for (const name of [
      'Upstream model metadata',
      'Endpoints',
      'Image and video input',
      'Reasoning effort',
      'Max output tokens',
      'Context length',
    ]) {
      fireEvent.click(screen.getByRole('checkbox', { name }))
    }
    expect(
      screen.getByText('Select at least one probe item.')
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Probe 1 model' })).toBeDisabled()
    // 空选择不写入本地存储，避免下次打开时无法运行；保留最后一次非空选择
    expect(localStorage.getItem('channels-capability-probe-items')).toBe(
      JSON.stringify(['context'])
    )

    fireEvent.click(screen.getByRole('checkbox', { name: 'Endpoints' }))
    expect(screen.getByRole('button', { name: 'Probe 1 model' })).toBeEnabled()
    expect(localStorage.getItem('channels-capability-probe-items')).toBe(
      JSON.stringify(['endpoints'])
    )
  })

  it('restores the persisted selection', async () => {
    localStorage.setItem(
      'channels-capability-probe-items',
      JSON.stringify(['context', 'unknown-item'])
    )
    mockUpstream()
    renderPanel()

    expect(
      screen.getByRole('checkbox', { name: 'Context length' })
    ).toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: 'Endpoints' })
    ).not.toBeChecked()
    expect(screen.queryByText('unknown-item')).not.toBeInTheDocument()

    await startProbe('Probe 1 model')
    await screen.findByText('Done')
    expect(kinds()).toEqual(['context', 'context', 'context', 'context'])
  })

  it('keeps probing the remaining items when one step fails', async () => {
    mockUpstream()
    mockedProbe.mockImplementation(async (_id, data: ProbeCall) => {
      if (data.step.kind === 'metadata') {
        throw new Error('upstream /models is unavailable')
      }
      return stepResponse(data.model ?? '', data.step)
    })
    renderPanel()

    await startProbe('Probe 1 model')
    expect(await screen.findByText('Done')).toBeInTheDocument()

    // 元数据不可用时最大输出改为搜索
    expect(kinds()).toEqual([
      'metadata',
      'endpoint',
      'modality',
      'modality',
      'reasoning',
      'max_output',
      'context',
      'context',
      'context',
      'context',
    ])
    const row = dataRows()[0]
    expect(
      within(row).getByText('Upstream metadata unavailable')
    ).toBeInTheDocument()
    expect(
      within(row).getByText(formatNumber(CONTEXT_LIMIT_TOKENS))
    ).toBeInTheDocument()
  })

  it('runs the models one after another', async () => {
    const first = deferred<ChannelCapabilityProbeResponse>()
    mockUpstream()
    mockedProbe.mockReturnValueOnce(first.promise)
    renderPanel({ models: ['gpt-4o-mini', 'gpt-4o'] })

    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Probe 2 models' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Start probe' }))

    expect(
      await screen.findByText('Probing 1 of 2: gpt-4o-mini')
    ).toBeInTheDocument()
    expect(screen.getByText('Queued')).toBeInTheDocument()
    // 状态列实时显示当前探测项
    expect(
      within(dataRows()[0]).getByText('Upstream model metadata')
    ).toBeInTheDocument()
    // 前一个模型结束前不会开始下一个模型
    expect(kinds()).toEqual(['metadata'])

    first.resolve(stepResponse('gpt-4o-mini', { kind: 'metadata' }))
    expect(await screen.findByText('Metadata exists')).toBeInTheDocument()
    expect(screen.queryByText('Probing 1 of 2: gpt-4o-mini')).toBeNull()
    expect(screen.getAllByText('Done')).toHaveLength(2)
    expect(kinds()).toEqual([...ALL_ITEM_KINDS, ...ALL_ITEM_KINDS])
    expect(
      mockedProbe.mock.calls
        .slice(ALL_ITEM_KINDS.length)
        .every(([, data]) => data.model === 'gpt-4o')
    ).toBe(true)
  })

  it('writes the probed fields and refreshes the model queries', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: { results: [{ model_name: 'gpt-4o-mini', action: 'created' }] },
    })
    const { invalidate } = renderPanel()

    await startProbe('Probe 1 model')
    fireEvent.click(
      await screen.findByRole('button', { name: 'Write metadata for 1 model' })
    )

    expect(await screen.findByText('Metadata created')).toBeInTheDocument()
    expect(mockedApply).toHaveBeenCalledWith(7, {
      models: [
        {
          model_name: 'gpt-4o-mini',
          create_if_missing: true,
          target: 'auto',
          fields: {
            context_length: 100000,
            max_output_tokens: 8192,
            support_image_input: true,
            support_video_input: false,
            reasoning_options: ['low', 'high'],
            endpoints: ['openai'],
          },
        },
      ],
    })
    expect(mockToast.success).toHaveBeenCalledWith('1 created')
    expect(mockToast.error).not.toHaveBeenCalled()
    expect(invalidate).toHaveBeenCalledWith({ queryKey: modelsQueryKeys.all })
  })

  it('always writes create-or-update without asking', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: { results: [{ model_name: 'gpt-4o-mini', action: 'updated' }] },
    })
    renderPanel()

    // 一键新建或更新：没有需要用户选择的开关
    expect(screen.queryByRole('switch')).toBeNull()
    await startProbe('Probe 1 model')
    fireEvent.click(
      await screen.findByRole('button', { name: 'Write metadata for 1 model' })
    )

    expect(await screen.findByText('Metadata updated')).toBeInTheDocument()
    expect(mockedApply.mock.calls[0][1].models[0].create_if_missing).toBe(true)
    expect(
      screen.getByText(
        'Create metadata for models without an entry; existing entries are updated only for the probed fields.'
      )
    ).toBeInTheDocument()
  })

  it('updates a rule that only covers the model without asking', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: {
        results: [
          { model_name: 'gpt-rule-solo', action: 'updated', target: 'rule' },
        ],
      },
    })
    renderPanel({ models: ['gpt-rule-solo'] })

    await startProbe('Probe 1 model')
    fireEvent.click(
      await screen.findByRole('button', { name: 'Write metadata for 1 model' })
    )

    // 规则只覆盖本模型：等同于精确匹配，不弹选择框
    expect(
      screen.queryByText('Update the rule or create a new record?')
    ).toBeNull()
    expect(await screen.findByText('Rule updated')).toBeInTheDocument()
    expect(mockedApply.mock.calls[0][1].models[0]).toMatchObject({
      model_name: 'gpt-rule-solo',
      target: 'auto',
    })
    expect(mockToast.success).toHaveBeenCalledWith(
      '1 updated · 1 rules updated'
    )
  })

  it('asks whether to update a shared rule or create a new record', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: {
        results: [
          { model_name: 'gpt-rule-shared', action: 'updated', target: 'rule' },
        ],
      },
    })
    renderPanel({ models: ['gpt-rule-shared'] })

    await startProbe('Probe 1 model')
    fireEvent.click(
      await screen.findByRole('button', { name: 'Write metadata for 1 model' })
    )

    // 覆盖多个模型的规则：先选择，默认新建，列出规则与覆盖范围，确认前不发送写入
    const dialog = await screen.findByRole('alertdialog')
    expect(
      within(dialog).getByText('Update the rule or create a new record?')
    ).toBeInTheDocument()
    expect(within(dialog).getByText('gpt-rule-shared')).toBeInTheDocument()
    expect(
      within(dialog).getByText(
        'Prefix gpt-rule- · Matches 2 models: gpt-rule-shared, gpt-rule-other'
      )
    ).toBeInTheDocument()
    expect(mockedApply).not.toHaveBeenCalled()
    expect(
      within(dialog).getByRole('radio', { name: /Create a new record/ })
    ).toHaveAttribute('aria-checked', 'true')

    fireEvent.click(
      within(dialog).getByRole('radio', { name: /Update the rule gpt-rule-/ })
    )
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Write metadata' })
    )

    expect(await screen.findByText('Rule updated')).toBeInTheDocument()
    expect(mockedApply.mock.calls[0][1].models[0]).toMatchObject({
      model_name: 'gpt-rule-shared',
      target: 'rule',
    })
    // 选择会被记住：再次从行内写入不再询问
    fireEvent.click(
      within(dataRows()[0]).getByRole('button', { name: 'Write metadata' })
    )
    await waitFor(() => expect(mockedApply).toHaveBeenCalledTimes(2))
    expect(mockedApply.mock.calls[1][1].models[0]).toMatchObject({
      target: 'rule',
    })
    expect(
      screen.queryByText('Update the rule or create a new record?')
    ).toBeNull()
  })

  it('creates a new record when the shared-rule choice is left on the default', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: {
        results: [
          { model_name: 'gpt-rule-shared', action: 'created', target: 'exact' },
        ],
      },
    })
    renderPanel({ models: ['gpt-rule-shared'] })

    await startProbe('Probe 1 model')
    fireEvent.click(
      await screen.findByRole('button', { name: 'Write metadata for 1 model' })
    )

    const dialog = await screen.findByRole('alertdialog')
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Write metadata' })
    )

    expect(await screen.findByText('Metadata created')).toBeInTheDocument()
    expect(mockedApply.mock.calls[0][1].models[0]).toMatchObject({
      model_name: 'gpt-rule-shared',
      target: 'exact',
    })
  })

  it('writes the whole batch when only some models need a rule choice', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: {
        results: [
          { model_name: 'gpt-4o', action: 'updated', target: 'exact' },
          { model_name: 'gpt-rule-shared', action: 'created', target: 'exact' },
        ],
      },
    })
    renderPanel({ models: ['gpt-4o', 'gpt-rule-shared'] })

    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Probe 2 models' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Start probe' }))
    await waitFor(() => expect(screen.getAllByText('Done')).toHaveLength(2))

    fireEvent.click(
      screen.getByRole('button', { name: 'Write metadata for 2 models' })
    )
    // 只有命中多模型规则的模型需要选择，弹窗不包含已有精确记录的模型
    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('gpt-rule-shared')).toBeInTheDocument()
    expect(within(dialog).queryByText('gpt-4o')).toBeNull()

    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Write metadata' })
    )

    await waitFor(() => expect(mockedApply).toHaveBeenCalledTimes(1))
    const payloads = mockedApply.mock.calls[0][1].models
    expect(payloads).toHaveLength(2)
    expect(payloads[0]).toMatchObject({ model_name: 'gpt-4o', target: 'auto' })
    expect(payloads[1]).toMatchObject({
      model_name: 'gpt-rule-shared',
      target: 'exact',
    })
  })

  it('asks again after a new probe run', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: {
        results: [
          { model_name: 'gpt-rule-shared', action: 'updated', target: 'rule' },
        ],
      },
    })
    renderPanel({ models: ['gpt-rule-shared'] })

    await startProbe('Probe 1 model')
    await screen.findByText('Done')
    fireEvent.click(
      screen.getByRole('button', { name: 'Write metadata for 1 model' })
    )
    let dialog = await screen.findByRole('alertdialog')
    fireEvent.click(
      within(dialog).getByRole('radio', { name: /Update the rule gpt-rule-/ })
    )
    fireEvent.click(
      within(dialog).getByRole('button', { name: 'Write metadata' })
    )
    await waitFor(() => expect(mockedApply).toHaveBeenCalledTimes(1))

    // 重新探测会清空之前的选择，写入前重新询问
    await startProbe('Probe 1 model')
    await screen.findByText('Done')
    fireEvent.click(
      screen.getByRole('button', { name: 'Write metadata for 1 model' })
    )
    dialog = await screen.findByRole('alertdialog')
    expect(
      within(dialog).getByRole('radio', { name: /Create a new record/ })
    ).toHaveAttribute('aria-checked', 'true')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  })

  it('writes a single model from its row', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: { results: [{ model_name: 'gpt-4o', action: 'updated' }] },
    })
    const { invalidate } = renderPanel({ models: ['gpt-4o-mini', 'gpt-4o'] })

    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    fireEvent.click(screen.getByRole('button', { name: 'Probe 2 models' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Start probe' }))
    await waitFor(() => expect(screen.getAllByText('Done')).toHaveLength(2))

    fireEvent.click(
      within(dataRows()[1]).getByRole('button', { name: 'Write metadata' })
    )
    expect(await screen.findByText('Metadata updated')).toBeInTheDocument()
    expect(mockedApply.mock.calls[0][1].models).toHaveLength(1)
    expect(mockedApply.mock.calls[0][1].models[0].model_name).toBe('gpt-4o')
    expect(mockToast.success).toHaveBeenCalledWith('1 updated')
    expect(invalidate).toHaveBeenCalledWith({ queryKey: modelsQueryKeys.all })
  })

  it('reports failed writes without refreshing', async () => {
    mockUpstream()
    mockedApply.mockResolvedValue({
      success: true,
      data: {
        results: [
          {
            model_name: 'gpt-4o-mini',
            action: 'error',
            message: 'db is locked',
          },
        ],
      },
    })
    const { invalidate } = renderPanel()

    await startProbe('Probe 1 model')
    fireEvent.click(
      await screen.findByRole('button', { name: 'Write metadata for 1 model' })
    )

    await waitFor(() =>
      expect(mockToast.error).toHaveBeenCalledWith('1 failed: db is locked')
    )
    expect(screen.getByText('Write failed')).toBeInTheDocument()
    expect(invalidate).not.toHaveBeenCalled()

    // 请求本身失败：提示错误信息
    mockedApply.mockRejectedValueOnce(new Error('network down'))
    fireEvent.click(
      screen.getByRole('button', { name: 'Write metadata for 1 model' })
    )
    await waitFor(() =>
      expect(mockToast.error).toHaveBeenCalledWith('network down')
    )
    expect(invalidate).not.toHaveBeenCalled()
  })

  it('shows the details of a finished model', async () => {
    mockUpstream()
    renderPanel()

    await startProbe('Probe 1 model')
    await screen.findByText('Done')
    fireEvent.click(screen.getByRole('button', { name: 'Details' }))

    expect(
      await screen.findByText('Capability probe result')
    ).toBeInTheDocument()
    expect(screen.getByText('upstream/gpt-4o-mini')).toBeInTheDocument()
    // 上下文搜索轨迹：4 次倍增请求；上限来自报错，没有二分阶段
    expect(screen.getAllByText('Doubling')).toHaveLength(4)
    expect(screen.queryByText('Binary search')).not.toBeInTheDocument()
    expect(screen.getByText(CONTEXT_LIMIT_MESSAGE)).toBeInTheDocument()
    // 端点明细与推理等级明细
    expect(screen.getByRole('cell', { name: 'openai' })).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: 'tts' })).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: 'high' })).toBeInTheDocument()
    // 尚无元数据时不展示已有配置
    expect(screen.queryByText('Existing metadata')).not.toBeInTheDocument()
  })

  it('cancels the run without keeping partial results and allows running again', async () => {
    const pending = deferred<ChannelCapabilityProbeResponse>()
    // 上下文探测的请求挂起，其余步骤正常返回
    mockUpstream()
    mockedProbe.mockImplementation(async (_id, data: ProbeCall) =>
      data.step.kind === 'context'
        ? pending.promise
        : stepResponse(data.model ?? '', data.step)
    )
    const onRunningChange = vi.fn()
    renderPanel({ onRunningChange })

    await startProbe('Probe 1 model')
    // 状态列实时显示上下文搜索的阶段与目标
    expect(
      await screen.findByText(
        `Context length · Doubling ${formatNumber(16384)}`
      )
    ).toBeInTheDocument()
    const signal = mockedProbe.mock.calls.at(-1)![2]!
    expect(kinds().at(-1)).toBe('context')
    expect(
      screen.getByRole('checkbox', { name: 'Context length' })
    ).toHaveAttribute('aria-disabled', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Cancel probe' }))
    expect(signal.aborted).toBe(true)
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
    const row = dataRows()[0]
    expect(within(row).getByText('Cancelled')).toBeInTheDocument()
    // 被取消的模型没有完整结果：不提供写入，也不展示探测项
    expect(
      within(row).queryByRole('button', { name: 'Write metadata' })
    ).toBeNull()
    expect(within(row).queryByText('No metadata yet')).toBeNull()
    expect(
      screen.queryByRole('button', { name: /^Write metadata for/ })
    ).toBeNull()
    expect(
      screen.getByRole('checkbox', { name: 'Context length' })
    ).not.toHaveAttribute('aria-disabled', 'true')

    // 取消后可以重新运行
    pending.resolve(
      stepResponse('gpt-4o-mini', { kind: 'context', prompt_chars: 1 })
    )
    await pending.promise
    mockUpstream()
    await startProbe('Probe 1 model')
    expect(await screen.findByText('Done')).toBeInTheDocument()
    expect(screen.queryByText('Cancelled')).not.toBeInTheDocument()
  })

  it('tells the parent when unmounted during a run so it can leave the running state', async () => {
    const pending = deferred<ChannelCapabilityProbeResponse>()
    mockUpstream()
    mockedProbe.mockReturnValueOnce(pending.promise)
    const onRunningChange = vi.fn()

    const { unmount } = renderPanel({ onRunningChange })
    await startProbe('Probe 1 model')
    const signal = mockedProbe.mock.calls[0][2]!

    unmount()

    expect(signal.aborted).toBe(true)
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
  })
})
