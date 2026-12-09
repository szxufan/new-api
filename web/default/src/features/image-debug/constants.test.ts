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
import {
  VIDEO_DURATION_MAX,
  VIDEO_IMAGE_MAX,
  VIDEO_RATIOS,
  VIDEO_RESOLUTIONS,
  getVideoDurationMax,
  getVideoImageMax,
  getVideoRatios,
  getVideoResolutions,
  isHappyWanModel,
} from './constants'

describe('getVideoResolutions', () => {
  it('MiniMax 模型仅支持 768P / 2K（大小写与命名空间变体均命中）', () => {
    expect(getVideoResolutions('MiniMax/MiniMax-H3')).toEqual(['768P', '2K'])
    expect(getVideoResolutions('MiniMax-H3')).toEqual(['768P', '2K'])
    expect(getVideoResolutions('minimax-h3')).toEqual(['768P', '2K'])
  })

  it('HappyHorse 模型仅支持 720P / 1080P', () => {
    expect(getVideoResolutions('happyhorse-1.1-r2v')).toEqual([
      '720P',
      '1080P',
    ])
    expect(getVideoResolutions('happyhorse-1.0-t2v')).toEqual([
      '720P',
      '1080P',
    ])
  })

  it('其他模型返回通用档位', () => {
    const defaults = VIDEO_RESOLUTIONS.map((r) => r.value)
    expect(getVideoResolutions('wan3.0-video')).toEqual(defaults)
    expect(getVideoResolutions('viduq2')).toEqual(defaults)
    expect(getVideoResolutions('')).toEqual(defaults)
  })

  it('HappyWan 使用通用档位 480P / 720P / 1080P', () => {
    const defaults = VIDEO_RESOLUTIONS.map((r) => r.value)
    expect(getVideoResolutions('happywan')).toEqual(defaults)
    expect(getVideoResolutions('happywan-prime-us')).toEqual(defaults)
  })
})

describe('getVideoDurationMax', () => {
  it('HappyWan 支持最长 45 秒（大小写与变体均命中）', () => {
    expect(getVideoDurationMax('happywan')).toBe(45)
    expect(getVideoDurationMax('happywan-prime')).toBe(45)
    expect(getVideoDurationMax('HappyWan-Prime-US')).toBe(45)
  })

  it('其他模型返回通用上限', () => {
    expect(getVideoDurationMax('wan3.0-video')).toBe(VIDEO_DURATION_MAX)
    expect(getVideoDurationMax('happyhorse-1.0-t2v')).toBe(VIDEO_DURATION_MAX)
    expect(getVideoDurationMax('')).toBe(VIDEO_DURATION_MAX)
  })
})

describe('getVideoImageMax', () => {
  it('HappyWan 参考图最多 50 张', () => {
    expect(getVideoImageMax('happywan')).toBe(50)
    expect(getVideoImageMax('happywan-prime')).toBe(50)
  })

  it('其他模型返回通用上限', () => {
    expect(getVideoImageMax('wan3.0-video')).toBe(VIDEO_IMAGE_MAX)
    expect(getVideoImageMax('MiniMax/MiniMax-H3')).toBe(VIDEO_IMAGE_MAX)
    expect(getVideoImageMax('')).toBe(VIDEO_IMAGE_MAX)
  })
})

describe('isHappyWanModel', () => {
  it('匹配 happywan 全系列（大小写不敏感）', () => {
    expect(isHappyWanModel('happywan')).toBe(true)
    expect(isHappyWanModel('happywan-prime')).toBe(true)
    expect(isHappyWanModel('HappyWan-Prime-US')).toBe(true)
  })

  it('不匹配其他模型族', () => {
    expect(isHappyWanModel('happyhorse-1.0-t2v')).toBe(false)
    expect(isHappyWanModel('wan3.0-video')).toBe(false)
    expect(isHappyWanModel('MiniMax/MiniMax-H3')).toBe(false)
    expect(isHappyWanModel('')).toBe(false)
  })
})

describe('getVideoRatios', () => {
  it('HappyWan 在 adaptive 之后额外提供 21:9', () => {
    expect(getVideoRatios('happywan').map((r) => r.value)).toEqual([
      '',
      '21:9',
      '16:9',
      '9:16',
      '1:1',
      '4:3',
      '3:4',
    ])
    expect(getVideoRatios('happywan-prime-us').map((r) => r.value)).toContain(
      '21:9'
    )
  })

  it('其他模型返回通用比例，不含 21:9', () => {
    expect(getVideoRatios('wan3.0-video').map((r) => r.value)).toEqual(
      VIDEO_RATIOS.map((r) => r.value)
    )
    expect(getVideoRatios('')).toEqual(VIDEO_RATIOS)
  })
})
