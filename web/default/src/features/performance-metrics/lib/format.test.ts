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
import { describe, expect, it } from 'vitest'
import { formatWindow } from './format'

// Renders "<value> min" / "<value> h" so assertions can see the interpolated
// value together with the unit the function picked.
const t = ((key: string, options?: { value?: number }) =>
  `${options?.value}${key.includes('min') ? ' min' : ' h'}`) as never

describe('formatWindow', () => {
  it('should return an empty string for invalid window lengths', () => {
    expect(formatWindow(0, t)).toBe('')
    expect(formatWindow(-1, t)).toBe('')
    expect(formatWindow(Number.NaN, t)).toBe('')
  })

  it('should format windows shorter than an hour in minutes', () => {
    expect(formatWindow(30, t)).toBe('1 min')
    expect(formatWindow(2700, t)).toBe('45 min')
    expect(formatWindow(3540, t)).toBe('59 min')
  })

  it('should promote a rounded 60 minutes to hours', () => {
    expect(formatWindow(3599, t)).toBe('1 h')
  })

  it('should format hours with one decimal below 10h and integers above', () => {
    expect(formatWindow(3600, t)).toBe('1 h')
    expect(formatWindow(11520, t)).toBe('3.2 h')
    expect(formatWindow(86400, t)).toBe('24 h')
  })
})
