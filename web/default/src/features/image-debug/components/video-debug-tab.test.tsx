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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { VideoDebugTab } from './video-debug-tab'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      options
        ? key.replace(/\{\{(\w+)\}\}/g, (_, name) => String(options[name]))
        : key,
  }),
}))

vi.mock('../api', () => ({
  createVideo: vi.fn(),
  fetchVideo: vi.fn(),
  getUserGroups: vi.fn(async () => [
    { label: 'default', value: 'default', ratio: 1 },
  ]),
  getUserModels: vi.fn(async () => [
    { label: 'happywan', value: 'happywan' },
    { label: 'wan3.0-video', value: 'wan3.0-video' },
  ]),
}))

// 与模型切换无关的重型组件打桩；模型选择器换成原生 select 以便切换
vi.mock('./prompt-optimizer', () => ({ PromptOptimizer: () => null }))
vi.mock('@/components/ui/scroll-area', () => ({
  ScrollArea: ({ children }: { children: React.ReactNode }) => (
    <div>{children}</div>
  ),
}))
vi.mock('@/components/model-group-selector', () => ({
  ModelSelector: ({
    selectedModel,
    models,
    onModelChange,
  }: {
    selectedModel: string
    models: { value: string; label: string }[]
    onModelChange: (value: string) => void
  }) => (
    <select
      data-testid='model-select'
      value={selectedModel}
      onChange={(e) => onModelChange(e.target.value)}
    >
      {models.map((m) => (
        <option key={m.value} value={m.value}>
          {m.label}
        </option>
      ))}
    </select>
  ),
  GroupSelector: () => null,
}))

function renderTab() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <VideoDebugTab />
    </QueryClientProvider>
  )
}

/** 取某个字段 label 所在控件组里的原生 select（沿用旧控件未关联 htmlFor 的写法） */
function selectNear(label: string): HTMLSelectElement {
  const container = screen.getByText(label).closest('div')
  const select = container?.querySelector('select')
  if (!select) throw new Error(`select not found near label: ${label}`)
  return select
}

/** 等待模型列表加载完成，默认选中首个模型 happywan */
async function waitForHappyWan() {
  await waitFor(() =>
    expect(screen.getByLabelText('Task Type')).toBeInTheDocument()
  )
}

describe('VideoDebugTab · 切换模型时收敛超限参数', () => {
  it('HappyWan 的 21:9 与 45 秒切到其他模型后回到该模型的范围', async () => {
    renderTab()
    await waitForHappyWan()

    fireEvent.change(selectNear('Aspect Ratio'), {
      target: { value: '21:9' },
    })
    fireEvent.change(screen.getByRole('spinbutton'), {
      target: { value: '45' },
    })
    expect(selectNear('Aspect Ratio')).toHaveValue('21:9')
    expect(screen.getByRole('spinbutton')).toHaveValue(45)

    fireEvent.change(screen.getByTestId('model-select'), {
      target: { value: 'wan3.0-video' },
    })

    await waitFor(() => {
      expect(screen.queryByLabelText('Task Type')).not.toBeInTheDocument()
    })
    expect(selectNear('Aspect Ratio')).toHaveValue('')
    expect(screen.getByRole('spinbutton')).toHaveValue(30)
    expect(
      screen.getByText('2-30 seconds, or -1 for smart duration.')
    ).toBeInTheDocument()
  })

  it('范围内的参数在切换模型时保持不变', async () => {
    renderTab()
    await waitForHappyWan()

    fireEvent.change(selectNear('Aspect Ratio'), {
      target: { value: '9:16' },
    })
    fireEvent.change(screen.getByRole('spinbutton'), { target: { value: '8' } })

    fireEvent.change(screen.getByTestId('model-select'), {
      target: { value: 'wan3.0-video' },
    })
    await waitFor(() =>
      expect(
        screen.getByText('2-30 seconds, or -1 for smart duration.')
      ).toBeInTheDocument()
    )

    expect(selectNear('Aspect Ratio')).toHaveValue('9:16')
    expect(screen.getByRole('spinbutton')).toHaveValue(8)
  })

  it('切回 HappyWan 后 21:9 重新可选', async () => {
    renderTab()
    await waitForHappyWan()
    fireEvent.change(screen.getByTestId('model-select'), {
      target: { value: 'wan3.0-video' },
    })
    await waitFor(() =>
      expect(
        screen.getByText('2-30 seconds, or -1 for smart duration.')
      ).toBeInTheDocument()
    )
    expect(
      Array.from(selectNear('Aspect Ratio').options).map((o) => o.value)
    ).not.toContain('21:9')

    fireEvent.change(screen.getByTestId('model-select'), {
      target: { value: 'happywan' },
    })
    await waitForHappyWan()
    expect(
      Array.from(selectNear('Aspect Ratio').options).map((o) => o.value)
    ).toContain('21:9')
  })
})
