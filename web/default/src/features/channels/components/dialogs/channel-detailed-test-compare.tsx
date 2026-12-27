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
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useIsMobile } from '@/hooks/use-mobile'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { MultiSelect } from '@/components/multi-select'
import { testChannelDetailed } from '../../api'
import { useDetailedTestRun } from '../../hooks/use-detailed-test-run'
import { type Translate } from '../../lib/channel-detailed-test'
import {
  cancelPendingEntries,
  createPendingEntries,
  getErrorMessage,
  orderSelectedModels,
  runModelComparison,
  type CompareEntries,
  type CompareModelEntry,
} from '../../lib/channel-detailed-test-compare'
import type { ChannelDetailedTestItem } from '../../types'
import { ChannelDetailedTestCompareTable } from './channel-detailed-test-compare-table'
import { ChannelDetailedTestResultView } from './channel-detailed-test-result'

type ChannelDetailedTestCompareProps = {
  channelId: number
  // 全部可选模型（已包含默认测试模型），顺序即渠道配置顺序
  modelOptions: string[]
  defaultModel: string
  endpointType: string
  selectedItems: ChannelDetailedTestItem[]
  onRunningChange?: (running: boolean) => void
}

// 对比至少需要两个模型
const MIN_COMPARE_MODELS = 2

function selectionHint(
  modelCount: number,
  selectedCount: number,
  t: Translate
) {
  if (modelCount === 0) {
    return t('This channel has no configured models.')
  }
  if (selectedCount < MIN_COMPARE_MODELS) {
    return t('Select at least two models to compare.')
  }
  return ''
}

function DetailsBody({ entry }: { entry: CompareModelEntry | undefined }) {
  const { t } = useTranslation()
  if (!entry) return null
  if (entry.state === 'error') {
    return (
      <Alert variant='destructive' className='mt-4'>
        <AlertTitle>{t('Detailed test failed')}</AlertTitle>
        <AlertDescription>{entry.error}</AlertDescription>
      </Alert>
    )
  }
  if (entry.state === 'done') {
    return <ChannelDetailedTestResultView result={entry.result} />
  }
  return null
}

/**
 * 对比模式：多选模型后依次执行勾选的子项，结果以表格对比（指标为行、模型为列）。
 * 每个模型复用单模型的详细测试接口，前一个模型结束后才开始下一个。
 */
export function ChannelDetailedTestCompare(
  props: ChannelDetailedTestCompareProps
) {
  const { t } = useTranslation()
  const isMobile = useIsMobile()
  // 默认选中渠道的默认测试模型，再由使用者补充要对比的模型
  const [selectedModels, setSelectedModels] = useState<string[]>(() =>
    props.defaultModel ? [props.defaultModel] : []
  )
  // 本次对比的模型（列顺序）与各自的执行状态；重新运行时整体重置
  const [runModels, setRunModels] = useState<string[]>([])
  const [entries, setEntries] = useState<CompareEntries>({})
  const [currentModel, setCurrentModel] = useState<string | null>(null)
  // 侧栏的开关与展示内容分开保存：关闭动画期间内容仍需可见
  const [detailsOpen, setDetailsOpen] = useState(false)
  const [details, setDetails] = useState<{
    model: string
    entry: CompareModelEntry
  } | null>(null)
  const { isRunning, start, cancel, isCurrent, finish } = useDetailedTestRun(
    props.onRunningChange
  )

  // 打开时快照该模型的结果，之后的重新运行不影响正在查看的内容
  const showDetails = (model: string) => {
    const entry = entries[model]
    if (!entry) return
    setDetails({ model, entry })
    setDetailsOpen(true)
  }

  // 执行顺序与表格列顺序都按渠道配置顺序，与勾选先后无关
  const orderedModels = useMemo(
    () => orderSelectedModels(selectedModels, props.modelOptions),
    [selectedModels, props.modelOptions]
  )
  const selectOptions = useMemo(
    () => props.modelOptions.map((model) => ({ label: model, value: model })),
    [props.modelOptions]
  )
  const canCompare = orderedModels.length >= MIN_COMPARE_MODELS

  const request = useCallback(
    async (model: string, signal: AbortSignal) => {
      const response = await testChannelDetailed(
        props.channelId,
        {
          model,
          endpoint_type:
            props.endpointType === 'auto' ? undefined : props.endpointType,
          tests: props.selectedItems,
        },
        signal
      )
      if (!response.success) {
        throw new Error(response.message || t('Detailed test failed'))
      }
      if (!response.data) {
        throw new Error(t('Detailed test returned no data'))
      }
      return response.data
    },
    [props.channelId, props.endpointType, props.selectedItems, t]
  )

  const runComparison = useCallback(async () => {
    const models = orderedModels
    const { runId, controller } = start()
    setRunModels(models)
    setEntries(createPendingEntries(models))
    try {
      await runModelComparison(models, request, {
        signal: controller.signal,
        errorMessage: (caught) =>
          getErrorMessage(caught, t('Detailed test failed')),
        onModelStart: (model) => {
          if (!isCurrent(runId)) return
          setCurrentModel(model)
          setEntries((prev) => ({ ...prev, [model]: { state: 'running' } }))
        },
        onModelDone: (model, result) => {
          if (!isCurrent(runId)) return
          setEntries((prev) => ({
            ...prev,
            [model]: { state: 'done', result },
          }))
        },
        onModelError: (model, error) => {
          if (!isCurrent(runId)) return
          setEntries((prev) => ({
            ...prev,
            [model]: { state: 'error', error },
          }))
        },
      })
    } finally {
      // 被取消或被新的运行取代时不动当前状态
      if (finish(runId)) setCurrentModel(null)
    }
  }, [orderedModels, request, start, isCurrent, finish, t])

  const cancelComparison = useCallback(() => {
    // 中止后的回调会被 runId 丢弃，不会再更新条目，因此在这里把未完成的模型标记为已取消
    setEntries((prev) => cancelPendingEntries(prev))
    setCurrentModel(null)
    cancel()
  }, [cancel])

  const currentIndex = currentModel ? runModels.indexOf(currentModel) : -1
  const hint = selectionHint(props.modelOptions.length, orderedModels.length, t)

  return (
    <div className='flex flex-col gap-4'>
      <div className='flex flex-col gap-2'>
        <Label>{t('Models to compare')}</Label>
        <div className='flex flex-col gap-2 sm:flex-row sm:items-start'>
          <MultiSelect
            className='flex-1'
            options={selectOptions}
            selected={orderedModels}
            onChange={setSelectedModels}
            placeholder={t('Select models to compare')}
          />
          <div className='flex shrink-0 gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setSelectedModels([...props.modelOptions])}
              disabled={props.modelOptions.length === 0}
            >
              {t('Select all')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setSelectedModels([])}
              disabled={selectedModels.length === 0}
            >
              {t('Clear')}
            </Button>
          </div>
        </div>
        {hint && <p className='text-muted-foreground text-xs'>{hint}</p>}
      </div>

      <div className='flex flex-wrap items-center gap-3'>
        {isRunning ? (
          <Button type='button' variant='outline' onClick={cancelComparison}>
            {t('Cancel test')}
          </Button>
        ) : (
          <Button
            type='button'
            onClick={runComparison}
            disabled={!canCompare || props.selectedItems.length === 0}
          >
            {orderedModels.length === 1
              ? t('Compare 1 model')
              : t('Compare {{count}} models', {
                  count: orderedModels.length,
                })}
          </Button>
        )}
        {currentModel && (
          <span className='text-muted-foreground text-sm break-all'>
            {t('Testing {{index}} of {{total}}: {{model}}', {
              index: currentIndex + 1,
              total: runModels.length,
              model: currentModel,
            })}
          </span>
        )}
      </div>

      {runModels.length > 0 && (
        <ChannelDetailedTestCompareTable
          models={runModels}
          entries={entries}
          items={props.selectedItems}
          onShowDetails={showDetails}
        />
      )}

      <Sheet
        open={detailsOpen}
        onOpenChange={(open) => {
          if (!open) setDetailsOpen(false)
        }}
      >
        <SheetContent
          side={isMobile ? 'bottom' : 'right'}
          className={
            isMobile
              ? 'max-h-[85dvh] gap-0 overflow-hidden rounded-t-xl p-0'
              : 'h-dvh w-full gap-0 overflow-hidden p-0 sm:max-w-3xl'
          }
        >
          {details && (
            <>
              <SheetHeader className='border-b px-4 py-3 text-start sm:px-5 sm:py-4'>
                <SheetTitle className='pr-10 break-all'>
                  {details.model}
                </SheetTitle>
                <SheetDescription className='pr-10'>
                  {t('Detailed test result')}
                </SheetDescription>
              </SheetHeader>
              <div className='min-h-0 flex-1 overflow-y-auto px-4 sm:px-5'>
                <DetailsBody entry={details.entry} />
              </div>
            </>
          )}
        </SheetContent>
      </Sheet>
    </div>
  )
}
