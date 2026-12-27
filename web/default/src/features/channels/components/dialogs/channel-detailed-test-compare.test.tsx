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
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { testChannelDetailed } from '../../api'
import type { ChannelDetailedTestResult } from '../../types'
import { ChannelDetailedTestCompare } from './channel-detailed-test-compare'

// 支持插值：对比按钮与进度文案带有 {{count}} / {{index}} 等变量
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

// 格式化函数定义在 channel-utils，由 lib/channel-detailed-test 直接引用
vi.mock('../../lib/channel-utils', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('../../lib/channel-utils')>()
  return {
    ...actual,
    formatResponseTime: (value: number) =>
      value === 0 ? 'Not tested' : `${value} ms`,
  }
})

vi.mock('../../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api')>()
  return { ...actual, testChannelDetailed: vi.fn() }
})

const mockedTestChannelDetailed = vi.mocked(testChannelDetailed)

type Response = Awaited<ReturnType<typeof testChannelDetailed>>

function result(
  model: string,
  overrides: Partial<ChannelDetailedTestResult> = {}
): ChannelDetailedTestResult {
  return {
    model,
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
      prefill_tokens_per_second: 10000,
      decode_tokens_per_second: 80,
      usage_source: 'adapter',
    },
    tool_call: {
      status: 'passed',
      duration_ms: 300,
      expected_function: 'get_current_weather',
      function_name: 'get_current_weather',
      arguments_valid: true,
      location: 'Paris',
    },
    ...overrides,
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => {
    resolve = res
  })
  return { promise, resolve }
}

const flush = () => new Promise<void>((resolve) => setTimeout(resolve, 0))

function renderCompare({
  models = ['gpt-4o-mini', 'gpt-4o'],
  endpointType = 'auto',
  onRunningChange,
}: {
  models?: string[]
  endpointType?: string
  onRunningChange?: (running: boolean) => void
} = {}) {
  return render(
    <ChannelDetailedTestCompare
      channelId={7}
      modelOptions={models}
      defaultModel={models[0]}
      endpointType={endpointType}
      selectedItems={['performance', 'tool_call', 'image']}
      onRunningChange={onRunningChange}
    />
  )
}

// 选中全部模型并开始对比
function startComparison(count: number) {
  fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
  fireEvent.click(
    screen.getByRole('button', { name: `Compare ${count} models` })
  )
}

describe('ChannelDetailedTestCompare', () => {
  beforeAll(() => {
    // cmdk 在选中项变化时调用 scrollIntoView，jsdom 未实现
    Element.prototype.scrollIntoView = vi.fn()
  })

  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('requires at least two models before it can run', () => {
    renderCompare({ models: ['gpt-4o-mini', 'gpt-4o', 'claude-3-5-haiku'] })

    // 默认只选中渠道的默认测试模型
    expect(
      screen.getByText('Select at least two models to compare.')
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Compare 1 model' })
    ).toBeDisabled()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Select all' }))
    expect(
      screen.queryByText('Select at least two models to compare.')
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Compare 3 models' })
    ).toBeEnabled()

    fireEvent.click(screen.getByRole('button', { name: 'Clear' }))
    expect(screen.getByRole('button', { name: 'Clear' })).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Compare 0 models' })
    ).toBeDisabled()
    expect(mockedTestChannelDetailed).not.toHaveBeenCalled()
  })

  it('adds models through the multi-select while keeping the channel order', async () => {
    mockedTestChannelDetailed.mockImplementation(async (_id, data) => ({
      success: true,
      data: result(data?.model ?? ''),
    }))
    renderCompare({
      models: ['gpt-4o-mini', 'gpt-4o', 'claude-3-5-haiku'],
    })

    const input = screen.getByRole('combobox')
    fireEvent.focus(input)
    fireEvent.click(screen.getByRole('option', { name: /claude-3-5-haiku/ }))

    // 默认模型 + 新勾选的模型；执行顺序按渠道配置顺序而不是勾选顺序
    fireEvent.click(screen.getByRole('button', { name: 'Compare 2 models' }))
    await waitFor(() =>
      expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(2)
    )
    expect(
      mockedTestChannelDetailed.mock.calls.map((call) => call[1].model)
    ).toEqual(['gpt-4o-mini', 'claude-3-5-haiku'])
  })

  it('runs the selected models one after another and compares them in a table', async () => {
    const first = deferred<Response>()
    const second = deferred<Response>()
    mockedTestChannelDetailed
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)
    const onRunningChange = vi.fn()
    renderCompare({ onRunningChange })

    startComparison(2)

    // 只发起第一个模型的请求，通过现有单模型接口按相同子项执行
    expect(onRunningChange).toHaveBeenLastCalledWith(true)
    expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(1)
    expect(mockedTestChannelDetailed.mock.calls[0][1]).toEqual({
      model: 'gpt-4o-mini',
      endpoint_type: undefined,
      tests: ['performance', 'tool_call', 'image'],
    })
    expect(mockedTestChannelDetailed.mock.calls[0][2]).toBeInstanceOf(
      AbortSignal
    )
    expect(screen.getByText('Testing 1 of 2: gpt-4o-mini')).toBeInTheDocument()
    expect(screen.getByText('Testing...')).toBeInTheDocument()
    expect(screen.getByText('Queued')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Details' })
    ).not.toBeInTheDocument()

    // 第一个模型结束后才开始第二个模型
    first.resolve({
      success: true,
      data: result('gpt-4o-mini', { total_duration_ms: 1000 }),
    })
    await waitFor(() =>
      expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(2)
    )
    expect(mockedTestChannelDetailed.mock.calls[1][1].model).toBe('gpt-4o')
    expect(screen.getByText('Testing 2 of 2: gpt-4o')).toBeInTheDocument()
    expect(screen.queryByText('Queued')).not.toBeInTheDocument()

    second.resolve({
      success: true,
      data: result('gpt-4o', {
        total_duration_ms: 1200,
        performance: {
          ...result('gpt-4o').performance,
          first_token_ms: 250,
          prefill_tokens_per_second: 5000,
          decode_tokens_per_second: 150,
        },
      }),
    })
    await waitFor(() => expect(onRunningChange).toHaveBeenLastCalledWith(false))
    expect(screen.queryByText(/^Testing \d+ of \d+/)).not.toBeInTheDocument()

    // 指标为行、模型为列
    const table = screen.getByRole('table')
    const headers = within(table)
      .getAllByRole('columnheader')
      .map((header) => header.textContent)
    expect(headers[0]).toBe('Metric')
    expect(headers[1]).toContain('gpt-4o-mini')
    expect(headers[2]).toContain('gpt-4o')
    for (const label of [
      'Overall',
      'Streaming performance',
      'Status',
      'Time to first token (TTFT)',
      'Prefill speed (estimated)',
      'Decode speed (estimated)',
      'Generation time',
      'Total time',
      'Prompt tokens',
      'Completion tokens',
      'Tool calling',
      'Multimodal input',
      'Image understanding',
    ]) {
      expect(within(table).getByText(label)).toBeInTheDocument()
    }
    expect(within(table).getAllByText('Passed').length).toBeGreaterThan(0)
    // 工具调用：状态 + 耗时（两个模型各一格）
    expect(within(table).getAllByText('300 ms')).toHaveLength(2)
    // 每个已完成的模型都可以下钻查看完整结果
    expect(screen.getAllByRole('button', { name: 'Details' })).toHaveLength(2)

    // 最优值高亮：总耗时与 TTFT 取最小，Prefill / Decode 取最大
    const highlighted = within(table)
      .getAllByTitle('Best among compared models')
      .map((element) => element.textContent)
    expect(highlighted).toEqual([
      '1000 ms',
      '100 ms',
      '10000.00 tokens/s',
      '150.00 tokens/s',
    ])
  })

  it('passes the endpoint type through to every model', async () => {
    mockedTestChannelDetailed.mockImplementation(async (_id, data) => ({
      success: true,
      data: result(data?.model ?? ''),
    }))
    renderCompare({ endpointType: 'anthropic' })

    startComparison(2)
    await waitFor(() =>
      expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(2)
    )
    for (const call of mockedTestChannelDetailed.mock.calls) {
      expect(call[1].endpoint_type).toBe('anthropic')
    }
  })

  it('keeps comparing the remaining models when one model fails', async () => {
    mockedTestChannelDetailed
      .mockImplementationOnce(() =>
        Promise.reject({
          response: { data: { message: 'upstream rate limited' } },
        })
      )
      .mockResolvedValueOnce({ success: true, data: result('gpt-4o') })
    const onRunningChange = vi.fn()
    renderCompare({ onRunningChange })

    startComparison(2)
    await waitFor(() => expect(onRunningChange).toHaveBeenLastCalledWith(false))

    expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(2)
    const table = screen.getByRole('table')
    expect(within(table).getByText('upstream rate limited')).toBeInTheDocument()
    expect(within(table).getAllByText('Failed').length).toBeGreaterThan(0)
    expect(within(table).getAllByText('Passed').length).toBeGreaterThan(0)
    // 失败的模型只有错误信息，没有指标值
    expect(within(table).getAllByText('-').length).toBeGreaterThan(0)
  })

  it('cancels the run, marks unfinished models as canceled and sends no further requests', async () => {
    const pending = deferred<Response>()
    mockedTestChannelDetailed.mockReturnValueOnce(pending.promise)
    const onRunningChange = vi.fn()
    renderCompare({ onRunningChange })

    startComparison(2)
    const signal = mockedTestChannelDetailed.mock.calls[0][2]!

    fireEvent.click(screen.getByRole('button', { name: 'Cancel test' }))
    expect(signal.aborted).toBe(true)
    expect(onRunningChange).toHaveBeenLastCalledWith(false)

    // 中止后才到达的响应不展示，第二个模型不再执行
    pending.resolve({ success: true, data: result('gpt-4o-mini') })
    await flush()
    expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(1)
    const table = screen.getByRole('table')
    expect(within(table).getAllByText('Cancelled')).toHaveLength(2)
    expect(within(table).queryByText('Passed')).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Compare 2 models' })
    ).toBeInTheDocument()
  })

  it('tells the parent when unmounted during a run', async () => {
    mockedTestChannelDetailed.mockReturnValueOnce(deferred<Response>().promise)
    const onRunningChange = vi.fn()
    const { unmount } = renderCompare({ onRunningChange })

    startComparison(2)
    const signal = mockedTestChannelDetailed.mock.calls[0][2]!
    unmount()

    expect(signal.aborted).toBe(true)
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
  })

  it('opens the full result of a model from its column', async () => {
    mockedTestChannelDetailed.mockImplementation(async (_id, data) => ({
      success: true,
      data: result(data?.model ?? '', {
        tool_call: {
          status: 'failed',
          duration_ms: 300,
          expected_function: 'get_current_weather',
          arguments_valid: false,
          error: 'response does not contain a tool call',
        },
      }),
    }))
    renderCompare()

    startComparison(2)
    const detailsButtons = await screen.findAllByRole('button', {
      name: 'Details',
    })
    fireEvent.click(detailsButtons[1])

    const sheet = await screen.findByRole('dialog')
    // 标题与结果卡片里都带模型名
    expect(within(sheet).getAllByText('gpt-4o').length).toBeGreaterThan(0)
    expect(within(sheet).getByText('Detailed test result')).toBeInTheDocument()
    // 复用单模型的结果卡片，表格里放不下的错误原因在这里可见
    expect(
      within(sheet).getByText('response does not contain a tool call')
    ).toBeInTheDocument()
  })
})
