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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import * as api from '../../api'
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

  function renderDialog() {
    return render(
      <QueryClientProvider client={new QueryClient()}>
        <SyncWizardDialog open onOpenChange={() => {}} />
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
})
