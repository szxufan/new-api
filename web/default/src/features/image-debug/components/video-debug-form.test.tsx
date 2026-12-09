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
import { useState } from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { VideoDebugFormState } from '../types'
import { VideoDebugForm } from './video-debug-form'

// t 返回键本身，并展开 {{x}} 插值，以便断言提示文字里的上限
vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      options
        ? key.replace(/\{\{(\w+)\}\}/g, (_, name) => String(options[name]))
        : key,
  }),
}))

// 与表单控件无关的重型子组件打桩
vi.mock('./prompt-optimizer', () => ({ PromptOptimizer: () => null }))
vi.mock('@/components/model-group-selector', () => ({
  ModelSelector: () => null,
  GroupSelector: () => null,
}))

function baseState(
  overrides: Partial<VideoDebugFormState> = {}
): VideoDebugFormState {
  return {
    model: 'happywan',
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

/** 带状态的测试外壳：让 onStateChange 真正回写，才能验证控件之间的联动 */
function renderStateful(initial: Partial<VideoDebugFormState> = {}) {
  function Harness() {
    const [state, setState] = useState(baseState(initial))
    return (
      <VideoDebugForm
        state={state}
        models={[]}
        groups={[]}
        isModelLoading={false}
        isSubmitting={false}
        onStateChange={(patch) => setState((prev) => ({ ...prev, ...patch }))}
        onSubmit={() => {}}
      />
    )
  }
  render(<Harness />)
}

const submitButton = () =>
  screen.getByRole('button', { name: 'Generate Video' })
const durationInput = () => screen.getByRole('spinbutton')
const videoUrlInput = () =>
  screen.getByLabelText('Reference Videos (URL, optional)')

/** 取某个字段 label 所在控件组里的原生 select（沿用旧控件未关联 htmlFor 的写法） */
function selectNear(label: string): HTMLSelectElement {
  const container = screen.getByText(label).closest('div')
  const select = container?.querySelector('select')
  if (!select) throw new Error(`select not found near label: ${label}`)
  return select
}

function optionValues(select: HTMLSelectElement): string[] {
  return Array.from(select.options).map((option) => option.value)
}

/**
 * 取复选框。Checkbox 组件渲染为 span[role=checkbox] + 隐藏表单 input，
 * 外层 <label> 会同时命中两者，故按无障碍角色与名称查询。
 */
function checkbox(name: string): HTMLElement {
  return screen.getByRole('checkbox', { name })
}

function addUrl(input: HTMLElement, url: string) {
  fireEvent.change(input, { target: { value: url } })
  fireEvent.keyDown(input, { key: 'Enter' })
}

describe('VideoDebugForm · HappyWan 专属控件', () => {
  it('HappyWan 模型展示全部专属控件，宽高比含 21:9，时长上限 45', () => {
    renderStateful()
    expect(screen.getByLabelText('Task Type')).toBeInTheDocument()
    expect(screen.getByLabelText('Output Format')).toBeInTheDocument()
    expect(checkbox('Return last frame')).toBeInTheDocument()
    expect(
      screen.getByLabelText('Reference Videos (URL, optional)')
    ).toBeInTheDocument()
    expect(
      screen.getByLabelText('Reference Audio (URL, optional)')
    ).toBeInTheDocument()
    expect(
      screen.getByText('Up to 10 public URLs (mp4/mov, 2-45s each).')
    ).toBeInTheDocument()
    expect(optionValues(selectNear('Aspect Ratio'))).toContain('21:9')
    expect(
      screen.getByText('2-45 seconds, or -1 for smart duration.')
    ).toBeInTheDocument()
    expect(durationInput()).toHaveAttribute('max', '45')
  })

  it('其他模型不展示任何专属控件，宽高比不含 21:9，时长上限 30', () => {
    renderStateful({ model: 'wan3.0-video' })
    expect(screen.queryByLabelText('Task Type')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Output Format')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('checkbox', { name: 'Return last frame' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByLabelText('Reference Videos (URL, optional)')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByLabelText('Reference Audio (URL, optional)')
    ).not.toBeInTheDocument()
    expect(optionValues(selectNear('Aspect Ratio'))).not.toContain('21:9')
    expect(
      screen.getByText('2-30 seconds, or -1 for smart duration.')
    ).toBeInTheDocument()
    expect(durationInput()).toHaveAttribute('max', '30')
  })

  it('任务类型四个选项齐全，切换后说明随之变化', () => {
    renderStateful()
    const taskType = screen.getByLabelText('Task Type')
    expect(optionValues(taskType as HTMLSelectElement)).toEqual([
      'auto',
      'reference',
      'edit',
      'extend',
    ])
    expect(
      screen.getByText(
        'The model decides the task type from the input material.'
      )
    ).toBeInTheDocument()

    fireEvent.change(taskType, { target: { value: 'extend' } })
    expect(
      screen.getByText('Extend reference videos. Aspect ratio is adaptive.')
    ).toBeInTheDocument()
  })

  it('选「视频编辑」：宽高比置为 adaptive 并锁定，时长置为 -1 并锁定', () => {
    renderStateful({ ratio: '16:9', duration: 10 })
    fireEvent.change(screen.getByLabelText('Task Type'), {
      target: { value: 'edit' },
    })
    expect(selectNear('Aspect Ratio')).toHaveValue('')
    expect(selectNear('Aspect Ratio')).toBeDisabled()
    expect(durationInput()).toHaveValue(-1)
    expect(durationInput()).toBeDisabled()
    // 图片不参与视频编辑，生成模式一并锁定
    expect(selectNear('Generation Mode')).toBeDisabled()
  })

  it('选「视频延长」：只锁定宽高比，时长仍可编辑', () => {
    renderStateful({ ratio: '16:9', duration: 10 })
    fireEvent.change(screen.getByLabelText('Task Type'), {
      target: { value: 'extend' },
    })
    expect(selectNear('Aspect Ratio')).toHaveValue('')
    expect(selectNear('Aspect Ratio')).toBeDisabled()
    expect(durationInput()).toHaveValue(10)
    expect(durationInput()).not.toBeDisabled()
  })

  it('从「视频编辑」切回「自动」：宽高比与时长恢复可编辑', () => {
    renderStateful({ referenceTaskType: 'edit' })
    fireEvent.change(screen.getByLabelText('Task Type'), {
      target: { value: 'auto' },
    })
    expect(selectNear('Aspect Ratio')).not.toBeDisabled()
    expect(durationInput()).not.toBeDisabled()
    expect(selectNear('Generation Mode')).not.toBeDisabled()
  })

  it('输出格式可在 MP4 / MOV 间切换', () => {
    renderStateful()
    const format = screen.getByLabelText('Output Format')
    expect(optionValues(format as HTMLSelectElement)).toEqual(['mp4', 'mov'])
    fireEvent.change(format, { target: { value: 'mov' } })
    expect(format).toHaveValue('mov')
  })

  it('开关默认与上游一致：音频开、水印关、不返回尾帧；点击即切换', () => {
    renderStateful()
    expect(checkbox('Audio')).toBeChecked()
    expect(checkbox('Watermark')).not.toBeChecked()
    expect(checkbox('Return last frame')).not.toBeChecked()

    fireEvent.click(checkbox('Return last frame'))
    fireEvent.click(checkbox('Watermark'))
    fireEvent.click(checkbox('Audio'))

    expect(checkbox('Return last frame')).toBeChecked()
    expect(checkbox('Watermark')).toBeChecked()
    expect(checkbox('Audio')).not.toBeChecked()
  })
})

describe('VideoDebugForm · 参考地址列表', () => {
  it('回车添加并去除首尾空白；失焦也添加；重复地址不重复添加', () => {
    renderStateful()
    addUrl(videoUrlInput(), '  https://example.com/a.mp4  ')
    expect(screen.getByText('https://example.com/a.mp4')).toBeInTheDocument()
    expect(videoUrlInput()).toHaveValue('')

    fireEvent.change(videoUrlInput(), {
      target: { value: 'https://example.com/a.mp4' },
    })
    fireEvent.blur(videoUrlInput())
    expect(screen.getAllByText('https://example.com/a.mp4')).toHaveLength(1)
  })

  it('可逐项移除', () => {
    renderStateful({
      referenceVideos: [
        'https://example.com/a.mp4',
        'https://example.com/b.mp4',
      ],
    })
    fireEvent.click(screen.getAllByRole('button', { name: 'Remove' })[0])
    expect(
      screen.queryByText('https://example.com/a.mp4')
    ).not.toBeInTheDocument()
    expect(screen.getByText('https://example.com/b.mp4')).toBeInTheDocument()
  })

  it('前缀不合法的地址给出提示且不添加，修正后提示消失', () => {
    renderStateful()
    addUrl(videoUrlInput(), 'ftp://example.com/a.mp4')
    expect(screen.getByText('Enter a valid URL.')).toBeInTheDocument()
    expect(videoUrlInput()).toHaveValue('ftp://example.com/a.mp4')

    addUrl(videoUrlInput(), 'https://example.com/a.mp4')
    expect(screen.queryByText('Enter a valid URL.')).not.toBeInTheDocument()
    expect(screen.getByText('https://example.com/a.mp4')).toBeInTheDocument()
  })

  it('视频不接受 data URI，音频接受', () => {
    renderStateful()
    addUrl(videoUrlInput(), 'data:video/mp4;base64,AAAA')
    expect(screen.getByText('Enter a valid URL.')).toBeInTheDocument()

    addUrl(
      screen.getByLabelText('Reference Audio (URL, optional)'),
      'data:audio/mp3;base64,AAAA'
    )
    expect(screen.getByText('data:audio/mp3;base64,AAAA')).toBeInTheDocument()
  })

  it('达到上限 10 个后不再追加', () => {
    renderStateful({
      referenceVideos: Array.from(
        { length: 10 },
        (_, i) => `https://example.com/${i}.mp4`
      ),
    })
    addUrl(videoUrlInput(), 'https://example.com/extra.mp4')
    expect(
      screen.queryByText('https://example.com/extra.mp4')
    ).not.toBeInTheDocument()
  })
})

describe('VideoDebugForm · 素材组合校验', () => {
  it('视频编辑缺少参考视频：给出原因并禁用生成按钮', () => {
    renderStateful({ referenceTaskType: 'edit' })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Video edit requires exactly one reference video.'
    )
    expect(submitButton()).toBeDisabled()
  })

  it('补上参考视频后校验通过，按钮恢复可用', () => {
    renderStateful({ referenceTaskType: 'edit' })
    addUrl(videoUrlInput(), 'https://example.com/src.mp4')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(submitButton()).toBeEnabled()
  })

  it('视频延长缺少参考视频', () => {
    renderStateful({ referenceTaskType: 'extend' })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Video extend requires at least one reference video.'
    )
  })

  it('视频编辑 / 延长不支持参考音频', () => {
    renderStateful({
      referenceTaskType: 'edit',
      referenceVideos: ['https://example.com/src.mp4'],
      referenceAudios: ['https://example.com/voice.mp3'],
    })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Reference audio is not supported in video edit and extend modes.'
    )
  })

  it('参考生视频缺少参考素材', () => {
    renderStateful({ referenceTaskType: 'reference' })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Reference mode requires reference images, videos or audio.'
    )
    expect(submitButton()).toBeDisabled()
  })

  it('首帧与参考视频混用：提示互斥', () => {
    renderStateful({
      images: ['data:image/png;base64,aaa'],
      referenceVideos: ['https://example.com/src.mp4'],
    })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'First/last frame cannot be mixed with reference video or audio.'
    )
  })

  it('视频编辑时已上传的图片提示会被忽略', () => {
    renderStateful({
      referenceTaskType: 'edit',
      referenceVideos: ['https://example.com/src.mp4'],
      images: ['data:image/png;base64,aaa'],
    })
    expect(
      screen.getByText('Uploaded images will be ignored in this mode.')
    ).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})
