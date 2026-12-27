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
import type {
  ChannelDetailedModalityItem,
  ChannelDetailedModalityResult,
  ChannelDetailedMultimodalResult,
  ChannelDetailedTestResult,
} from '../../types'
import { ChannelDetailedTestPanel } from './channel-detailed-test-panel'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

// 格式化函数定义在 channel-utils，由 lib/channel-detailed-test 直接引用
vi.mock('../../lib/channel-utils', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('../../lib/channel-utils')>()
  return {
    ...actual,
    // 与真实实现保持一致：0 会被渲染为“Not tested”
    formatResponseTime: (value: number) =>
      value === 0 ? 'Not tested' : `${value} ms`,
  }
})

vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => false }))

vi.mock('../../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api')>()
  return { ...actual, testChannelDetailed: vi.fn() }
})

const mockedTestChannelDetailed = vi.mocked(testChannelDetailed)

const MODALITY_ITEMS: readonly ChannelDetailedModalityItem[] = [
  'image',
  'pdf',
  'audio',
  'video',
]

// 夹具总是包含多模态结果；接口类型里该字段可选，是为了兼容旧版本后端
type MockResult = ChannelDetailedTestResult & {
  multimodal: ChannelDetailedMultimodalResult
}

function mockModality(
  overrides: Partial<ChannelDetailedModalityResult> = {}
): ChannelDetailedModalityResult {
  return {
    status: 'failed',
    error: 'the answer does not contain the expected content: K7TQ2',
    failure_reason: 'answer_mismatch',
    duration_ms: 0,
    question: 'Read the code word printed in the image.',
    expected: 'K7TQ2',
    response_text: 'I cannot see any image',
    ...overrides,
  }
}

function mockResult(
  overrides: Partial<ChannelDetailedTestResult> = {}
): MockResult {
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
    multimodal: {
      image: mockModality(),
      pdf: mockModality({ expected: 'AB3CD' }),
      audio: mockModality({ expected: '3' }),
      video: mockModality({ expected: 'red circle, green square' }),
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

function renderPanel(
  onRunningChange?: (running: boolean) => void
): ReturnType<typeof render> {
  return render(
    <ChannelDetailedTestPanel
      key='open'
      channelId={7}
      models={['gpt-4o-mini']}
      defaultTestModel='gpt-4o-mini'
      endpointType='auto'
      onRunningChange={onRunningChange}
    />
  )
}

describe('ChannelDetailedTestPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.removeItem('channels-detailed-test-items')
  })

  it('renders independent performance and tool results', async () => {
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: mockResult(),
    })
    renderPanel()

    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    expect(await screen.findByText('Partially passed')).toBeInTheDocument()
    // 既作为勾选项出现，也作为结果卡片标题出现
    expect(screen.getAllByText('Streaming performance')).toHaveLength(2)
    expect(screen.getByText('10000.00 tokens/s')).toBeInTheDocument()
    expect(screen.getByText('100.00 tokens/s')).toBeInTheDocument()
    expect(
      screen.getByText('response does not contain a tool call')
    ).toBeInTheDocument()
    // 默认勾选性能、工具调用、图片理解
    expect(mockedTestChannelDetailed).toHaveBeenCalledWith(
      7,
      {
        model: 'gpt-4o-mini',
        endpoint_type: undefined,
        tests: ['performance', 'tool_call', 'image'],
      },
      expect.any(AbortSignal)
    )
  })

  it('renders skipped endpoint results without treating them as transport errors', async () => {
    const skipped = mockResult({ status: 'skipped' })
    skipped.performance = {
      ...skipped.performance,
      status: 'skipped',
      failure_reason: 'unsupported_endpoint',
      first_event_ms: null,
      first_token_ms: null,
      generation_ms: null,
      prefill_tokens_per_second: null,
      decode_tokens_per_second: null,
    }
    skipped.tool_call = {
      ...skipped.tool_call,
      status: 'skipped',
      failure_reason: 'unsupported_endpoint',
      error: 'unsupported endpoint',
    }
    for (const item of MODALITY_ITEMS) {
      skipped.multimodal[item] = mockModality({
        status: 'skipped',
        failure_reason: 'unsupported_endpoint',
        error: 'unsupported endpoint',
      })
    }
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: skipped,
    })

    renderPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    // 总体状态 + 性能 + 工具调用 + 四个多模态子项
    await waitFor(() => expect(screen.getAllByText('Skipped')).toHaveLength(7))
    expect(screen.getAllByText('unsupported endpoint')).toHaveLength(5)
    expect(screen.queryByText('No')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Cancel test' })
    ).not.toBeInTheDocument()
  })

  it('renders multimodal results with hints for each failure reason', async () => {
    const result = mockResult({ status: 'partial' })
    result.multimodal.image = mockModality({
      status: 'passed',
      error: undefined,
      failure_reason: undefined,
      duration_ms: 850,
      response_text: 'K7TQ2',
      image_url: 'data:image/png;base64,AAAA',
    })
    result.multimodal.pdf = mockModality({
      failure_reason: 'upstream_error',
      error: 'file input is not supported',
    })
    result.multimodal.audio = mockModality({
      status: 'skipped',
      failure_reason: 'not_selected',
      error: 'detailed test item was not selected',
      expected: undefined,
      response_text: undefined,
    })
    result.multimodal.video = mockModality({
      failure_reason: 'truncated',
      error: 'the output was cut off by the max_tokens limit',
      response_text: 'red circle, green',
    })
    mockedTestChannelDetailed.mockResolvedValue({ success: true, data: result })

    renderPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    expect(await screen.findByText('Multimodal input')).toBeInTheDocument()
    // 既作为勾选项出现，也作为结果子块标题出现
    for (const label of [
      'Image understanding',
      'PDF document',
      'Audio input',
      'Video Input',
    ]) {
      expect(screen.getAllByText(label)).toHaveLength(2)
    }
    // 图片：缩略图 + 期望答案 + 模型回答
    expect(screen.getByRole('img', { name: 'Test image' })).toHaveAttribute(
      'src',
      'data:image/png;base64,AAAA'
    )
    expect(screen.getByText('850 ms')).toBeInTheDocument()
    // answer_mismatch 的默认提示不应出现在通过的图片子块里
    expect(screen.getAllByText('Passed').length).toBeGreaterThan(0)

    // 上游拒绝：提示 + 原始错误
    expect(
      screen.getByText(/The upstream rejected the request/)
    ).toBeInTheDocument()
    expect(screen.getByText('file input is not supported')).toBeInTheDocument()
    // 截断：提示而不是原始英文错误
    expect(
      screen.getByText(/The output was cut off by the max_tokens limit before/)
    ).toBeInTheDocument()
    expect(
      screen.queryByText('the output was cut off by the max_tokens limit')
    ).not.toBeInTheDocument()
    // 未选择：中性文案
    expect(screen.getByText('Not selected')).toBeInTheDocument()
    expect(
      screen.queryByText('detailed test item was not selected')
    ).not.toBeInTheDocument()
  })

  it('shows not-selected items neutrally and keeps them out of the result metrics', async () => {
    const result = mockResult({ status: 'passed' })
    result.performance = {
      ...result.performance,
      status: 'skipped',
      failure_reason: 'not_selected',
      error: 'detailed test item was not selected',
    }
    result.tool_call = {
      ...result.tool_call,
      status: 'skipped',
      failure_reason: 'not_selected',
      error: 'detailed test item was not selected',
    }
    for (const item of MODALITY_ITEMS) {
      result.multimodal[item] = mockModality({
        status: 'skipped',
        failure_reason: 'not_selected',
        error: 'detailed test item was not selected',
      })
    }
    mockedTestChannelDetailed.mockResolvedValue({ success: true, data: result })

    renderPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    await waitFor(() =>
      expect(screen.getAllByText('Not selected')).toHaveLength(6)
    )
    // 未执行的子项不渲染期望答案等指标
    expect(screen.queryByText('Expected answer')).not.toBeInTheDocument()
    expect(
      screen.queryByText('detailed test item was not selected')
    ).not.toBeInTheDocument()
  })

  it('sends only the selected items and persists the selection', async () => {
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: mockResult(),
    })
    renderPanel()

    const imageCheckbox = screen.getByRole('checkbox', {
      name: 'Image understanding',
    })
    const audioCheckbox = screen.getByRole('checkbox', {
      name: 'Audio input',
    })
    expect(imageCheckbox).toBeChecked()
    expect(audioCheckbox).not.toBeChecked()

    fireEvent.click(imageCheckbox)
    fireEvent.click(audioCheckbox)
    expect(imageCheckbox).not.toBeChecked()
    expect(audioCheckbox).toBeChecked()

    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))
    await screen.findByText('Partially passed')
    // 顺序始终按后端执行顺序，而不是点击顺序
    expect(mockedTestChannelDetailed.mock.calls[0][1]).toEqual({
      model: 'gpt-4o-mini',
      endpoint_type: undefined,
      tests: ['performance', 'tool_call', 'audio'],
    })
    expect(
      JSON.parse(localStorage.getItem('channels-detailed-test-items') ?? 'null')
    ).toEqual(['performance', 'tool_call', 'audio'])
  })

  it('restores the persisted selection and blocks running with no item selected', async () => {
    localStorage.setItem(
      'channels-detailed-test-items',
      JSON.stringify(['video', 'pdf', 'unknown-item'])
    )
    mockedTestChannelDetailed.mockResolvedValue({
      success: true,
      data: mockResult(),
    })
    renderPanel()

    expect(screen.getByRole('checkbox', { name: 'Video Input' })).toBeChecked()
    expect(
      screen.getByRole('checkbox', { name: 'Streaming performance' })
    ).not.toBeChecked()

    // 非法的持久化值被忽略，其余保留
    expect(
      screen.queryByRole('checkbox', { name: 'unknown-item' })
    ).not.toBeInTheDocument()

    // 取消全部勾选后不能运行，也不把空选择写入本地存储
    fireEvent.click(screen.getByRole('checkbox', { name: 'Video Input' }))
    expect(
      screen.getByRole('button', { name: 'Run detailed test' })
    ).toBeEnabled()
    fireEvent.click(screen.getByRole('checkbox', { name: 'PDF document' }))
    expect(
      screen.getByText('Select at least one test item.')
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Run detailed test' })
    ).toBeDisabled()
    expect(mockedTestChannelDetailed).not.toHaveBeenCalled()
    // 仍有勾选时正常持久化；清空后不写入，避免下次打开时处于无法运行的状态
    expect(localStorage.getItem('channels-detailed-test-items')).toBe(
      JSON.stringify(['pdf'])
    )

    // 重新勾选后恢复可用
    fireEvent.click(screen.getByRole('checkbox', { name: 'PDF document' }))
    expect(
      screen.getByRole('button', { name: 'Run detailed test' })
    ).toBeEnabled()
    expect(
      screen.queryByText('Select at least one test item.')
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

    const { rerender } = renderPanel()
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

    renderPanel(onRunningChange)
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

    renderPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    expect(
      await screen.findAllByText('kling channel test is not supported')
    ).toHaveLength(2)
    expect(screen.queryByText('Not tested')).not.toBeInTheDocument()
    // 性能：首个事件 / TTFT / Prefill / Decode / 生成耗时 / 流结束原因 / 总耗时；
    // 工具调用：实际函数 / location 参数 / 总耗时；
    // 多模态：四个子项各自的耗时
    expect(screen.getAllByText('-')).toHaveLength(14)
  })

  it('tells the parent when unmounted during a run so it can leave the running state', async () => {
    // 切换标签页会卸载面板；非激活的 TabsContent 默认不渲染
    const pending = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    mockedTestChannelDetailed.mockReturnValueOnce(pending.promise)
    const onRunningChange = vi.fn()

    const { unmount } = renderPanel(onRunningChange)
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

    const { rerender } = renderPanel()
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

  it('switches between single-model and compare modes while sharing the test items', () => {
    renderPanel()

    // 默认为单模型模式
    expect(
      screen.getByRole('button', { name: 'Run detailed test' })
    ).toBeInTheDocument()
    expect(screen.queryByText('Models to compare')).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'Each selected item sends one real upstream request and may incur token charges.'
      )
    ).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Compare models' }))
    expect(screen.getByText('Models to compare')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Run detailed test' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText(
        'Every model runs the selected items one after another, and each item sends one real upstream request that may incur token charges.'
      )
    ).toBeInTheDocument()
    // 子项勾选在两种模式间共享
    expect(
      screen.getByRole('checkbox', { name: 'Image understanding' })
    ).toBeChecked()

    fireEvent.click(screen.getByRole('button', { name: 'Single model' }))
    expect(
      screen.getByRole('button', { name: 'Run detailed test' })
    ).toBeInTheDocument()
    expect(screen.queryByText('Models to compare')).not.toBeInTheDocument()
  })

  it('locks the mode toggle and test items while a test is running', async () => {
    const pending = deferred<{
      success: boolean
      data: ChannelDetailedTestResult
    }>()
    mockedTestChannelDetailed.mockReturnValueOnce(pending.promise)

    renderPanel()
    fireEvent.click(screen.getByRole('button', { name: 'Run detailed test' }))

    // Base UI 的禁用态以 aria-disabled 表达（保持可聚焦）
    expect(
      screen.getByRole('button', { name: 'Compare models' })
    ).toHaveAttribute('aria-disabled', 'true')
    expect(
      screen.getByRole('checkbox', { name: 'Image understanding' })
    ).toHaveAttribute('aria-disabled', 'true')

    pending.resolve({ success: true, data: mockResult() })
    await screen.findByText('Partially passed')
    expect(
      screen.getByRole('button', { name: 'Compare models' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  })
})
