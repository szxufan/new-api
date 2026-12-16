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
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../api'
import { modelsQueryKeys, vendorsQueryKeys } from '../../lib'
import * as provider from '../models-provider'
import { UpstreamConflictDialog } from './upstream-conflict-dialog'

vi.mock('../../api', () => ({ applyUpstreamOverwrite: vi.fn() }))
vi.mock('../models-provider', () => ({ useModels: vi.fn() }))
vi.mock('@/hooks/use-mobile', () => ({ useIsMobile: () => false }))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((nextResolve) => {
    resolve = nextResolve
  })
  return { promise, resolve }
}

function conflict(modelName: string) {
  return {
    model_name: modelName,
    fields: [{ field: 'context_length', local: 1, upstream: 2 }],
  }
}

describe('UpstreamConflictDialog - 连续冲突处理', () => {
  beforeEach(() => vi.clearAllMocks())

  it('旧覆盖请求完成不能清空或关闭新一轮冲突', async () => {
    const user = userEvent.setup()
    const pending =
      deferred<Awaited<ReturnType<typeof api.applyUpstreamOverwrite>>>()
    vi.mocked(api.applyUpstreamOverwrite).mockReturnValue(pending.promise)
    const setUpstreamConflicts = vi.fn()
    const onOpenChange = vi.fn()
    let currentConflicts = [conflict('model-a')]
    vi.mocked(provider.useModels).mockImplementation(
      () =>
        ({
          upstreamConflicts: currentConflicts,
          setUpstreamConflicts,
          syncWizardOptions: { locale: 'zh', source: 'official' },
        }) as unknown as ReturnType<typeof provider.useModels>
    )

    const queryClient = new QueryClient()
    const dialog = (open: boolean) => (
      <QueryClientProvider client={queryClient}>
        <UpstreamConflictDialog open={open} onOpenChange={onOpenChange} />
      </QueryClientProvider>
    )
    const { rerender } = render(dialog(true))

    await user.click(
      screen.getByRole('button', { name: 'Select capability fields' })
    )
    await user.click(screen.getByRole('button', { name: 'Apply Overwrite' }))

    currentConflicts = []
    rerender(dialog(false))
    currentConflicts = [conflict('model-b')]
    rerender(dialog(true))
    expect(screen.getByText('model-b')).toBeInTheDocument()

    await act(async () => {
      pending.resolve({ success: true, data: {} })
      await pending.promise
    })

    expect(setUpstreamConflicts).not.toHaveBeenCalledWith([])
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(screen.getByText('model-b')).toBeInTheDocument()
  })

  it('覆盖进行中关闭对话框，完成后仍要刷新列表缓存', async () => {
    const user = userEvent.setup()
    const pending =
      deferred<Awaited<ReturnType<typeof api.applyUpstreamOverwrite>>>()
    vi.mocked(api.applyUpstreamOverwrite).mockReturnValue(pending.promise)
    const setUpstreamConflicts = vi.fn()
    const onOpenChange = vi.fn()
    // 与真实 provider 一样保持引用稳定，否则每次渲染都会触发重置 effect
    const upstreamConflicts = [conflict('model-a')]
    vi.mocked(provider.useModels).mockImplementation(
      () =>
        ({
          upstreamConflicts,
          setUpstreamConflicts,
          syncWizardOptions: { locale: 'zh', source: 'official' },
        }) as unknown as ReturnType<typeof provider.useModels>
    )

    const queryClient = new QueryClient()
    const invalidateQueries = vi.spyOn(queryClient, 'invalidateQueries')
    const dialog = (open: boolean) => (
      <QueryClientProvider client={queryClient}>
        <UpstreamConflictDialog open={open} onOpenChange={onOpenChange} />
      </QueryClientProvider>
    )
    const { rerender } = render(dialog(true))

    await user.click(
      screen.getByRole('button', { name: 'Select capability fields' })
    )
    await user.click(screen.getByRole('button', { name: 'Apply Overwrite' }))
    rerender(dialog(false))

    await act(async () => {
      pending.resolve({ success: true, data: {} })
      await pending.promise
    })

    // 服务端已覆盖字段，列表缓存必须失效
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: modelsQueryKeys.lists(),
    })
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: vendorsQueryKeys.lists(),
    })
    // 弹窗已关闭，过期响应不得再弹提示或回调关闭
    expect(toast.success).not.toHaveBeenCalled()
    expect(setUpstreamConflicts).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalled()
  })
})
