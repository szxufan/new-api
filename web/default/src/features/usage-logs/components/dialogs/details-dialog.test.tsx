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
import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { DetailsDialog } from './details-dialog'
import type { UsageLog } from '../../data/schema'

function makeConsumeLog(other: Record<string, unknown>): UsageLog {
  return {
    id: 1,
    user_id: 1,
    created_at: 0,
    type: 2,
    content: '',
    username: 'test-user',
    token_name: 'sk-test',
    model_name: 'gpt-4',
    quota: 1000,
    prompt_tokens: 100,
    completion_tokens: 50,
    use_time: 1,
    is_stream: false,
    channel: 1,
    channel_name: 'test-channel',
    token_id: 1,
    group: 'default',
    other: JSON.stringify(other),
  } as unknown as UsageLog
}

function renderDialog(other: Record<string, unknown>) {
  return render(
    <DetailsDialog
      log={makeConsumeLog(other)}
      isAdmin={true}
      open={true}
      onOpenChange={vi.fn()}
    />
  )
}

describe('DetailsDialog billing breakdown with channel price factors', () => {
  it('shows channel price factor rows when other.channel_price_factors is present', () => {
    renderDialog({
      model_ratio: 1,
      completion_ratio: 2,
      group_ratio: 1,
      channel_price_factors: {
        total: 0.9,
        time_window: 0.8,
        input: 0.5,
      },
    })

    expect(screen.getByText('Billing Details')).toBeInTheDocument()
    expect(screen.getByText('Total Factor')).toBeInTheDocument()
    expect(screen.getByText('0.9000x')).toBeInTheDocument()
    expect(screen.getByText('Time Window Factor')).toBeInTheDocument()
    expect(screen.getByText('0.8000x')).toBeInTheDocument()
    expect(screen.getByText('Input Factor')).toBeInTheDocument()
    expect(screen.getByText('0.5000x')).toBeInTheDocument()
  })

  it('hides channel price factor rows when absent (legacy logs)', () => {
    renderDialog({
      model_ratio: 1,
      completion_ratio: 2,
      group_ratio: 1,
    })

    expect(screen.getByText('Billing Details')).toBeInTheDocument()
    expect(screen.queryByText('Total Factor')).toBeNull()
    expect(screen.queryByText('Input Factor')).toBeNull()
  })
})

describe('DetailsDialog upstream served model (X-Served-By)', () => {
  it('shows upstream model row alongside model mapping for admin', () => {
    renderDialog({
      is_model_mapped: true,
      upstream_model_name: 'gpt-4o-2024-08-06',
      served_by_model: 'gpt-4o-2024-11-20',
    })

    expect(screen.getByText('Model Mapping')).toBeInTheDocument()
    expect(screen.getByText('Actual Model')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-08-06')).toBeInTheDocument()
    expect(screen.getByText('Upstream Model')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-11-20')).toBeInTheDocument()
  })

  it('shows upstream model section even without model mapping', () => {
    renderDialog({ served_by_model: 'gpt-4o-2024-11-20' })

    expect(screen.getByText('Model Mapping')).toBeInTheDocument()
    expect(screen.getByText('Upstream Model')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-11-20')).toBeInTheDocument()
    expect(screen.queryByText('Actual Model')).toBeNull()
  })

  it('does not render duplicate upstream model rows', () => {
    renderDialog({
      is_model_mapped: true,
      upstream_model_name: 'gpt-4o-2024-08-06',
      served_by_model: 'gpt-4o-2024-08-06',
    })

    expect(screen.getByText('Model Mapping')).toBeInTheDocument()
    expect(screen.queryByText('Upstream Model')).toBeNull()
  })

  it('hides upstream model from non-admin users', () => {
    render(
      <DetailsDialog
        log={makeConsumeLog({ served_by_model: 'gpt-4o-2024-11-20' })}
        isAdmin={false}
        open={true}
        onOpenChange={vi.fn()}
      />
    )

    expect(screen.queryByText('Model Mapping')).toBeNull()
    expect(screen.queryByText('Upstream Model')).toBeNull()
  })
})
