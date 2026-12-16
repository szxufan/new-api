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
import { describe, expect, it, vi } from 'vitest'
import { UpstreamUpdateDialog } from './upstream-update-dialog'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

describe('UpstreamUpdateDialog - 多次打开', () => {
  it('新一轮更新只提交本轮模型，不带入上一轮选择', async () => {
    const onConfirm = vi.fn()
    const onCancel = vi.fn()
    const { rerender } = render(
      <UpstreamUpdateDialog
        open={false}
        addModels={[]}
        removeModels={[]}
        preferredTab='add'
        confirmLoading={false}
        onConfirm={onConfirm}
        onCancel={onCancel}
      />
    )

    rerender(
      <UpstreamUpdateDialog
        open
        addModels={['a']}
        removeModels={[]}
        preferredTab='add'
        confirmLoading={false}
        onConfirm={onConfirm}
        onCancel={onCancel}
      />
    )
    const firstModel = await screen.findByRole('checkbox', { name: 'a' })
    await waitFor(() => expect(firstModel).toBeChecked())
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }))
    expect(onConfirm).toHaveBeenLastCalledWith({
      addModels: ['a'],
      removeModels: [],
    })

    rerender(
      <UpstreamUpdateDialog
        open={false}
        addModels={[]}
        removeModels={[]}
        preferredTab='add'
        confirmLoading={false}
        onConfirm={onConfirm}
        onCancel={onCancel}
      />
    )
    rerender(
      <UpstreamUpdateDialog
        open
        addModels={['c']}
        removeModels={[]}
        preferredTab='add'
        confirmLoading={false}
        onConfirm={onConfirm}
        onCancel={onCancel}
      />
    )

    await waitFor(() =>
      expect(screen.getByRole('checkbox', { name: 'c' })).toBeChecked()
    )
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }))
    expect(onConfirm).toHaveBeenLastCalledWith({
      addModels: ['c'],
      removeModels: [],
    })
  })
})
