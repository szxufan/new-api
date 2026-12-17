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
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { testChannelDetailed } from '../../api'
import type { ChannelDetailedTestResult } from '../../types'
import { ChannelDetailedTestPanel } from './channel-detailed-test-panel'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('../../lib', () => ({
  // 与真实实现保持一致：0 会被渲染为“Not tested”
  formatResponseTime: (value: number) =>
    value === 0 ? 'Not tested' : `${value} ms`,
}))

vi.mock('../../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api')>()
  return { ...actual, testChannelDetailed: vi.fn() }
})

const mockedTestChannelDetailed = vi.mocked(testChannelDetailed)

function mockResult(
  overrides: Partial<ChannelDetailedTestResult> = {}
): ChannelDetailedTestResult {
  return {
    model: 'gpt-4o-mini',
    status: 'partial',
    total_duration_ms: 2300,
    performance: {
      status: 'passed',
      first_event_ms: 80,
      first_token_ms: 100,
      generation_ms: 900,
      total_duration_ms: 1000,
      prompt_tokens: 1000,
      completion_tokens: 90,
      prefill_tokens_per_second: 10000,
      decode_tokens_per_second: 100,
      usage_source: 'adapter',
      stream_end_reason: 'done',
    },
    tool_call: {
      status: 'failed',
      error: 'response does not contain a tool call',
      duration_ms: 1200,
      expected_function: 'get_current_weather',
      arguments_valid: false,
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

describe('ChannelDetailedTestPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('renders independent performance and tool results', async () => {
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: mockResult(),
    })
    render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        defaultTestModel='gpt-4o-mini'
        endpointType='auto'
      />
    )

    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    expect(await screen.findByText('Partially passed')).toBeInTheDocument()
    expect(screen.getByText('Streaming performance')).toBeInTheDocument()
    expect(screen.getByText('10000.00 tokens/s')).toBeInTheDocument()
    expect(screen.getByText('100.00 tokens/s')).toBeInTheDocument()
    expect(
      screen.getByText('response does not contain a tool call')
    ).toBeInTheDocument()
    expect(mockedTestChannelDetailed).toHaveBeenCalledWith(
      7,
      { model: 'gpt-4o-mini', endpoint_type: undefined },
      expect.any(AbortSignal)
    )
  })

  it('renders skipped endpoint results without treating them as transport errors', async () => {
    const skipped = mockResult({ status: 'skipped' })
    skipped.performance = {
      ...skipped.performance,
      status: 'skipped',
      first_event_ms: null,
      first_token_ms: null,
      generation_ms: null,
      prefill_tokens_per_second: null,
      decode_tokens_per_second: null,
    }
    skipped.tool_call = {
      ...skipped.tool_call,
      status: 'skipped',
      error: 'unsupported endpoint',
    }
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: skipped,
    })

    render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['text-embedding-3-small']}
        endpointType='auto'
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    await waitFor(() => expect(screen.getAllByText('Skipped')).toHaveLength(3))
    expect(screen.getByText('unsupported endpoint')).toBeInTheDocument()
    expect(screen.queryByText('No')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Cancel test' })
    ).not.toBeInTheDocument()
  })

  it('ignores a stale response after the dialog is reopened', async () => {
    const first = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    mockedTestChannelDetailed.mockReturnValueOnce(first.promise)
    const secondResult = mockResult({ status: 'passed' })
    secondResult.performance.status = 'passed'
    secondResult.tool_call = {
      ...secondResult.tool_call,
      status: 'passed',
      error: undefined,
    }
    mockedTestChannelDetailed.mockResolvedValueOnce({
      success: true,
      data: secondResult,
    })

    const { rerender } = render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))
    const firstSignal = mockedTestChannelDetailed.mock.calls[0][2]!

    rerender(
      <ChannelDetailedTestPanel
        key='closed'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
      />
    )
    expect(firstSignal.aborted).toBe(true)

    rerender(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))
    expect((await screen.findAllByText('Passed')).length).toBeGreaterThan(0)

    first.resolve({ success: true, data: mockResult({ status: 'failed' }) })
    await first.promise
    expect(screen.queryByText('Partially passed')).not.toBeInTheDocument()
    expect(mockedTestChannelDetailed).toHaveBeenCalledTimes(2)
  })

  it('ignores an aborted request that resolves after a same-instance rerun', async () => {
    const first = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    const second = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    mockedTestChannelDetailed
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)
    const onRunningChange = vi.fn()

    render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
        onRunningChange={onRunningChange}
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))
    expect(onRunningChange).toHaveBeenLastCalledWith(true)
    const firstSignal = mockedTestChannelDetailed.mock.calls[0][2]!

    fireEvent.click(screen.getByRole('button', { name: 'Cancel test' }))
    expect(firstSignal.aborted).toBe(true)
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    const staleResult = mockResult({ status: 'failed' })
    staleResult.tool_call.error = 'stale response must not render'
    first.resolve({ success: true, data: staleResult })
    await first.promise
    expect(
      screen.queryByText('stale response must not render')
    ).not.toBeInTheDocument()

    const currentResult = mockResult({ status: 'passed' })
    currentResult.tool_call = {
      ...currentResult.tool_call,
      status: 'passed',
      error: undefined,
    }
    second.resolve({ success: true, data: currentResult })
    expect((await screen.findAllByText('Passed')).length).toBeGreaterThan(0)
    expect(
      screen.queryByText('stale response must not render')
    ).not.toBeInTheDocument()
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
  })

  it('renders unavailable durations as a placeholder instead of "Not tested"', async () => {
    // 在建立中继信息前就失败（如不支持的渠道类型）：耗时为 0，表示“不可用”而非“未测试”
    const unsupported = mockResult({ status: 'failed', total_duration_ms: 0 })
    unsupported.performance = {
      ...unsupported.performance,
      status: 'failed',
      error: 'kling channel test is not supported',
      first_event_ms: null,
      first_token_ms: null,
      generation_ms: null,
      total_duration_ms: 0,
      prompt_tokens: 0,
      completion_tokens: 0,
      prefill_tokens_per_second: null,
      decode_tokens_per_second: null,
      usage_source: 'unavailable',
    }
    unsupported.tool_call = {
      ...unsupported.tool_call,
      status: 'failed',
      error: 'kling channel test is not supported',
      duration_ms: 0,
    }
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: unsupported,
    })

    render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    expect(
      await screen.findAllByText('kling channel test is not supported')
    ).toHaveLength(2)
    expect(screen.queryByText('Not tested')).not.toBeInTheDocument()
    // 性能：首个事件 / TTFT / Prefill / Decode / 生成耗时 / 流结束原因 / 总耗时；
    // 工具调用：实际函数 / location 参数 / 总耗时
    expect(screen.getAllByText('-')).toHaveLength(10)
  })

  it('tells the parent when unmounted during a run so it can leave the running state', async () => {
    // 切换标签页会卸载面板；非激活的 TabsContent 默认不渲染
    const pending = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    mockedTestChannelDetailed.mockReturnValueOnce(pending.promise)
    const onRunningChange = vi.fn()

    const { unmount } = render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
        onRunningChange={onRunningChange}
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))
    const signal = mockedTestChannelDetailed.mock.calls[0][2]!

    unmount()

    expect(signal.aborted).toBe(true)
    expect(onRunningChange).toHaveBeenLastCalledWith(false)
  })

  it('keeps running when the parent re-renders with a new inline callback', async () => {
    const pending = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    mockedTestChannelDetailed.mockReturnValueOnce(pending.promise)

    const { rerender } = render(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
        onRunningChange={() => {}}
      />
    )
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))
    const signal = mockedTestChannelDetailed.mock.calls[0][2]!

    // 每次渲染都传入新的函数引用
    rerender(
      <ChannelDetailedTestPanel
        key='open'
        channelId={7}
        models={['gpt-4o-mini']}
        endpointType='auto'
        onRunningChange={() => {}}
      />
    )

    expect(signal.aborted).toBe(false)
    expect(
      screen.getByRole('button', { name: 'Cancel test' })
    ).toBeInTheDocument()

    pending.resolve({ success: true, data: mockResult() })
    expect(await screen.findByText('Partially passed')).toBeInTheDocument()
  })
})
