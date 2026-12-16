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
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../api'
import { modelsQueryKeys, vendorsQueryKeys } from '../../lib'
import * as provider from '../models-provider'
import { SyncWizardDialog } from './sync-wizard-dialog'

vi.mock('../../api', () => ({
  previewUpstreamDiff: vi.fn(),
  syncUpstream: vi.fn(),
}))

vi.mock('../models-provider', () => ({
  useModels: vi.fn(),
}))

// jsdom 未实现 matchMedia，直接固定为非移动端
vi.mock('@/hooks/use-mobile', () => ({
  useIsMobile: () => false,
}))

const translationMock = vi.hoisted(() => ({
  t: vi.fn((key: string) => key),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => translationMock,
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

describe('SyncWizardDialog - 导入前二次确认', () => {
  const setOpen = vi.fn()
  const setUpstreamConflicts = vi.fn()
  const setSyncWizardOptions = vi.fn()

  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(provider.useModels).mockReturnValue({
      setOpen,
      setUpstreamConflicts,
      setSyncWizardOptions,
      syncWizardOptions: { locale: 'zh', source: 'official' },
    } as unknown as ReturnType<typeof provider.useModels>)
  })

  function renderDialog(open = true, onOpenChange: (open: boolean) => void = () => {}) {
    return render(
      <QueryClientProvider client={new QueryClient()}>
        <SyncWizardDialog open={open} onOpenChange={onOpenChange} />
      </QueryClientProvider>
    )
  }

  function dialogElement(open: boolean, onOpenChange: (open: boolean) => void) {
    return (
      <QueryClientProvider client={new QueryClient()}>
        <SyncWizardDialog open={open} onOpenChange={onOpenChange} />
      </QueryClientProvider>
    )
  }

  it('预览后先展示确认摘要，确认后才执行导入并进入冲突处理', async () => {
    const user = userEvent.setup()
    const conflicts = [
      {
        model_name: 'model-a',
        fields: [{ field: 'context_length', local: 0, upstream: 128000 }],
      },
    ]
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: {
        missing: ['model-b'],
        missing_vendors: ['Vendor X'],
        conflicts,
        capabilities_available: true,
      },
    })
    vi.mocked(api.syncUpstream).mockResolvedValue({
      success: true,
      data: {
        created_models: 1,
        created_vendors: 1,
        capabilities_available: true,
      },
    })

    renderDialog()

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))

    expect(api.previewUpstreamDiff).toHaveBeenCalledWith({
      locale: 'zh',
      source: 'official',
    })
    expect(
      (await screen.findAllByText('Models to create')).length
    ).toBeGreaterThan(0)
    expect(screen.getByText('model-b')).toBeInTheDocument()
    expect(screen.getByText('Vendor X')).toBeInTheDocument()
    // 二次确认前不得执行导入
    expect(api.syncUpstream).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', { name: /Confirm Import/ }))

    await waitFor(() => {
      expect(api.syncUpstream).toHaveBeenCalledWith({
        locale: 'zh',
        source: 'official',
        expected_missing_models: ['model-b'],
      })
    })
    expect(setUpstreamConflicts).toHaveBeenCalledWith(conflicts)
    expect(setOpen).toHaveBeenCalledWith('upstream-conflict')
  })

  it('无缺失模型且无冲突时确认按钮不可用', async () => {
    const user = userEvent.setup()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: {
        missing: [],
        missing_vendors: [],
        conflicts: [],
        capabilities_available: true,
      },
    })

    renderDialog()
    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))

    expect(
      await screen.findByText('Everything is up to date')
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /Confirm Import/ })
    ).toBeDisabled()
  })

  it('旧预览响应不能覆盖重新打开后的向导', async () => {
    const user = userEvent.setup()
    const pending = deferred<Awaited<ReturnType<typeof api.previewUpstreamDiff>>>()
    vi.mocked(api.previewUpstreamDiff).mockReturnValue(pending.promise)
    const onOpenChange = vi.fn()
    const { rerender } = renderDialog(true, onOpenChange)

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    rerender(dialogElement(false, onOpenChange))
    rerender(dialogElement(true, onOpenChange))

    await act(async () => {
      pending.resolve({
        success: true,
        data: { missing: ['stale-model'], conflicts: [] },
      })
      await pending.promise
    })

    expect(
      screen.getByRole('button', { name: /Preview Changes/ })
    ).toBeInTheDocument()
    expect(screen.queryByText('stale-model')).not.toBeInTheDocument()
  })

  it('旧导入完成不能关闭或替换新一轮向导', async () => {
    const user = userEvent.setup()
    const pending = deferred<Awaited<ReturnType<typeof api.syncUpstream>>>()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: { missing: ['model-a'], conflicts: [] },
    })
    vi.mocked(api.syncUpstream).mockReturnValue(pending.promise)
    const onOpenChange = vi.fn()
    const { rerender } = renderDialog(true, onOpenChange)

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(await screen.findByRole('button', { name: /Confirm Import/ }))
    rerender(dialogElement(false, onOpenChange))
    rerender(dialogElement(true, onOpenChange))

    await act(async () => {
      pending.resolve({
        success: true,
        data: { created_models: 1, capabilities_available: true },
      })
      await pending.promise
    })

    expect(onOpenChange).not.toHaveBeenCalledWith(false)
    expect(setOpen).not.toHaveBeenCalledWith('upstream-conflict')
    expect(
      screen.getByRole('button', { name: /Preview Changes/ })
    ).toBeInTheDocument()
  })

  it('确认导入使用预览时的选项和模型快照', async () => {
    const user = userEvent.setup()
    const pending = deferred<Awaited<ReturnType<typeof api.previewUpstreamDiff>>>()
    vi.mocked(api.previewUpstreamDiff).mockReturnValue(pending.promise)
    vi.mocked(api.syncUpstream).mockResolvedValue({
      success: true,
      data: { created_models: 1, capabilities_available: true },
    })
    renderDialog()

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(screen.getByRole('radio', { name: 'English' }))
    await act(async () => {
      pending.resolve({
        success: true,
        data: { missing: ['model-a'], conflicts: [] },
      })
      await pending.promise
    })
    await user.click(screen.getByRole('button', { name: /Confirm Import/ }))

    await waitFor(() =>
      expect(api.syncUpstream).toHaveBeenCalledWith({
        locale: 'zh',
        source: 'official',
        expected_missing_models: ['model-a'],
      })
    )
  })

  it('导入跳过的模型必须明确提示', async () => {
    const user = userEvent.setup()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: { missing: ['model-a'], conflicts: [] },
    })
    vi.mocked(api.syncUpstream).mockResolvedValue({
      success: true,
      data: {
        created_models: 0,
        skipped_models: ['model-a'],
        capabilities_available: true,
      },
    })
    renderDialog()

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(await screen.findByRole('button', { name: /Confirm Import/ }))

    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        'Some models could not be imported: {{models}}'
      )
    )
  })

  it('跳过提示只包含预览清单内的模型', async () => {
    const user = userEvent.setup()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: { missing: ['model-a'], conflicts: [] },
    })
    vi.mocked(api.syncUpstream).mockResolvedValue({
      success: true,
      data: {
        created_models: 0,
        // custom-model 本地缺失但上游没有，从未出现在预览清单中
        skipped_models: ['model-a', 'custom-model'],
        capabilities_available: true,
      },
    })
    renderDialog()

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(await screen.findByRole('button', { name: /Confirm Import/ }))

    await waitFor(() => expect(toast.warning).toHaveBeenCalledTimes(1))
    expect(translationMock.t).toHaveBeenCalledWith(
      'Some models could not be imported: {{models}}',
      { models: 'model-a' }
    )
  })

  it('预览清单外的模型被跳过时不提示', async () => {
    const user = userEvent.setup()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: { missing: ['model-a'], conflicts: [] },
    })
    vi.mocked(api.syncUpstream).mockResolvedValue({
      success: true,
      data: {
        created_models: 1,
        skipped_models: ['custom-model'],
        capabilities_available: true,
      },
    })
    renderDialog()

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(await screen.findByRole('button', { name: /Confirm Import/ }))

    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('导入进行中关闭向导，完成后仍要刷新列表缓存', async () => {
    const user = userEvent.setup()
    const pending = deferred<Awaited<ReturnType<typeof api.syncUpstream>>>()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: { missing: ['model-a'], conflicts: [] },
    })
    vi.mocked(api.syncUpstream).mockReturnValue(pending.promise)
    const queryClient = new QueryClient()
    const invalidateQueries = vi.spyOn(queryClient, 'invalidateQueries')
    const onOpenChange = vi.fn()
    const dialog = (open: boolean) => (
      <QueryClientProvider client={queryClient}>
        <SyncWizardDialog open={open} onOpenChange={onOpenChange} />
      </QueryClientProvider>
    )
    const { rerender } = render(dialog(true))

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(await screen.findByRole('button', { name: /Confirm Import/ }))
    rerender(dialog(false))

    await act(async () => {
      pending.resolve({
        success: true,
        data: { created_models: 1, capabilities_available: true },
      })
      await pending.promise
    })

    // 服务端已创建模型，列表缓存必须失效
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: modelsQueryKeys.lists(),
    })
    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: vendorsQueryKeys.lists(),
    })
    // 弹窗已关闭，过期响应不得再弹提示或回调关闭
    expect(toast.success).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalled()
  })

  it('导入失败的过期响应既不刷新缓存也不弹提示', async () => {
    const user = userEvent.setup()
    const pending = deferred<Awaited<ReturnType<typeof api.syncUpstream>>>()
    vi.mocked(api.previewUpstreamDiff).mockResolvedValue({
      success: true,
      data: { missing: ['model-a'], conflicts: [] },
    })
    vi.mocked(api.syncUpstream).mockReturnValue(pending.promise)
    const queryClient = new QueryClient()
    const invalidateQueries = vi.spyOn(queryClient, 'invalidateQueries')
    const onOpenChange = vi.fn()
    const dialog = (open: boolean) => (
      <QueryClientProvider client={queryClient}>
        <SyncWizardDialog open={open} onOpenChange={onOpenChange} />
      </QueryClientProvider>
    )
    const { rerender } = render(dialog(true))

    await user.click(screen.getByRole('button', { name: /Preview Changes/ }))
    await user.click(await screen.findByRole('button', { name: /Confirm Import/ }))
    rerender(dialog(false))

    await act(async () => {
      pending.resolve({ success: false, message: 'upstream unavailable' })
      await pending.promise
    })

    expect(invalidateQueries).not.toHaveBeenCalled()
    expect(toast.error).not.toHaveBeenCalled()
    expect(onOpenChange).not.toHaveBeenCalled()
  })
})
