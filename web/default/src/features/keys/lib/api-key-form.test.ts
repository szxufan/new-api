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
import { describe, it, expect } from 'vitest'
import type { ApiKey } from '../types'
import {
  API_KEY_FORM_DEFAULT_VALUES,
  transformApiKeyToFormDefaults,
  transformFormDataToPayload,
} from './api-key-form'

describe('api key form return_x_served_by', () => {
  it('defaults return_x_served_by to false', () => {
    expect(API_KEY_FORM_DEFAULT_VALUES.return_x_served_by).toBe(false)
  })

  it('includes return_x_served_by in create/update payload', () => {
    const enabled = transformFormDataToPayload({
      ...API_KEY_FORM_DEFAULT_VALUES,
      name: 'test-key',
      return_x_served_by: true,
    })
    expect(enabled.return_x_served_by).toBe(true)

    const disabled = transformFormDataToPayload({
      ...API_KEY_FORM_DEFAULT_VALUES,
      name: 'test-key',
    })
    expect(disabled.return_x_served_by).toBe(false)
  })

  it('restores return_x_served_by from api key data', () => {
    const apiKey = {
      id: 1,
      name: 'test-key',
      key: 'sk-test',
      status: 1,
      remain_quota: 0,
      used_quota: 0,
      unlimited_quota: true,
      expired_time: -1,
      created_time: 0,
      accessed_time: 0,
      group: 'default',
      model_limits_enabled: false,
      model_limits: '',
      allow_ips: '',
      return_consumed_quota: false,
      return_x_served_by: true,
    } as unknown as ApiKey

    expect(transformApiKeyToFormDefaults(apiKey).return_x_served_by).toBe(true)
  })
})
