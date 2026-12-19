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
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '@/lib/api'
import { testChannelDetailed } from './api'

vi.mock('@/lib/api', () => ({
  api: {
    post: vi.fn(),
  },
}))

const mockedPost = vi.mocked(api.post)

describe('testChannelDetailed', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('skips the global error handler so intentional cancellation stays silent', async () => {
    mockedPost.mockResolvedValue({ data: { success: true } })
    const controller = new AbortController()

    await testChannelDetailed(
      7,
      { model: 'gpt-4o-mini', endpoint_type: 'openai' },
      controller.signal
    )

    expect(mockedPost).toHaveBeenCalledWith(
      '/api/channel/test/7/detailed',
      { model: 'gpt-4o-mini', endpoint_type: 'openai' },
      { signal: controller.signal, skipErrorHandler: true }
    )
  })

  it('passes the selected test items through to the backend', async () => {
    mockedPost.mockResolvedValue({ data: { success: true } })

    await testChannelDetailed(7, {
      tests: ['performance', 'image', 'audio'],
    })

    expect(mockedPost).toHaveBeenCalledWith(
      '/api/channel/test/7/detailed',
      { tests: ['performance', 'image', 'audio'] },
      { signal: undefined, skipErrorHandler: true }
    )
  })
})
