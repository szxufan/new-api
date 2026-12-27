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
import { render, screen } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import type { TaskLog } from '../../types'
import { TaskDetailsDialog } from './task-details-dialog'

function makeTaskLog(properties: TaskLog['properties']): TaskLog {
  return {
    id: 1,
    user_id: 1,
    platform: 'suno',
    task_id: 'task_123',
    action: 'MUSIC',
    channel_id: 1,
    submit_time: 0,
    status: 'SUCCESS',
    properties,
  } as unknown as TaskLog
}

describe('TaskDetailsDialog upstream served model', () => {
  it('shows upstream model when served_by_model differs from origin and actual model', () => {
    render(
      <TaskDetailsDialog
        log={makeTaskLog({
          origin_model_name: 'gpt-4o',
          upstream_model_name: 'gpt-4o-2024-08-06',
          served_by_model: 'gpt-4o-2024-11-20',
        })}
        isAdmin={true}
        open={true}
        onOpenChange={vi.fn()}
      />
    )

    expect(screen.getByText('Actual Model')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-08-06')).toBeInTheDocument()
    expect(screen.getByText('Upstream Model')).toBeInTheDocument()
    expect(screen.getByText('gpt-4o-2024-11-20')).toBeInTheDocument()
  })

  it('hides upstream model when it matches origin or actual model', () => {
    render(
      <TaskDetailsDialog
        log={makeTaskLog({
          origin_model_name: 'gpt-4o',
          upstream_model_name: 'gpt-4o-2024-08-06',
          served_by_model: 'gpt-4o-2024-08-06',
        })}
        isAdmin={true}
        open={true}
        onOpenChange={vi.fn()}
      />
    )

    expect(screen.queryByText('Upstream Model')).toBeNull()
  })
})
