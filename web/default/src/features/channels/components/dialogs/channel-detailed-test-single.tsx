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
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { testChannelDetailed } from '../../api'
import { useDetailedTestRun } from '../../hooks/use-detailed-test-run'
import type {
  ChannelDetailedTestItem,
  ChannelDetailedTestResult,
} from '../../types'
import { ChannelDetailedTestResultView } from './channel-detailed-test-result'

type ChannelDetailedTestSingleProps = {
  channelId: number
  // 全部可选模型（已包含默认测试模型），顺序即渠道配置顺序
  modelOptions: string[]
  defaultModel: string
  endpointType: string
  selectedItems: ChannelDetailedTestItem[]
  onRunningChange?: (running: boolean) => void
}

/** 单模型模式：选择一个模型执行勾选的子项，以卡片展示完整结果 */
export function ChannelDetailedTestSingle(
  props: ChannelDetailedTestSingleProps
) {
  const { t } = useTranslation()
  const [selectedModel, setSelectedModel] = useState(props.defaultModel)
  const [result, setResult] = useState<ChannelDetailedTestResult | null>(null)
  const [error, setError] = useState('')
  const { isRunning, start, cancel, isCurrent, finish } = useDetailedTestRun(
    props.onRunningChange
  )

  const runDetailedTest = useCallback(async () => {
    const { runId, controller } = start()
    setResult(null)
    setError('')

    try {
      const response = await testChannelDetailed(
        props.channelId,
        {
          model: selectedModel || undefined,
          endpoint_type:
            props.endpointType === 'auto' ? undefined : props.endpointType,
          tests: props.selectedItems,
        },
        controller.signal
      )
      if (!isCurrent(runId)) return
      if (!response.success) {
        throw new Error(response.message || t('Detailed test failed'))
      }
      if (!response.data) {
        throw new Error(t('Detailed test returned no data'))
      }
      setResult(response.data)
    } catch (caught: unknown) {
      if (!isCurrent(runId) || controller.signal.aborted) return
      const apiError = caught as {
        response?: { data?: { message?: string } }
        message?: string
      }
      setError(
        apiError.response?.data?.message ||
          apiError.message ||
          t('Detailed test failed')
      )
    } finally {
      finish(runId)
    }
  }, [
    props.channelId,
    props.endpointType,
    props.selectedItems,
    selectedModel,
    t,
    start,
    isCurrent,
    finish,
  ])

  return (
    <div className='flex flex-col gap-4'>
      <div className='flex flex-col gap-3 sm:flex-row sm:items-end'>
        <div className='flex flex-1 flex-col gap-2'>
          <Label htmlFor='detailed-test-model'>{t('Model')}</Label>
          <Select
            items={props.modelOptions.map((model) => ({
              value: model,
              label: model,
            }))}
            value={selectedModel}
            onValueChange={(value) => value !== null && setSelectedModel(value)}
            disabled={isRunning || props.modelOptions.length === 0}
          >
            <SelectTrigger id='detailed-test-model' className='w-full'>
              <SelectValue placeholder={t('Use channel default model')} />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                {props.modelOptions.map((model) => (
                  <SelectItem key={model} value={model}>
                    {model}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          {props.modelOptions.length === 0 && (
            <p className='text-muted-foreground text-xs'>
              {t('No models are configured. The channel default will be used.')}
            </p>
          )}
        </div>
        <div className='flex gap-2'>
          {isRunning ? (
            <Button type='button' variant='outline' onClick={cancel}>
              {t('Cancel test')}
            </Button>
          ) : (
            <Button
              type='button'
              onClick={runDetailedTest}
              disabled={
                (props.modelOptions.length > 0 && !selectedModel) ||
                props.selectedItems.length === 0
              }
            >
              {t('Run detailed test')}
            </Button>
          )}
        </div>
      </div>

      {error && (
        <Alert variant='destructive'>
          <AlertTitle>{t('Detailed test failed')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {result && <ChannelDetailedTestResultView result={result} />}
    </div>
  )
}
