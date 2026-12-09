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
import {
  DEFAULT_VIDEO_DURATION,
  DEFAULT_VIDEO_RESOLUTION,
  VIDEO_DURATION_SMART,
  VIDEO_GENERATION_MODES,
  isHappyWanModel,
} from '../constants'
import type {
  HappyWanTaskType,
  VideoDebugFormState,
  VideoGenerationMode,
  VideoOutputFormat,
} from '../types'

/** 统一素材具名键（与后端 relaycommon.MetadataKey* 对应，见 docs/video-api.md） */
const METADATA_KEY_FIRST_FRAME = 'first_frame_image'
const METADATA_KEY_LAST_FRAME = 'last_frame_image'
const METADATA_KEY_REFERENCE_IMAGES = 'reference_images'
const METADATA_KEY_REFERENCE_VIDEOS = 'reference_videos'
const METADATA_KEY_REFERENCE_AUDIOS = 'reference_audios'

/** 下发到 metadata.parameters 的渠道参数。全部可选：未出现的键即走上游默认值。 */
export type VideoPayloadParameters = {
  resolution?: string
  /** HappyWan：任务类型（auto 时省略，由上游按素材判定） */
  reference_task_type?: Exclude<HappyWanTaskType, 'auto'>
  /** HappyWan：是否带音频（上游默认开启，仅关闭时下发） */
  audio?: boolean
  /** HappyWan：是否添加水印（上游默认关闭，仅开启时下发） */
  watermark?: boolean
  /** HappyWan：是否返回无水印尾帧（仅开启时下发） */
  return_last_frame?: boolean
  /** HappyWan：输出格式（上游默认 mp4，仅 mov 时下发） */
  output_format?: VideoOutputFormat
}

export type VideoPayloadMetadata = {
  parameters?: VideoPayloadParameters
  first_frame_image?: string
  last_frame_image?: string
  reference_images?: string[]
  /** HappyWan：参考视频地址 */
  reference_videos?: string[]
  /** HappyWan：参考音频地址 */
  reference_audios?: string[]
}

/** 实际生效的模式：图片数不满足所选模式最低要求时回落 auto（防御；
 * UI 层已禁用不可用选项）。 */
export function effectiveGenerationMode(
  state: Pick<VideoDebugFormState, 'images' | 'generationMode'>
): VideoGenerationMode {
  const option = VIDEO_GENERATION_MODES.find(
    (m) => m.value === state.generationMode
  )
  if (!option || state.images.length < option.minImages) return 'auto'
  return state.generationMode
}

/** 以视频为输入的任务类型（edit / extend）：素材只能是参考视频，图片不参与。 */
function isVideoInputTask(taskType: HappyWanTaskType): boolean {
  return taskType === 'edit' || taskType === 'extend'
}

/**
 * 构建视频任务提交请求体（与后端 relay/common.TaskSubmitReq 对应）。
 * - size：宽高比（'' 表示 adaptive，不传）
 * - duration：秒数（上限随模型族变化，-1 智能时长）
 * - generationMode：
 *   - 'auto'：透传 images，后端按数量自动映射首帧/首尾帧/参考图（现状行为）
 *   - 'text2video'：不下发任何素材（纯文本生成）
 *   - 其他显式模式：经 metadata 统一具名键指定
 *     （first_frame_image / last_frame_image / reference_images）
 * - metadata.parameters.resolution：非默认分辨率时透传给万相3.0 等支持方
 * - HappyWan 专属参数（任务类型 / 参考视频 / 参考音频 / 音频 / 水印 /
 *   返回尾帧 / 输出格式）仅在该模型族下逐项下发，其余模型不受影响。
 */
export function buildVideoPayload(state: VideoDebugFormState): {
  model: string
  prompt: string
  size?: string
  duration: number
  images?: string[]
  metadata?: VideoPayloadMetadata
} {
  const isHappyWan = isHappyWanModel(state.model)
  const taskType: HappyWanTaskType = isHappyWan
    ? (state.referenceTaskType ?? 'auto')
    : 'auto'
  const videoInputTask = isVideoInputTask(taskType)

  // 上游约束：edit / extend 的宽高比必须 adaptive，edit 的时长必须 -1（智能时长）。
  // UI 已同步锁定这两个控件，这里再兜底一次，保证请求体始终合法。
  const ratio = videoInputTask ? '' : state.ratio
  const duration =
    taskType === 'edit'
      ? VIDEO_DURATION_SMART
      : state.duration || DEFAULT_VIDEO_DURATION

  const payload: {
    model: string
    prompt: string
    size?: string
    duration: number
    images?: string[]
    metadata?: VideoPayloadMetadata
  } = {
    model: state.model,
    prompt: state.prompt,
    // -1 智能时长原样透传；0/NaN 回退默认；范围收敛由后端负责
    duration,
  }

  if (ratio) {
    payload.size = ratio
  }

  const metadata: VideoPayloadMetadata = {}
  const parameters: VideoPayloadParameters = {}
  if (state.resolution && state.resolution !== DEFAULT_VIDEO_RESOLUTION) {
    parameters.resolution = state.resolution
  }

  if (isHappyWan) {
    // 每项只在与上游默认值不同时下发，避免无谓地覆盖上游默认行为
    if (taskType !== 'auto') {
      parameters.reference_task_type = taskType
    }
    if (!state.audio) {
      parameters.audio = false
    }
    if (state.watermark) {
      parameters.watermark = true
    }
    if (state.returnLastFrame) {
      parameters.return_last_frame = true
    }
    if (state.outputFormat && state.outputFormat !== 'mp4') {
      parameters.output_format = state.outputFormat
    }
    const referenceVideos = state.referenceVideos ?? []
    const referenceAudios = state.referenceAudios ?? []
    if (referenceVideos.length > 0) {
      metadata[METADATA_KEY_REFERENCE_VIDEOS] = referenceVideos
    }
    if (referenceAudios.length > 0) {
      metadata[METADATA_KEY_REFERENCE_AUDIOS] = referenceAudios
    }
  }

  // edit / extend 与 text2video 一样不下发图片（它们的素材只能是参考视频）
  const mode = effectiveGenerationMode(state)
  if (state.images.length > 0 && mode !== 'text2video' && !videoInputTask) {
    switch (mode) {
      case 'image2video':
        metadata[METADATA_KEY_FIRST_FRAME] = state.images[0]
        break
      case 'first_last_frame':
        metadata[METADATA_KEY_FIRST_FRAME] = state.images[0]
        metadata[METADATA_KEY_LAST_FRAME] = state.images[1]
        break
      case 'reference2video':
        metadata[METADATA_KEY_REFERENCE_IMAGES] = state.images
        break
      default:
        // auto：保持现状，透传 images 由后端按数量推导
        payload.images = state.images
    }
  }

  if (Object.keys(parameters).length > 0) {
    metadata.parameters = parameters
  }
  if (Object.keys(metadata).length > 0) {
    payload.metadata = metadata
  }

  return payload
}

/**
 * HappyWan 素材组合校验：返回第一处不合规的 i18n 键，合法时返回 null。
 * 约束与上游文档及后端 convertHappyWanRequest 一致：
 * - edit：有且仅有一个参考视频，不支持参考音频
 * - extend：至少一个参考视频，不支持参考音频
 * - reference：必须有参考图 / 参考视频 / 参考音频
 * - 首尾帧与参考视频 / 参考音频互斥（后端会静默降级为参考图，这里提前拦截）
 */
export function validateHappyWan(
  state: Pick<
    VideoDebugFormState,
    | 'images'
    | 'generationMode'
    | 'referenceTaskType'
    | 'referenceVideos'
    | 'referenceAudios'
  >
): string | null {
  const videos = state.referenceVideos ?? []
  const audios = state.referenceAudios ?? []
  const taskType: HappyWanTaskType = state.referenceTaskType ?? 'auto'

  if (isVideoInputTask(taskType)) {
    if (taskType === 'edit' && videos.length !== 1) {
      return 'Video edit requires exactly one reference video.'
    }
    if (videos.length === 0) {
      return 'Video extend requires at least one reference video.'
    }
    if (audios.length > 0) {
      return 'Reference audio is not supported in video edit and extend modes.'
    }
    return null
  }

  // auto / reference：图片按生成模式落到首尾帧或参考图（auto 沿用后端的
  // 「单图首帧、多图全部参考图」隐式规则）
  const mode = effectiveGenerationMode(state)
  const usesFrames =
    mode === 'image2video' ||
    mode === 'first_last_frame' ||
    (mode === 'auto' && state.images.length === 1)
  const usesReferenceImages =
    mode === 'reference2video' || (mode === 'auto' && state.images.length >= 2)
  const hasReference =
    usesReferenceImages || videos.length > 0 || audios.length > 0

  if (taskType === 'reference' && !hasReference) {
    return 'Reference mode requires reference images, videos or audio.'
  }
  if (usesFrames && (videos.length > 0 || audios.length > 0)) {
    return 'First/last frame cannot be mixed with reference video or audio.'
  }
  return null
}
