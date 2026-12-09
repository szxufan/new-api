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
import { useRef, useState } from 'react'
import {
  ClapperboardIcon,
  FilmIcon,
  SendIcon,
  SquareIcon,
  XIcon,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Textarea } from '@/components/ui/textarea'
import { ModelSelector, GroupSelector } from '@/components/model-group-selector'
import {
  HAPPYWAN_AUDIO_URL_SCHEMES,
  HAPPYWAN_REFERENCE_AUDIO_MAX,
  HAPPYWAN_REFERENCE_VIDEO_MAX,
  HAPPYWAN_TASK_TYPES,
  HAPPYWAN_TASK_TYPE_HINTS,
  HAPPYWAN_VIDEO_URL_SCHEMES,
  PROMPT_MAX_LENGTH,
  VIDEO_DURATION_MIN,
  VIDEO_DURATION_SMART,
  VIDEO_GENERATION_MODES,
  VIDEO_OUTPUT_FORMATS,
  getVideoDurationMax,
  getVideoImageMax,
  getVideoRatios,
  getVideoResolutions,
  isHappyWanModel,
} from '../constants'
import { fileToDataUrl } from '../lib/file-utils'
import { validateHappyWan } from '../lib/video-payload'
import type {
  GroupOption,
  HappyWanTaskType,
  ModelOption,
  VideoDebugFormState,
} from '../types'
import { PromptOptimizer } from './prompt-optimizer'
import { UrlListInput } from './url-list-input'

interface VideoDebugFormProps {
  state: VideoDebugFormState
  models: ModelOption[]
  groups: GroupOption[]
  isModelLoading: boolean
  isSubmitting: boolean
  onStateChange: (patch: Partial<VideoDebugFormState>) => void
  onSubmit: () => void
  onStop?: () => void
}

export function VideoDebugForm({
  state,
  models,
  groups,
  isModelLoading,
  isSubmitting,
  onStateChange,
  onSubmit,
  onStop,
}: VideoDebugFormProps) {
  const { t } = useTranslation()
  const [fileError, setFileError] = useState<string | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const durationMax = getVideoDurationMax(state.model)

  // HappyWan 专属参数：仅该模型族展示对应控件并参与校验
  const isHappyWan = isHappyWanModel(state.model)
  const isEdit = isHappyWan && state.referenceTaskType === 'edit'
  // edit / extend 以参考视频为输入：图片不参与，宽高比被上游锁定为 adaptive
  const videoInputTask =
    isHappyWan && (isEdit || state.referenceTaskType === 'extend')
  // 上游约束：edit 的时长必须 -1（智能时长）
  const durationLocked = isEdit
  const validationError = isHappyWan ? validateHappyWan(state) : null

  const canSubmit =
    state.prompt.trim().length > 0 && state.model !== '' && !validationError

  const handleTaskTypeChange = (value: HappyWanTaskType) => {
    const patch: Partial<VideoDebugFormState> = { referenceTaskType: value }
    if (value === 'edit' || value === 'extend') {
      patch.ratio = ''
    }
    if (value === 'edit') {
      patch.duration = VIDEO_DURATION_SMART
    }
    onStateChange(patch)
  }

  const handleOutputFormatChange = (value: string) =>
    onStateChange({
      outputFormat: value as VideoDebugFormState['outputFormat'],
    })

  const handleFilesSelected = async (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0) return
    setFileError(null)
    const imageMax = getVideoImageMax(state.model)
    const remaining = imageMax - state.images.length
    if (remaining <= 0) {
      setFileError(
        t('You can upload up to {{count}} images.', { count: imageMax })
      )
      return
    }
    const files = Array.from(fileList).slice(0, remaining)
    try {
      const dataUrls = await Promise.all(
        files.map((file) => fileToDataUrl(file))
      )
      onStateChange({ images: [...state.images, ...dataUrls] })
    } catch {
      setFileError(t('Failed to read image file'))
    }
    if (fileInputRef.current) fileInputRef.current.value = ''
  }

  const handleRemoveImage = (index: number) => {
    const images = state.images.filter((_, i) => i !== index)
    const patch: Partial<VideoDebugFormState> = { images }
    // 删除图片后所选模式可能不再满足最低图片数：回落 auto
    const option = VIDEO_GENERATION_MODES.find(
      (m) => m.value === state.generationMode
    )
    if (option && images.length < option.minImages) {
      patch.generationMode = 'auto'
    }
    onStateChange(patch)
  }

  return (
    <div className='space-y-4'>
      {/* 模型与分组 */}
      <div className='flex flex-wrap items-center gap-2'>
        <ModelSelector
          selectedModel={state.model}
          models={models}
          onModelChange={(value) => onStateChange({ model: value })}
          disabled={isModelLoading || isSubmitting}
        />
        <GroupSelector
          selectedGroup={state.group}
          groups={groups}
          onGroupChange={(value) => onStateChange({ group: value })}
          disabled={isSubmitting}
        />
      </div>

      {/* 图片上传（可选）：1 张 = 首帧生视频，多张 = 参考生视频 */}
      <div className='space-y-2'>
        <Label>{t('Input Images (optional)')}</Label>
        <div className='text-muted-foreground text-xs'>
          {t(
            'One image for image-to-video, multiple images for reference-based generation.'
          )}
        </div>
        <div className='border-border flex min-h-24 flex-wrap items-center gap-2 rounded-lg border border-dashed p-3'>
          {state.images.length === 0 && (
            <button
              type='button'
              onClick={() => fileInputRef.current?.click()}
              className='text-muted-foreground hover:text-foreground flex size-full min-h-20 flex-col items-center justify-center gap-1 rounded-md text-xs transition-colors'
            >
              <FilmIcon className='size-5' aria-hidden='true' />
              {t('Click to upload images (JPEG/PNG/WebP)')}
            </button>
          )}
          {state.images.map((dataUrl, index) => (
            <div key={index} className='relative'>
              <img
                src={dataUrl}
                alt={`preview-${index + 1}`}
                className='bg-muted size-20 rounded-md object-cover'
              />
              <button
                type='button'
                onClick={() => handleRemoveImage(index)}
                className='bg-background hover:bg-destructive hover:text-destructive-foreground absolute -top-2 -right-2 rounded-full border p-0.5'
                aria-label={t('Remove image')}
              >
                <XIcon className='size-3' aria-hidden='true' />
              </button>
            </div>
          ))}
          {state.images.length > 0 &&
            state.images.length < getVideoImageMax(state.model) && (
            <button
              type='button'
              onClick={() => fileInputRef.current?.click()}
              className='text-muted-foreground hover:text-foreground flex size-20 flex-col items-center justify-center gap-1 rounded-md border border-dashed text-[10px] transition-colors'
            >
              <ClapperboardIcon className='size-4' aria-hidden='true' />
              {t('Add')}
            </button>
          )}
          <input
            ref={fileInputRef}
            type='file'
            accept='image/jpeg,image/png,image/webp'
            multiple
            className='hidden'
            onChange={(e) => handleFilesSelected(e.target.files)}
          />
        </div>
        {fileError && <p className='text-destructive text-xs'>{fileError}</p>}
      </div>

      {/* HappyWan 参考视频 / 参考音频：上游对视频只接受公网地址，故用地址输入而非上传 */}
      {isHappyWan && (
        <>
          <UrlListInput
            id='video-debug-reference-videos'
            label={t('Reference Videos (URL, optional)')}
            hint={t('Up to {{max}} public URLs (mp4/mov, 2-45s each).', {
              max: HAPPYWAN_REFERENCE_VIDEO_MAX,
            })}
            value={state.referenceVideos}
            onChange={(referenceVideos) => onStateChange({ referenceVideos })}
            max={HAPPYWAN_REFERENCE_VIDEO_MAX}
            allowedSchemes={HAPPYWAN_VIDEO_URL_SCHEMES}
            placeholder='https://example.com/video.mp4'
            disabled={isSubmitting}
          />
          <UrlListInput
            id='video-debug-reference-audios'
            label={t('Reference Audio (URL, optional)')}
            hint={t('Up to {{max}} URLs or data URIs (wav/mp3, 2-45s each).', {
              max: HAPPYWAN_REFERENCE_AUDIO_MAX,
            })}
            value={state.referenceAudios}
            onChange={(referenceAudios) => onStateChange({ referenceAudios })}
            max={HAPPYWAN_REFERENCE_AUDIO_MAX}
            allowedSchemes={HAPPYWAN_AUDIO_URL_SCHEMES}
            placeholder='https://example.com/voice.mp3'
            disabled={isSubmitting}
          />
        </>
      )}

      {/* Prompt */}
      <div className='space-y-2'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <Label htmlFor='video-debug-prompt'>{t('Prompt')}</Label>
          <PromptOptimizer
            type='video'
            prompt={state.prompt}
            group={state.group}
            duration={state.duration}
            images={state.images}
            disabled={isSubmitting}
            onOptimized={(prompt) => onStateChange({ prompt })}
          />
        </div>
        <Textarea
          id='video-debug-prompt'
          value={state.prompt}
          onChange={(e) => onStateChange({ prompt: e.target.value })}
          placeholder={t('Describe the video you want to generate...')}
          rows={4}
          maxLength={PROMPT_MAX_LENGTH}
          disabled={isSubmitting}
          className='max-h-80'
        />
      </div>

      {/* 参数 */}
      <div className='grid grid-cols-2 gap-3'>
        {/* HappyWan：任务类型放在首位——它决定了下方哪些素材与参数可用 */}
        {isHappyWan && (
          <div className='space-y-2'>
            <Label htmlFor='video-debug-task-type'>{t('Task Type')}</Label>
            <NativeSelect
              id='video-debug-task-type'
              className='w-full'
              value={state.referenceTaskType}
              onChange={(e) =>
                handleTaskTypeChange(e.target.value as HappyWanTaskType)
              }
              disabled={isSubmitting}
            >
              {HAPPYWAN_TASK_TYPES.map((type) => (
                <NativeSelectOption key={type.value} value={type.value}>
                  {t(type.label)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <p className='text-muted-foreground text-xs'>
              {t(HAPPYWAN_TASK_TYPE_HINTS[state.referenceTaskType])}
            </p>
          </div>
        )}

        <div className='space-y-2'>
          <Label>{t('Generation Mode')}</Label>
          <NativeSelect
            className='w-full'
            value={state.generationMode}
            onChange={(e) =>
              onStateChange({
                generationMode: e.target.value as VideoDebugFormState['generationMode'],
              })
            }
            disabled={isSubmitting || videoInputTask}
          >
            {VIDEO_GENERATION_MODES.map((mode) => (
              <NativeSelectOption
                key={mode.value}
                value={mode.value}
                disabled={state.images.length < mode.minImages}
              >
                {t(mode.label)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          <p className='text-muted-foreground text-xs'>
            {(state.generationMode === 'text2video' || videoInputTask) &&
            state.images.length > 0
              ? t('Uploaded images will be ignored in this mode.')
              : t(
                  'Explicit modes use unified media keys; auto infers from image count.'
                )}
          </p>
        </div>

        <div className='space-y-2'>
          <Label>{t('Aspect Ratio')}</Label>
          <NativeSelect
            className='w-full'
            value={state.ratio}
            onChange={(e) => onStateChange({ ratio: e.target.value })}
            disabled={isSubmitting || videoInputTask}
          >
            {getVideoRatios(state.model).map((ratio) => (
              <NativeSelectOption
                key={ratio.value || 'adaptive'}
                value={ratio.value}
              >
                {ratio.label === 'Adaptive' ? t('Adaptive') : ratio.value}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>

        <div className='space-y-2'>
          <Label>{t('Resolution')}</Label>
          <NativeSelect
            className='w-full'
            value={state.resolution}
            onChange={(e) => onStateChange({ resolution: e.target.value })}
            disabled={isSubmitting}
          >
            {getVideoResolutions(state.model).map((value) => (
              <NativeSelectOption key={value} value={value}>
                {value}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>

        <div className='space-y-2'>
          <Label>{t('Duration (seconds)')}</Label>
          <Input
            type='number'
            min={VIDEO_DURATION_MIN}
            max={durationMax}
            step={1}
            value={state.duration}
            onChange={(e) =>
              onStateChange({
                duration:
                  e.target.value.trim() === ''
                    ? 0
                    : Number(e.target.value) || 0,
              })
            }
            disabled={isSubmitting || durationLocked}
          />
          <p className='text-muted-foreground text-xs'>
            {t('{{min}}-{{max}} seconds, or -1 for smart duration.', {
              min: VIDEO_DURATION_MIN,
              max: durationMax,
            })}
          </p>
        </div>

        {isHappyWan && (
          <div className='space-y-2'>
            <Label htmlFor='video-debug-output-format'>
              {t('Output Format')}
            </Label>
            <NativeSelect
              id='video-debug-output-format'
              className='w-full'
              value={state.outputFormat}
              onChange={(e) => handleOutputFormatChange(e.target.value)}
              disabled={isSubmitting}
            >
              {VIDEO_OUTPUT_FORMATS.map((format) => (
                <NativeSelectOption key={format} value={format}>
                  {format.toUpperCase()}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        )}
      </div>

      {/* HappyWan 开关：均与上游默认值对齐，勾选状态即最终行为 */}
      {isHappyWan && (
        <div className='flex flex-wrap items-center gap-x-6 gap-y-2'>
          <label className='flex items-center gap-2 text-sm'>
            <Checkbox
              checked={state.audio}
              onCheckedChange={(checked) =>
                onStateChange({ audio: checked === true })
              }
              disabled={isSubmitting}
            />
            {t('Audio')}
          </label>
          <label className='flex items-center gap-2 text-sm'>
            <Checkbox
              checked={state.watermark}
              onCheckedChange={(checked) =>
                onStateChange({ watermark: checked === true })
              }
              disabled={isSubmitting}
            />
            {t('Watermark')}
          </label>
          <label className='flex items-center gap-2 text-sm'>
            <Checkbox
              checked={state.returnLastFrame}
              onCheckedChange={(checked) =>
                onStateChange({ returnLastFrame: checked === true })
              }
              disabled={isSubmitting}
            />
            {t('Return last frame')}
          </label>
        </div>
      )}

      {validationError && (
        <p className='text-destructive text-sm' role='alert'>
          {t(validationError)}
        </p>
      )}

      {/* 提交 */}
      <div className='flex items-center gap-2'>
        {isSubmitting ? (
          <Button type='button' variant='outline' onClick={onStop}>
            <SquareIcon className='size-4' aria-hidden='true' />
            {t('Stop')}
          </Button>
        ) : (
          <Button type='button' onClick={onSubmit} disabled={!canSubmit}>
            <SendIcon className='size-4' aria-hidden='true' />
            {t('Generate Video')}
          </Button>
        )}
      </div>
    </div>
  )
}
