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
import type { UsageLog } from '../data/schema'
import {
  CHANNEL_PRICE_FACTOR_KEYS,
  CHANNEL_PRICE_FACTOR_LABELS,
  formatModelName,
  getChannelPriceFactorEntries,
} from './format'

describe('getChannelPriceFactorEntries', () => {
  it('returns empty array for empty input', () => {
    expect(getChannelPriceFactorEntries(undefined)).toEqual([])
    expect(getChannelPriceFactorEntries(null)).toEqual([])
    expect(getChannelPriceFactorEntries({})).toEqual([])
  })

  it('returns entries in fixed display order', () => {
    const entries = getChannelPriceFactorEntries({
      audio_output: 4,
      input: 0.5,
      total: 0.9,
      time_window: 0.8,
    })

    expect(entries).toEqual([
      { key: 'total', labelKey: 'Total Factor', value: 0.9 },
      { key: 'time_window', labelKey: 'Time Window Factor', value: 0.8 },
      { key: 'input', labelKey: 'Input Factor', value: 0.5 },
      { key: 'audio_output', labelKey: 'Audio Output Factor', value: 4 },
    ])
  })

  it('keeps explicit zero factors', () => {
    const entries = getChannelPriceFactorEntries({ total: 0 })
    expect(entries).toEqual([
      { key: 'total', labelKey: 'Total Factor', value: 0 },
    ])
  })

  it('ignores unknown keys and invalid values', () => {
    const entries = getChannelPriceFactorEntries({
      total: 0.5,
      unknown_key: 2,
      // 运行时可能出现的脏数据
      input: Number.NaN,
      cache_read: '0.2' as unknown as number,
    })

    expect(entries).toEqual([
      { key: 'total', labelKey: 'Total Factor', value: 0.5 },
    ])
  })

  it('has a label for every supported key', () => {
    for (const key of CHANNEL_PRICE_FACTOR_KEYS) {
      expect(CHANNEL_PRICE_FACTOR_LABELS[key]).toBeTruthy()
    }
  })
})

describe('formatModelName', () => {
  const makeLog = (modelName: string, other: Record<string, unknown>) =>
    ({
      model_name: modelName,
      other: JSON.stringify(other),
    }) as unknown as UsageLog

  it('returns servedByModel when X-Served-By differs from request and actual model', () => {
    const result = formatModelName(
      makeLog('gpt-4o', {
        is_model_mapped: true,
        upstream_model_name: 'gpt-4o-2024-08-06',
        served_by_model: 'gpt-4o-2024-11-20',
      })
    )

    expect(result).toEqual({
      name: 'gpt-4o',
      isMapped: true,
      actualModel: 'gpt-4o-2024-08-06',
      servedByModel: 'gpt-4o-2024-11-20',
    })
  })

  it('returns servedByModel without model mapping', () => {
    const result = formatModelName(
      makeLog('gpt-4o', { served_by_model: 'gpt-4o-2024-11-20' })
    )

    expect(result.isMapped).toBe(false)
    expect(result.actualModel).toBeUndefined()
    expect(result.servedByModel).toBe('gpt-4o-2024-11-20')
  })

  it('trims servedByModel whitespace', () => {
    const result = formatModelName(
      makeLog('gpt-4o', { served_by_model: '  gpt-4o-2024-11-20  ' })
    )

    expect(result.servedByModel).toBe('gpt-4o-2024-11-20')
  })

  it('omits servedByModel when absent or blank', () => {
    expect(formatModelName(makeLog('gpt-4o', {})).servedByModel).toBeUndefined()
    expect(
      formatModelName(makeLog('gpt-4o', { served_by_model: '   ' }))
        .servedByModel
    ).toBeUndefined()
  })

  it('omits servedByModel when it matches request or actual model', () => {
    expect(
      formatModelName(makeLog('gpt-4o', { served_by_model: 'gpt-4o' }))
        .servedByModel
    ).toBeUndefined()
    expect(
      formatModelName(
        makeLog('gpt-4o', {
          is_model_mapped: true,
          upstream_model_name: 'gpt-4o-2024-08-06',
          served_by_model: 'gpt-4o-2024-08-06',
        })
      ).servedByModel
    ).toBeUndefined()
  })
})
