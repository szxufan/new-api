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
import { useState } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../api'
import { EditTagDialog } from './edit-tag-dialog'

vi.mock('../../api', () => ({
  editTagChannels: vi.fn(),
  getAllModels: vi.fn(),
  getGroups: vi.fn(),
  getTagModels: vi.fn(),
}))

vi.mock('../channels-provider', () => ({
  useChannels: () => ({ currentTag: 'tag-a' }),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('sonner', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
    info: vi.fn(),
    warning: vi.fn(),
  },
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((nextResolve) => {
    resolve = nextResolve
  })
  return { promise, resolve }
}

function EditTagHarness() {
  const [open, setOpen] = useState(true)
  return (
    <>
      <button onClick={() => setOpen(true)}>Open tag editor</button>
      <EditTagDialog open={open} onOpenChange={setOpen} />
    </>
  )
}

describe('EditTagDialog - 连续编辑模型', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(api.getAllModels).mockResolvedValue({ success: true, data: [] })
    vi.mocked(api.getGroups).mockResolvedValue({ success: true, data: [] })
    vi.mocked(api.editTagChannels).mockResolvedValue({ success: true })
  })

  it('重新打开时等待最新模型，第二次保存保留第一次新增项', async () => {
    vi.mocked(api.getTagModels).mockResolvedValue({ success: true, data: 'a' })
    render(
      <QueryClientProvider client={new QueryClient()}>
        <EditTagHarness />
      </QueryClientProvider>
    )

    const customModel = await screen.findByPlaceholderText(
      'Custom model (comma-separated)'
    )
    fireEvent.change(customModel, { target: { value: 'b' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
    await waitFor(() =>
      expect(api.editTagChannels).toHaveBeenNthCalledWith(1, {
        tag: 'tag-a',
        models: 'a,b',
      })
    )

    const refreshed = deferred<{ success: boolean; data: string }>()
    vi.mocked(api.getTagModels).mockReturnValue(refreshed.promise)
    fireEvent.click(screen.getByRole('button', { name: 'Open tag editor' }))

    await waitFor(() =>
      expect(
        screen.queryByPlaceholderText('Custom model (comma-separated)')
      ).not.toBeInTheDocument()
    )
    refreshed.resolve({ success: true, data: 'a,b' })

    const nextCustomModel = await screen.findByPlaceholderText(
      'Custom model (comma-separated)'
    )
    fireEvent.change(nextCustomModel, { target: { value: 'c' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))
    fireEvent.click(screen.getByRole('button', { name: 'Save Changes' }))

    await waitFor(() =>
      expect(api.editTagChannels).toHaveBeenNthCalledWith(2, {
        tag: 'tag-a',
        models: 'a,b,c',
      })
    )
  })

  // models 参数是整体覆盖：基线没加载出来就允许保存，会把渠道原有的其他模型全部冲掉
  async function expectSaveBlockedWithoutModelsBaseline() {
    render(
      <QueryClientProvider
        client={
          new QueryClient({ defaultOptions: { queries: { retry: false } } })
        }
      >
        <EditTagHarness />
      </QueryClientProvider>
    )

    const customModel = await screen.findByPlaceholderText(
      'Custom model (comma-separated)'
    )
    fireEvent.change(customModel, { target: { value: 'b' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add' }))

    expect(
      screen.getByRole('button', { name: 'Save Changes' })
    ).toBeDisabled()
    expect(api.editTagChannels).not.toHaveBeenCalled()
  }

  it('模型基线请求失败时不能保存', async () => {
    vi.mocked(api.getTagModels).mockRejectedValue(new Error('network error'))
    await expectSaveBlockedWithoutModelsBaseline()
  })

  it('模型基线业务失败时同样不能保存', async () => {
    vi.mocked(api.getTagModels).mockResolvedValue({
      success: false,
      message: 'boom',
    })
    await expectSaveBlockedWithoutModelsBaseline()
  })
})
