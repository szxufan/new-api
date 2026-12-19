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
import { toast } from 'sonner'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { testChannel } from '../api'
import type { ChannelTestResponse } from '../types'
import { handleTestChannel } from './channel-actions'

vi.mock('sonner', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

vi.mock('i18next', () => ({
  default: {
    t: (key: string) => key,
  },
}))

vi.mock('../api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../api')>()
  return {
    ...actual,
    testChannel: vi.fn(),
  }
})

const mockedTestChannel = vi.mocked(testChannel)

const mockSuccessResponse = (
  overrides: Partial<ChannelTestResponse> = {}
): ChannelTestResponse => ({
  success: true,
  message: '',
  time: 1.25, // 后端单位为秒
  ...overrides,
})

describe('handleTestChannel', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('should convert backend time (seconds) to milliseconds in callback', async () => {
    mockedTestChannel.mockResolvedValue(mockSuccessResponse({ time: 1.25 }))
    const onTestComplete = vi.fn()

    await handleTestChannel(1, undefined, onTestComplete)

    expect(onTestComplete).toHaveBeenCalledWith(
      true,
      1250,
      undefined,
      undefined,
      undefined,
      undefined
    )
  })

  it('should pass through fingerprint and dimension in callback', async () => {
    mockedTestChannel.mockResolvedValue(
      mockSuccessResponse({ time: 0.5, fingerprint: 'abc123', dimension: 1536 })
    )
    const onTestComplete = vi.fn()

    await handleTestChannel(1, undefined, onTestComplete)

    expect(onTestComplete).toHaveBeenCalledWith(
      true,
      500,
      undefined,
      undefined,
      'abc123',
      1536
    )
  })

  it('should call testChannel without payload when no options given', async () => {
    mockedTestChannel.mockResolvedValue(mockSuccessResponse())
    const onTestComplete = vi.fn()

    await handleTestChannel(1, undefined, onTestComplete)

    expect(mockedTestChannel).toHaveBeenCalledWith(1, undefined)
    expect(toast.success).toHaveBeenCalled()
  })

  it('should forward test model, endpoint type and stream options as payload', async () => {
    mockedTestChannel.mockResolvedValue(mockSuccessResponse())
    const onTestComplete = vi.fn()

    await handleTestChannel(
      1,
      { testModel: 'gpt-4o', endpointType: 'openai', stream: true },
      onTestComplete
    )

    expect(mockedTestChannel).toHaveBeenCalledWith(1, {
      model: 'gpt-4o',
      endpoint_type: 'openai',
      stream: true,
    })
  })

  it('should report failure with message and error code', async () => {
    mockedTestChannel.mockResolvedValue({
      success: false,
      message: 'upstream error',
      error_code: 'bad_response',
    })
    const onTestComplete = vi.fn()

    await handleTestChannel(1, undefined, onTestComplete)

    expect(toast.error).toHaveBeenCalled()
    expect(onTestComplete).toHaveBeenCalledWith(
      false,
      undefined,
      'upstream error',
      'bad_response'
    )
  })

  it('should report failure when API throws', async () => {
    mockedTestChannel.mockRejectedValue({
      response: { data: { message: 'network error' } },
    })
    const onTestComplete = vi.fn()

    await handleTestChannel(1, undefined, onTestComplete)

    expect(onTestComplete).toHaveBeenCalledWith(
      false,
      undefined,
      'network error'
    )
  })
})
