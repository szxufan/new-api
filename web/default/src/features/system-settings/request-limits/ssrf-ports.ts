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

const isValidPortEntry = (item: string): boolean => {
  if (!/^\d+(-\d+)?$/.test(item)) {
    return false
  }
  const [start, end] = item.split('-').map(Number)
  if (!Number.isInteger(start) || start < 1 || start > 65535) {
    return false
  }
  if (end === undefined) {
    return true
  }
  return Number.isInteger(end) && end >= start && end <= 65535
}

// 后端 allowed_ports 为 []string（支持 "80" 与 "8000-9000" 端口范围），
// 必须提交字符串数组；此前解析为 number[] 会导致后端反序列化失败、配置静默不生效。
// 同时过滤端口范围外的值，避免后端 parsePortRanges 报错导致所有 SSRF 校验被拒绝。
export const parsePorts = (value: string): string[] =>
  value
    .split(',')
    .map((item) => item.trim())
    .filter(isValidPortEntry)
