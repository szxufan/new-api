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
import { useEffect, useState } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../api'
import type { Channel } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { OllamaModelsDialog } from './ollama-models-dialog'

vi.mock('../../api', () => ({
  deleteOllamaModel: vi.fn(),
  fetchModels: vi.fn(),
  fetchUpstreamModels: vi.fn(),
  updateChannel: vi.fn(),
}))

vi.mock('@/lib/api', () => ({ getCommonHeaders: () => ({}) }))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() },
}))

const channel = {
  id: 1,
  name: 'Ollama',
  type: 4,
  base_url: 'http://ollama.local',
  models: 'a',
} as Channel

function OllamaHarness() {
  const { setCurrentRow } = useChannels()
  useEffect(() => {
    setCurrentRow(channel)
  }, [setCurrentRow])
  return <OllamaModelsDialog open onOpenChange={() => {}} />
}

function ToggleableOllamaHarness() {
  const { setCurrentRow } = useChannels()
  const [open, setOpen] = useState(true)
  useEffect(() => {
    setCurrentRow(channel)
  }, [setCurrentRow])
  return (
    <>
      <button onClick={() => setOpen(false)}>Close dialog</button>
      <button onClick={() => setOpen(true)}>Open dialog</button>
      <OllamaModelsDialog open={open} onOpenChange={setOpen} />
    </>
  )
}

describe('OllamaModelsDialog - 连续追加模型', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.fetchModels).mockResolvedValue({
      success: true,
      message: '',
      data: ['a', 'b', 'c'],
    })
    vi.mocked(api.updateChannel).mockResolvedValue({ success: true })
  })

  it('第二次追加应保留第一次新增的模型', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <OllamaHarness />
        </ChannelsProvider>
      </QueryClientProvider>
    )

    fireEvent.click(
      await screen.findByRole('button', { name: 'Clear selection' })
    )
    fireEvent.click(
      await screen.findByRole('checkbox', { name: 'Select model b' })
    )
    fireEvent.click(screen.getByRole('button', { name: 'Append to channel' }))
    await waitFor(() =>
      expect(api.updateChannel).toHaveBeenNthCalledWith(1, 1, {
        models: 'a,b',
      })
    )

    fireEvent.click(screen.getByRole('button', { name: 'Clear selection' }))
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select model c' }))
    fireEvent.click(screen.getByRole('button', { name: 'Append to channel' }))

    await waitFor(() =>
      expect(api.updateChannel).toHaveBeenNthCalledWith(2, 1, {
        models: 'a,b,c',
      })
    )
  })
})

describe('OllamaModelsDialog - 关闭后重新打开', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.fetchModels).mockResolvedValue({
      success: true,
      message: '',
      data: ['a', 'b', 'c'],
    })
  })

  it('应重置搜索、拉取输入和勾选，并重新拉取模型', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ChannelsProvider>
          <ToggleableOllamaHarness />
        </ChannelsProvider>
      </QueryClientProvider>
    )

    // 首轮加载完成后默认全选
    await waitFor(() =>
      expect(
        screen.getByRole('checkbox', { name: 'Select model b' })
      ).toBeChecked()
    )
    fireEvent.click(screen.getByRole('checkbox', { name: 'Select model b' }))
    fireEvent.change(screen.getByPlaceholderText('Search models...'), {
      target: { value: 'zzz' },
    })
    fireEvent.change(screen.getByPlaceholderText('e.g. llama3.1:8b'), {
      target: { value: 'llama-x' },
    })

    // 模态框打开时外部节点带有 aria-hidden，需要显式包含隐藏元素
    fireEvent.click(
      screen.getByRole('button', { name: 'Close dialog', hidden: true })
    )
    expect(
      screen.queryByPlaceholderText('Search models...')
    ).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Open dialog' }))

    expect(await screen.findByPlaceholderText('Search models...')).toHaveValue(
      ''
    )
    expect(screen.getByPlaceholderText('e.g. llama3.1:8b')).toHaveValue('')
    expect(api.fetchModels).toHaveBeenCalledTimes(2)
    // 上一轮取消的勾选不能带入新一轮
    await waitFor(() =>
      expect(
        screen.getByRole('checkbox', { name: 'Select model b' })
      ).toBeChecked()
    )
  })
})
