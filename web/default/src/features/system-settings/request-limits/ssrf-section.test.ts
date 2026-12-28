/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.
*/
import { describe, expect, it } from 'vitest'
import { parsePorts } from './ssrf-ports'

describe('parsePorts', () => {
  it('returns string array compatible with backend []string', () => {
    // 后端 FetchSetting.AllowedPorts 为 []string；此前返回 number[] 会导致
    // 提交 [80,443,8080,8443,8000] 时后端反序列化失败，配置静默不生效。
    expect(parsePorts('80, 443,8080,8443,8000')).toEqual([
      '80',
      '443',
      '8080',
      '8443',
      '8000',
    ])
  })

  it('keeps port range entries such as 8000-9000', () => {
    expect(parsePorts('443,8000-9000')).toEqual(['443', '8000-9000'])
  })

  it('drops empty and invalid entries', () => {
    expect(parsePorts(' 80 , ,abc,-1,80-90-100,443 ')).toEqual(['80', '443'])
  })

  it('drops out-of-range ports and reversed ranges', () => {
    expect(parsePorts('0,65535,65536,9000-8000,1-65535')).toEqual([
      '65535',
      '1-65535',
    ])
  })

  it('returns empty array for empty input', () => {
    expect(parsePorts('')).toEqual([])
  })
})
