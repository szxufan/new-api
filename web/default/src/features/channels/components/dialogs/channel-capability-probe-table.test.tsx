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
import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { formatNumber } from '@/lib/format'
import type {
  CapabilityEntries,
  CapabilityModelResult,
} from '../../lib/channel-capability-probe'
import type { ChannelCapabilityApplyResult } from '../../types'
import { ChannelCapabilityProbeTable } from './channel-capability-probe-table'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

function blankResult(): CapabilityModelResult {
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

function doneResult(
  overrides: Partial<CapabilityModelResult> = {}
): CapabilityModelResult {
  return {
    ...blankResult(),
    metadata: {
      hints: { context_length: 0, max_output_tokens: 0 },
      existing: {
        id: 11,
        context_length: 0,
        max_output_tokens: 0,
        support_image_input: false,
        support_video_input: false,
        reasoning_options: [],
        endpoints: [],
        status: 1,
        sync_official: 1,
      },
    },
    context: {
      value: 128000,
      source: 'binary_search',
      lowerBound: 0,
      status: 'done',
      trace: [],
    },
    maxOutput: {
      value: 8192,
      source: 'error_message',
      lower_bound: 0,
      trace: [],
    },
    image: { item: 'image', supported: true, status: 'passed', duration_ms: 5 },
    video: {
      item: 'video',
      supported: false,
      status: 'failed',
      error: 'video input is not supported',
      duration_ms: 6,
    },
    reasoning: {
      levels: [],
      options: ['low', 'high'],
      confidence: 'verified',
    },
    endpoints: [
      { type: 'openai', status: 'supported', duration_ms: 1 },
      {
        type: 'tts',
        status: 'inconclusive',
        status_code: 500,
        message: 'upstream error',
        duration_ms: 1,
      },
      { type: 'asr', status: 'unsupported', status_code: 404, duration_ms: 1 },
    ],
    upstreamModel: 'upstream-model',
    ...overrides,
  }
}

function renderTable(
  {
    models = ['gpt-4o-mini'],
    entries,
    applyResults,
    onApplyModel = vi.fn(),
  }: {
    models?: string[]
    entries: CapabilityEntries
    applyResults?: Record<string, ChannelCapabilityApplyResult>
    onApplyModel?: (model: string) => void
  } = { entries: {} }
) {
  const onShowDetails = vi.fn()
  const view = render(
    <ChannelCapabilityProbeTable
      models={models}
      entries={entries}
      applyResults={applyResults}
      onShowDetails={onShowDetails}
      onApplyModel={onApplyModel}
    />
  )
  // 跳过表头，按行返回数据行
  const rows = () => screen.getAllByRole('row').slice(1)
  return { ...view, onShowDetails, onApplyModel, rows }
}

describe('ChannelCapabilityProbeTable', () => {
  it('renders every capability with its source for a finished model', () => {
    const { rows, onShowDetails, onApplyModel } = renderTable({
      entries: { 'gpt-4o-mini': { state: 'done', result: doneResult() } },
    })

    const row = rows()[0]
    expect(within(row).getByText('gpt-4o-mini')).toBeInTheDocument()
    expect(within(row).getByText('→ upstream-model')).toBeInTheDocument()
    expect(within(row).getByText('Done')).toBeInTheDocument()
    expect(within(row).getByText('Metadata exists')).toBeInTheDocument()
    // 数值 + 来源标签
    expect(within(row).getByText(formatNumber(128000))).toBeInTheDocument()
    expect(within(row).getByText('Binary search')).toBeInTheDocument()
    expect(within(row).getByText(formatNumber(8192))).toBeInTheDocument()
    expect(within(row).getByText('Error message')).toBeInTheDocument()
    expect(within(row).getByText('Supported')).toBeInTheDocument()
    expect(within(row).getByText('Not supported')).toBeInTheDocument()
    expect(within(row).getByText('low')).toBeInTheDocument()
    expect(within(row).getByText('high')).toBeInTheDocument()
    expect(within(row).getByText('1 / 3 supported')).toBeInTheDocument()
    expect(within(row).getByText('1 inconclusive')).toBeInTheDocument()

    fireEvent.click(within(row).getByRole('button', { name: 'Details' }))
    expect(onShowDetails).toHaveBeenCalledWith('gpt-4o-mini')
    fireEvent.click(within(row).getByRole('button', { name: 'Write metadata' }))
    expect(onApplyModel).toHaveBeenCalledWith('gpt-4o-mini')
  })

  it('shows the running progress and the remaining states', () => {
    const { rows } = renderTable({
      models: ['running', 'starting', 'queued', 'canceled', 'failed', 'empty'],
      entries: {
        running: {
          state: 'running',
          progress: { item: 'context', stage: 'doubling', target: 131072 },
          result: {},
        },
        starting: { state: 'running', progress: null, result: {} },
        queued: { state: 'pending' },
        canceled: { state: 'canceled' },
        failed: { state: 'error', error: 'upstream is unreachable' },
        empty: { state: 'done', result: blankResult() },
      },
    })

    const [running, starting, queued, canceled, failed, empty] = rows()
    expect(
      within(running).getByText(
        `Context length · Doubling ${formatNumber(131072)}`
      )
    ).toBeInTheDocument()
    expect(within(starting).getByText('Probing...')).toBeInTheDocument()
    expect(within(queued).getByText('Queued')).toBeInTheDocument()
    expect(within(canceled).getByText('Cancelled')).toBeInTheDocument()
    expect(within(failed).getByText('Failed')).toBeInTheDocument()
    expect(
      within(failed).getByText('upstream is unreachable')
    ).toBeInTheDocument()
    // 未探测的项以占位符显示，运行中的详情按钮只在已有结果时出现
    expect(within(empty).getAllByText('-')).toHaveLength(6)
    expect(within(queued).queryByRole('button', { name: 'Details' })).toBeNull()
  })

  it('explains limits that could not be determined exactly', () => {
    const { rows } = renderTable({
      models: ['cap', 'inconclusive', 'smaller', 'unpriced'],
      entries: {
        cap: {
          state: 'done',
          result: {
            ...doneResult(),
            metadata: null,
            context: {
              value: null,
              source: null,
              lowerBound: 1048576,
              status: 'cap_reached',
              trace: [],
            },
          },
        },
        inconclusive: {
          state: 'done',
          result: {
            ...doneResult(),
            metadata: null,
            context: {
              value: null,
              source: null,
              lowerBound: 60000,
              status: 'inconclusive',
              error: 'request body too large',
              trace: [],
            },
          },
        },
        smaller: {
          state: 'done',
          result: {
            ...doneResult(),
            metadata: null,
            maxOutput: {
              value: null,
              source: undefined,
              lower_bound: 8192,
              error: 'upstream failure',
              trace: [],
            },
          },
        },
        unpriced: {
          state: 'done',
          result: {
            ...doneResult(),
            metadata: null,
            metadataError: 'upstream /models unavailable',
          },
        },
      },
    })

    const [cap, inconclusive, smaller, unpriced] = rows()
    expect(
      within(cap).getByText(`≥ ${formatNumber(1048576)}`)
    ).toBeInTheDocument()
    expect(
      within(cap).getByText('Every request up to 1M tokens was accepted.')
    ).toBeInTheDocument()
    expect(
      within(inconclusive).getByText(`≥ ${formatNumber(60000)}`)
    ).toBeInTheDocument()
    expect(
      within(inconclusive).getByText('request body too large')
    ).toBeInTheDocument()
    expect(
      within(smaller).getByText(`≥ ${formatNumber(8192)}`)
    ).toBeInTheDocument()
    expect(within(smaller).getByText('upstream failure')).toBeInTheDocument()
    expect(
      within(unpriced).getByText('Upstream metadata unavailable')
    ).toBeInTheDocument()
  })

  it('marks metadata that will be created and shows write results', () => {
    const { rows } = renderTable({
      models: ['fresh', 'written'],
      entries: {
        fresh: {
          state: 'done',
          result: doneResult({
            metadata: { hints: { context_length: 0, max_output_tokens: 0 } },
          }),
        },
        written: { state: 'done', result: doneResult() },
      },
      applyResults: {
        written: { model_name: 'written', action: 'updated' },
      },
    })

    const [fresh, written] = rows()
    expect(within(fresh).getByText('No metadata yet')).toBeInTheDocument()
    expect(within(written).getByText('Metadata updated')).toBeInTheDocument()
    expect(
      within(written).queryByText('Metadata exists')
    ).not.toBeInTheDocument()
  })

  it('shows the matched rule when there is no exact record', () => {
    const hints = { context_length: 0, max_output_tokens: 0 }
    const { rows } = renderTable({
      models: ['gpt-solo', 'gpt-a', 'gpt-b'],
      entries: {
        'gpt-solo': {
          state: 'done',
          result: doneResult({
            metadata: {
              hints,
              rule: {
                id: 1,
                model_name: 'gpt-solo',
                name_rule: 1,
                matched_models: ['gpt-solo'],
                only_this: true,
              },
            },
          }),
        },
        'gpt-a': {
          state: 'done',
          result: doneResult({
            metadata: {
              hints,
              rule: {
                id: 2,
                model_name: 'gpt-',
                name_rule: 1,
                matched_models: ['gpt-a', 'gpt-b'],
                only_this: false,
              },
            },
          }),
        },
        'gpt-b': {
          state: 'done',
          result: doneResult({
            metadata: {
              hints,
              rule: {
                id: 2,
                model_name: 'gpt-',
                name_rule: 1,
                matched_models: ['gpt-a', 'gpt-b'],
                only_this: false,
              },
            },
          }),
        },
      },
      applyResults: {
        'gpt-b': { model_name: 'gpt-b', action: 'updated', target: 'rule' },
      },
    })

    const [solo, shared, updatedRule] = rows()
    // 没有精确记录：徽标显示命中的规则，悬停说明覆盖范围与写入方式
    const soloBadge = within(solo).getByText('Prefix gpt-solo')
    expect(soloBadge).toBeInTheDocument()
    // 徽标文案在内层 span，title 挂在 StatusBadge 根节点上
    expect(soloBadge.parentElement).toHaveAttribute(
      'title',
      'Only matches this model; writing updates this rule.'
    )
    expect(within(solo).queryByText('No metadata yet')).toBeNull()
    const sharedBadge = within(shared).getByText('Prefix gpt-')
    expect(sharedBadge.parentElement).toHaveAttribute(
      'title',
      'Matches {{count}} models: {{models}} You will choose whether to update the rule or create a new record when writing.'
    )
    // 更新规则后的结果与更新精确记录区分开
    expect(within(updatedRule).getByText('Rule updated')).toBeInTheDocument()
    expect(
      within(updatedRule).queryByText('Metadata updated')
    ).not.toBeInTheDocument()
  })

  it('labels reasoning evidence and inconclusive endpoints', () => {
    const { rows } = renderTable({
      models: ['none', 'uncertain'],
      entries: {
        none: {
          state: 'done',
          result: doneResult({
            metadata: null,
            reasoning: { levels: [], options: [], confidence: 'none' },
          }),
        },
        uncertain: {
          state: 'done',
          result: doneResult({
            metadata: null,
            reasoning: { levels: [], options: null, confidence: 'uncertain' },
            endpoints: null,
            endpointsError: 'endpoint probe failed',
          }),
        },
      },
    })

    const [none, uncertain] = rows()
    expect(within(none).getByText('No reasoning levels')).toBeInTheDocument()
    expect(within(uncertain).getByText('Inconclusive')).toBeInTheDocument()
    expect(
      within(uncertain).getByText('endpoint probe failed')
    ).toBeInTheDocument()
  })

  it('renders an empty state when there is nothing to show', () => {
    renderTable({ models: [], entries: {} })
    expect(screen.getByText('No models to probe.')).toBeInTheDocument()
  })

  it('hides the write button while probing is disallowed', () => {
    // 不传入写入回调（探测进行中）：只保留详情按钮
    render(
      <ChannelCapabilityProbeTable
        models={['gpt-4o-mini']}
        entries={{ 'gpt-4o-mini': { state: 'done', result: doneResult() } }}
        onShowDetails={vi.fn()}
      />
    )
    expect(
      screen.queryByRole('button', { name: 'Write metadata' })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Details' })).toBeInTheDocument()
  })
})
