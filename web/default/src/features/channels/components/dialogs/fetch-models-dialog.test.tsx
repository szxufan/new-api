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
import { useEffect } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../api'
import type { Channel } from '../../types'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { FetchModelsDialog } from './fetch-models-dialog'

vi.mock('../../api', () => ({
  fetchUpstreamModels: vi.fn(),
  updateChannel: vi.fn(),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const channel = {
  id: 1,
  name: 'Test Channel',
  models: 'a',
} as Channel

function FetchModelsHarness() {
  const { open, setOpen, currentRow, setCurrentRow } = useChannels()

  useEffect(() => {
    setCurrentRow(channel)
  }, [setCurrentRow])

  return (
    <>
      <button onClick={() => setOpen('fetch-models')}>Open fetch</button>
      <FetchModelsDialog
        open={open === 'fetch-models'}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setOpen(null)
        }}
      />
      <div data-testid='current-models'>{currentRow?.models}</div>
    </>
  )
}

function renderDialog() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>
      <ChannelsProvider>
        <FetchModelsHarness />
      </ChannelsProvider>
    </QueryClientProvider>
  )
}

describe('FetchModelsDialog - 连续获取模型', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.fetchUpstreamModels).mockResolvedValue({
      success: true,
      message: '',
      data: ['a', 'b', 'c'],
    })
    vi.mocked(api.updateChannel).mockResolvedValue({ success: true })
  })

  it('第二次保存应保留第一次新增的模型', async () => {
    renderDialog()

    fireEvent.click(screen.getByRole('button', { name: 'Open fetch' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: 'b' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save Models' }))

    await waitFor(() =>
      expect(api.updateChannel).toHaveBeenNthCalledWith(1, 1, {
        models: 'a,b',
      })
    )

    fireEvent.click(screen.getByRole('button', { name: 'Open fetch' }))
    await waitFor(() =>
      expect(api.fetchUpstreamModels).toHaveBeenCalledTimes(2)
    )
    fireEvent.click(await screen.findByRole('checkbox', { name: 'c' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save Models' }))

    await waitFor(() =>
      expect(api.updateChannel).toHaveBeenNthCalledWith(2, 1, {
        models: 'a,b,c',
      })
    )
  })
})
