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
import type { VideoDebugFormState } from '../types'
import {
  buildVideoPayload,
  effectiveGenerationMode,
  validateHappyWan,
} from './video-payload'

function createState(overrides: Partial<VideoDebugFormState>): VideoDebugFormState {
  return {
    model: 'wan3.0-video',
    group: 'default',
    prompt: '一只猫在奔跑',
    images: [],
    generationMode: 'auto',
    ratio: '',
    resolution: '1080P',
    duration: 5,
    referenceTaskType: 'auto',
    referenceVideos: [],
    referenceAudios: [],
    audio: true,
    watermark: false,
    returnLastFrame: false,
    outputFormat: 'mp4',
    ...overrides,
  }
}

describe('buildVideoPayload', () => {
  it('默认状态：仅 model/prompt/duration，无 size/images/metadata', () => {
    expect(buildVideoPayload(createState({}))).toEqual({
      model: 'wan3.0-video',
      prompt: '一只猫在奔跑',
      duration: 5,
    })
  })

  it('指定宽高比时透传 size', () => {
    const payload = buildVideoPayload(createState({ ratio: '9:16' }))
    expect(payload.size).toBe('9:16')
  })

  it('adaptive 宽高比不传 size', () => {
    const payload = buildVideoPayload(createState({ ratio: '' }))
    expect(payload.size).toBeUndefined()
  })

  it('非默认分辨率透传 metadata.parameters.resolution', () => {
    const payload = buildVideoPayload(createState({ resolution: '480P' }))
    expect(payload.metadata).toEqual({ parameters: { resolution: '480P' } })
  })

  it('默认 1080P 分辨率不传 metadata', () => {
    const payload = buildVideoPayload(createState({ resolution: '1080P' }))
    expect(payload.metadata).toBeUndefined()
  })

  it('上传图片时透传 images 列表', () => {
    const images = ['data:image/png;base64,aaa', 'data:image/png;base64,bbb']
    const payload = buildVideoPayload(createState({ images }))
    expect(payload.images).toEqual(images)
  })

  it('未上传图片时不传 images 字段', () => {
    const payload = buildVideoPayload(createState({}))
    expect(payload.images).toBeUndefined()
  })

  it('智能时长 -1 原样透传', () => {
    const payload = buildVideoPayload(createState({ duration: -1 }))
    expect(payload.duration).toBe(-1)
  })

  it('时长 0 回退默认 5 秒', () => {
    const payload = buildVideoPayload(createState({ duration: 0 }))
    expect(payload.duration).toBe(5)
  })

  // ==========================================================================
  // 生成模式（统一具名键适配）
  // ==========================================================================

  it('auto 模式：透传 images，不产生具名键（现状行为）', () => {
    const images = ['data:image/png;base64,aaa', 'data:image/png;base64,bbb']
    const payload = buildVideoPayload(createState({ images }))
    expect(payload.images).toEqual(images)
    expect(payload.metadata).toBeUndefined()
  })

  it('image2video：单图经 first_frame_image 下发', () => {
    const images = ['data:image/png;base64,aaa']
    const payload = buildVideoPayload(
      createState({ images, generationMode: 'image2video' })
    )
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toEqual({ first_frame_image: images[0] })
  })

  it('first_last_frame：两张图分别映射为首帧/尾帧', () => {
    const images = ['data:image/png;base64,aaa', 'data:image/png;base64,bbb']
    const payload = buildVideoPayload(
      createState({ images, generationMode: 'first_last_frame' })
    )
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toEqual({
      first_frame_image: images[0],
      last_frame_image: images[1],
    })
  })

  it('reference2video：全部图片经 reference_images 下发', () => {
    const images = ['data:image/png;base64,aaa', 'data:image/png;base64,bbb']
    const payload = buildVideoPayload(
      createState({ images, generationMode: 'reference2video' })
    )
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toEqual({ reference_images: images })
  })

  it('显式模式但图片不足时回落 auto（防御）', () => {
    const images = ['data:image/png;base64,aaa']
    const payload = buildVideoPayload(
      createState({ images, generationMode: 'first_last_frame' })
    )
    expect(payload.images).toEqual(images)
    expect(payload.metadata).toBeUndefined()
  })

  it('显式模式与非默认分辨率：具名键与 parameters 合并到同一 metadata', () => {
    const images = ['data:image/png;base64,aaa']
    const payload = buildVideoPayload(
      createState({
        images,
        generationMode: 'image2video',
        resolution: '480P',
      })
    )
    expect(payload.metadata).toEqual({
      parameters: { resolution: '480P' },
      first_frame_image: images[0],
    })
  })

  it('无图片时显式模式不产生任何素材字段（文生视频）', () => {
    const payload = buildVideoPayload(
      createState({ generationMode: 'image2video' })
    )
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toBeUndefined()
  })

  it('text2video：即使有图片也不下发任何素材', () => {
    const images = ['data:image/png;base64,aaa', 'data:image/png;base64,bbb']
    const payload = buildVideoPayload(
      createState({ images, generationMode: 'text2video' })
    )
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toBeUndefined()
  })

  it('text2video 与非默认分辨率：仅下发 parameters', () => {
    const payload = buildVideoPayload(
      createState({
        images: ['data:image/png;base64,aaa'],
        generationMode: 'text2video',
        resolution: '480P',
      })
    )
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toEqual({ parameters: { resolution: '480P' } })
  })

  it('MiniMax 2K 分辨率经 metadata.parameters.resolution 下发', () => {
    const payload = buildVideoPayload(
      createState({ model: 'MiniMax/MiniMax-H3', resolution: '2K' })
    )
    expect(payload.metadata).toEqual({ parameters: { resolution: '2K' } })
  })

  // ==========================================================================
  // HappyWan 专属参数（仅该模型族逐项下发）
  // ==========================================================================

  const happyWan = (overrides: Partial<VideoDebugFormState> = {}) =>
    createState({ model: 'happywan', ...overrides })

  it('HappyWan 默认值与上游默认一致：不产生任何额外字段', () => {
    expect(buildVideoPayload(happyWan())).toEqual({
      model: 'happywan',
      prompt: '一只猫在奔跑',
      duration: 5,
    })
  })

  it('专属字段留有值时也不影响其他模型', () => {
    const payload = buildVideoPayload(
      createState({
        referenceTaskType: 'edit',
        referenceVideos: ['https://example.com/v.mp4'],
        referenceAudios: ['https://example.com/a.mp3'],
        audio: false,
        watermark: true,
        returnLastFrame: true,
        outputFormat: 'mov',
        ratio: '16:9',
      })
    )
    expect(payload).toEqual({
      model: 'wan3.0-video',
      prompt: '一只猫在奔跑',
      duration: 5,
      size: '16:9',
    })
  })

  it('任务类型：reference 下发 reference_task_type，auto 省略', () => {
    expect(
      buildVideoPayload(happyWan({ referenceTaskType: 'reference' })).metadata
    ).toEqual({ parameters: { reference_task_type: 'reference' } })
    expect(
      buildVideoPayload(happyWan({ referenceTaskType: 'auto' })).metadata
    ).toBeUndefined()
  })

  it('edit：时长强制 -1、宽高比不传、图片不下发，仅带参考视频', () => {
    const payload = buildVideoPayload(
      happyWan({
        referenceTaskType: 'edit',
        duration: 10,
        ratio: '16:9',
        images: ['data:image/png;base64,aaa'],
        generationMode: 'image2video',
        referenceVideos: ['https://example.com/src.mp4'],
      })
    )
    expect(payload.duration).toBe(-1)
    expect(payload.size).toBeUndefined()
    expect(payload.images).toBeUndefined()
    expect(payload.metadata).toEqual({
      parameters: { reference_task_type: 'edit' },
      reference_videos: ['https://example.com/src.mp4'],
    })
  })

  it('extend：宽高比不传，时长按用户设置保留', () => {
    const payload = buildVideoPayload(
      happyWan({
        referenceTaskType: 'extend',
        duration: 8,
        ratio: '9:16',
        referenceVideos: ['https://example.com/src.mp4'],
      })
    )
    expect(payload.duration).toBe(8)
    expect(payload.size).toBeUndefined()
    expect(payload.metadata).toEqual({
      parameters: { reference_task_type: 'extend' },
      reference_videos: ['https://example.com/src.mp4'],
    })
  })

  it('开关类参数只在与上游默认不同时下发', () => {
    const payload = buildVideoPayload(
      happyWan({ audio: false, watermark: true, returnLastFrame: true })
    )
    expect(payload.metadata).toEqual({
      parameters: {
        audio: false,
        watermark: true,
        return_last_frame: true,
      },
    })
  })

  it('输出格式：mp4 为上游默认不下发，mov 下发', () => {
    expect(
      buildVideoPayload(happyWan({ outputFormat: 'mp4' })).metadata
    ).toBeUndefined()
    expect(
      buildVideoPayload(happyWan({ outputFormat: 'mov' })).metadata
    ).toEqual({ parameters: { output_format: 'mov' } })
  })

  it('参考音视频经具名键下发，并与其他参数合并到同一 metadata', () => {
    const payload = buildVideoPayload(
      happyWan({
        referenceAudios: ['https://example.com/voice.mp3'],
        referenceVideos: ['https://example.com/motion.mp4'],
        resolution: '720P',
        outputFormat: 'mov',
      })
    )
    expect(payload.metadata).toEqual({
      parameters: { resolution: '720P', output_format: 'mov' },
      reference_videos: ['https://example.com/motion.mp4'],
      reference_audios: ['https://example.com/voice.mp3'],
    })
  })

  it('HappyWan 的 21:9 宽高比经 size 下发', () => {
    expect(buildVideoPayload(happyWan({ ratio: '21:9' })).size).toBe('21:9')
  })
})

describe('effectiveGenerationMode', () => {
  it('图片数满足要求时返回所选模式', () => {
    expect(
      effectiveGenerationMode({
        images: ['a', 'b'],
        generationMode: 'first_last_frame',
      })
    ).toBe('first_last_frame')
  })

  it('图片数不足时回落 auto', () => {
    expect(
      effectiveGenerationMode({ images: ['a'], generationMode: 'first_last_frame' })
    ).toBe('auto')
    expect(
      effectiveGenerationMode({ images: [], generationMode: 'image2video' })
    ).toBe('auto')
  })

  it('未知模式回落 auto', () => {
    expect(
      effectiveGenerationMode({
        images: ['a'],
        generationMode: 'bogus' as VideoDebugFormState['generationMode'],
      })
    ).toBe('auto')
  })
})

describe('validateHappyWan', () => {
  const video = 'https://example.com/src.mp4'
  const video2 = 'https://example.com/another.mp4'
  const audio = 'https://example.com/voice.mp3'

  it('合法组合返回 null', () => {
    // 文生视频 / 单图首帧 / 多图参考 + 参考视频
    expect(validateHappyWan(happyWanState())).toBeNull()
    expect(validateHappyWan(happyWanState({ images: ['a'] }))).toBeNull()
    expect(
      validateHappyWan(
        happyWanState({ images: ['a', 'b'], referenceVideos: [video] })
      )
    ).toBeNull()
    // edit / extend / reference
    expect(
      validateHappyWan(
        happyWanState({ referenceTaskType: 'edit', referenceVideos: [video] })
      )
    ).toBeNull()
    expect(
      validateHappyWan(
        happyWanState({
          referenceTaskType: 'extend',
          referenceVideos: [video, video2],
        })
      )
    ).toBeNull()
    expect(
      validateHappyWan(
        happyWanState({
          referenceTaskType: 'reference',
          referenceAudios: [audio],
        })
      )
    ).toBeNull()
  })

  it('edit：有且仅有一个参考视频', () => {
    const message = 'Video edit requires exactly one reference video.'
    const withoutVideo = validateHappyWan(
      happyWanState({ referenceTaskType: 'edit' })
    )
    expect(withoutVideo).toBe(message)
    expect(
      validateHappyWan(
        happyWanState({
          referenceTaskType: 'edit',
          referenceVideos: [video, video2],
        })
      )
    ).toBe(message)
  })

  it('extend：至少一个参考视频', () => {
    expect(
      validateHappyWan(happyWanState({ referenceTaskType: 'extend' }))
    ).toBe('Video extend requires at least one reference video.')
  })

  it('edit / extend：不支持参考音频', () => {
    const message =
      'Reference audio is not supported in video edit and extend modes.'
    expect(
      validateHappyWan(
        happyWanState({
          referenceTaskType: 'edit',
          referenceVideos: [video],
          referenceAudios: [audio],
        })
      )
    ).toBe(message)
    expect(
      validateHappyWan(
        happyWanState({
          referenceTaskType: 'extend',
          referenceVideos: [video],
          referenceAudios: [audio],
        })
      )
    ).toBe(message)
  })

  it('reference：必须有参考素材，首帧不算', () => {
    const message = 'Reference mode requires reference images, videos or audio.'
    expect(
      validateHappyWan(happyWanState({ referenceTaskType: 'reference' }))
    ).toBe(message)
    expect(
      validateHappyWan(
        happyWanState({ referenceTaskType: 'reference', images: ['a'] })
      )
    ).toBe(message)
  })

  it('首尾帧与参考视频 / 参考音频互斥', () => {
    const message =
      'First/last frame cannot be mixed with reference video or audio.'
    // auto 单图 = 首帧（后端隐式规则）
    expect(
      validateHappyWan(
        happyWanState({ images: ['a'], referenceVideos: [video] })
      )
    ).toBe(message)
    expect(
      validateHappyWan(
        happyWanState({
          images: ['a', 'b'],
          generationMode: 'first_last_frame',
          referenceAudios: [audio],
        })
      )
    ).toBe(message)
  })
})

/** validateHappyWan 只读取素材与任务类型相关字段 */
function happyWanState(
  overrides: Partial<VideoDebugFormState> = {}
): VideoDebugFormState {
  return createState({ model: 'happywan', ...overrides })
}