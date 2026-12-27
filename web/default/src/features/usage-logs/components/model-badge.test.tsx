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
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import { ModelBadge } from './model-badge'

vi.mock('@/lib/lobe-icon', () => ({
  getLobeIcon: () => null,
}))

describe('ModelBadge', () => {
  it('renders plain badge when no mapped or upstream model exists', () => {
    render(<ModelBadge modelName='gpt-4o' />)

    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('shows upstream model in popover when only servedByModel exists', async () => {
    render(<ModelBadge modelName='gpt-4o' servedByModel='gpt-4o-2024-11-20' />)

    fireEvent.click(screen.getByRole('button'))
    expect(await screen.findByText('Upstream Model:')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    expect(screen.getByText('Request Model:')).toBeInTheDocument()
    expect(screen.queryByText('Actual Model:')).toBeNull()
  })

  it('shows actual and upstream models together when both differ', async () => {
    render(
      <ModelBadge
        modelName='gpt-4o'
        actualModel='gpt-4o-2024-08-06'
        servedByModel='gpt-4o-2024-11-20'
      />
    )

    fireEvent.click(screen.getByRole('button'))
    expect(await screen.findByText('Actual Model:')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-08-06')).toBeInTheDocument()
    expect(screen.getByText('Upstream Model:')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-11-20')).toBeInTheDocument()
  })
})
