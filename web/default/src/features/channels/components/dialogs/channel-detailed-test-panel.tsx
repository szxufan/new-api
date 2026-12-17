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
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { CopyButton } from '@/components/copy-button'
import { StatusBadge, type StatusBadgeProps } from '@/components/status-badge'
import { testChannelDetailed } from '../../api'
import { formatResponseTime } from '../../lib'
import type {
  ChannelDetailedTestResult,
  ChannelDetailedTestStatus,
} from '../../types'

type ChannelDetailedTestPanelProps = {
  channelId: number
  models: string[]
  defaultTestModel?: string
  endpointType: string
  onRunningChange?: (running: boolean) => void
}

function statusDisplay(
  status: ChannelDetailedTestStatus,
  t: (key: string) => string
): { label: string; variant: StatusBadgeProps['variant'] } {
  switch (status) {
    case 'passed':
      return { label: t('Passed'), variant: 'success' }
    case 'partial':
      return { label: t('Partially passed'), variant: 'warning' }
    case 'skipped':
      return { label: t('Skipped'), variant: 'neutral' }
    default:
      return { label: t('Failed'), variant: 'danger' }
  }
}

function formatMilliseconds(value: number | null, t: (key: string) => string) {
  return value === null ? '-' : formatDuration(value, t)
}

// formatResponseTime 会把 0 渲染为“Not tested”（渠道列表的响应时间列语义）；
// 这里 0 表示耗时不可用，例如在建立中继信息前就失败，应显示为“-”
function formatDuration(value: number, t: (key: string) => string) {
  return value > 0 ? formatResponseTime(value, t) : '-'
}

function formatSpeed(value: number | null) {
  return value === null ? '-' : `${value.toFixed(2)} tokens/s`
}

function formatArguments(value?: string) {
  if (!value) return ''
  try {
    return JSON.stringify(JSON.parse(value), null, 2)
  } catch {
    return value
  }
}

function MetricItem({ label, value }: { label: string; value: string }) {
  return (
    <div className='min-w-0 rounded-lg border p-3'>
      <div className='text-muted-foreground text-xs'>{label}</div>
      <div
        className='mt-1 truncate text-sm font-medium tabular-nums'
        title={value}
      >
        {value}
      </div>
    </div>
  )
}

export function ChannelDetailedTestPanel({
  channelId,
  models,
  defaultTestModel,
  endpointType,
  onRunningChange,
}: ChannelDetailedTestPanelProps) {
  const { t } = useTranslation()
  const modelOptions = useMemo(
    () =>
      Array.from(
        new Set([defaultTestModel?.trim(), ...models].filter(Boolean))
      ) as string[],
    [defaultTestModel, models]
  )
  const defaultModel = defaultTestModel?.trim() || modelOptions[0] || ''
  const [selectedModel, setSelectedModel] = useState(defaultModel)
  const [result, setResult] = useState<ChannelDetailedTestResult | null>(null)
  const [error, setError] = useState('')
  const [isRunning, setIsRunning] = useState(false)
  const abortRef = useRef<AbortController | null>(null)
  const runIdRef = useRef(0)
  const isRunningRef = useRef(false)
  // 通过 ref 调用父级回调，使 updateRunning 与卸载清理 effect 的引用保持稳定：
  // 父组件传入内联函数时，不会因重新渲染而重新执行清理逻辑
  const onRunningChangeRef = useRef(onRunningChange)
  useEffect(() => {
    onRunningChangeRef.current = onRunningChange
  }, [onRunningChange])
  const updateRunning = useCallback((running: boolean) => {
    isRunningRef.current = running
    setIsRunning(running)
    onRunningChangeRef.current?.(running)
  }, [])

  useEffect(
    () => () => {
      runIdRef.current += 1
      abortRef.current?.abort()
      abortRef.current = null
      // 测试进行中被卸载（如切换标签页）：请求已中止，需让父组件退出“运行中”状态
      if (isRunningRef.current) {
        isRunningRef.current = false
        onRunningChangeRef.current?.(false)
      }
    },
    []
  )

  const cancelRun = useCallback(() => {
    runIdRef.current += 1
    abortRef.current?.abort()
    abortRef.current = null
    updateRunning(false)
  }, [updateRunning])

  const runDetailedTest = useCallback(async () => {
    const runId = ++runIdRef.current
    abortRef.current?.abort()
    const controller = new AbortController()
    abortRef.current = controller
    updateRunning(true)
    setResult(null)
    setError('')

    try {
      const response = await testChannelDetailed(
        channelId,
        {
          model: selectedModel || undefined,
          endpoint_type: endpointType === 'auto' ? undefined : endpointType,
        },
        controller.signal
      )
      if (runIdRef.current !== runId) return
      if (!response.success) {
        throw new Error(response.message || t('Detailed test failed'))
      }
      if (!response.data) {
        throw new Error(t('Detailed test returned no data'))
      }
      setResult(response.data)
    } catch (caught: unknown) {
      if (runIdRef.current !== runId || controller.signal.aborted) return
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
      if (runIdRef.current === runId) {
        abortRef.current = null
        updateRunning(false)
      }
    }
  }, [channelId, endpointType, selectedModel, t, updateRunning])

  const overallStatus = result ? statusDisplay(result.status, t) : null
  const rawResult = result ? JSON.stringify(result, null, 2) : ''

  return (
    <div className='flex flex-col gap-4 py-4'>
      <Alert>
        <AlertTitle>{t('Two real upstream requests')}</AlertTitle>
        <AlertDescription>
          {t(
            'Detailed testing runs a streaming performance request and a non-streaming tool-call request. Both may incur token charges.'
          )}
        </AlertDescription>
      </Alert>

      <div className='flex flex-col gap-3 sm:flex-row sm:items-end'>
        <div className='flex flex-1 flex-col gap-2'>
          <Label htmlFor='detailed-test-model'>{t('Model')}</Label>
          <Select
            items={modelOptions.map((model) => ({
              value: model,
              label: model,
            }))}
            value={selectedModel}
            onValueChange={(value) => value !== null && setSelectedModel(value)}
            disabled={isRunning || modelOptions.length === 0}
          >
            <SelectTrigger id='detailed-test-model' className='w-full'>
              <SelectValue placeholder={t('Use channel default model')} />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                {modelOptions.map((model) => (
                  <SelectItem key={model} value={model}>
                    {model}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          {modelOptions.length === 0 && (
            <p className='text-muted-foreground text-xs'>
              {t('No models are configured. The channel default will be used.')}
            </p>
          )}
        </div>
        <div className='flex gap-2'>
          {isRunning ? (
            <Button type='button' variant='outline' onClick={cancelRun}>
              {t('Cancel test')}
            </Button>
          ) : (
            <Button
              type='button'
              onClick={runDetailedTest}
              disabled={modelOptions.length > 0 && !selectedModel}
            >
              {t('Run detailed test')}
            </Button>
          )}
        </div>
      </div>

      <p className='text-muted-foreground text-xs'>
        {t(
          'Prefill and decode speeds are gateway-observed estimates that include network, queueing, and protocol conversion overhead.'
        )}
      </p>

      {isRunning && (
        <Alert>
          <Spinner />
          <AlertTitle>{t('Running detailed tests...')}</AlertTitle>
          <AlertDescription>
            {t('Performance and tool-call checks may take up to 3 minutes.')}
          </AlertDescription>
        </Alert>
      )}

      {error && (
        <Alert variant='destructive'>
          <AlertTitle>{t('Detailed test failed')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {result && overallStatus && (
        <div className='flex flex-col gap-4'>
          <div className='flex flex-wrap items-center gap-2'>
            <StatusBadge
              label={overallStatus.label}
              variant={overallStatus.variant}
              copyable={false}
            />
            <span className='text-sm font-medium break-all'>
              {result.model}
            </span>
            {result.upstream_model &&
              result.upstream_model !== result.model && (
                <span className='text-muted-foreground text-xs break-all'>
                  → {result.upstream_model}
                </span>
              )}
            <span className='text-muted-foreground text-xs tabular-nums'>
              {formatDuration(result.total_duration_ms, t)}
            </span>
          </div>

          <Card size='sm'>
            <CardHeader>
              <CardTitle>{t('Streaming performance')}</CardTitle>
              <CardDescription>
                {t('First token, prefill, decode, and stream health')}
              </CardDescription>
              <CardAction>
                <StatusBadge
                  label={statusDisplay(result.performance.status, t).label}
                  variant={statusDisplay(result.performance.status, t).variant}
                  size='sm'
                  copyable={false}
                />
              </CardAction>
            </CardHeader>
            <CardContent className='flex flex-col gap-3'>
              <div className='grid grid-cols-2 gap-3 lg:grid-cols-3'>
                <MetricItem
                  label={t('First event')}
                  value={formatMilliseconds(
                    result.performance.first_event_ms,
                    t
                  )}
                />
                <MetricItem
                  label={t('Time to first token (TTFT)')}
                  value={formatMilliseconds(
                    result.performance.first_token_ms,
                    t
                  )}
                />
                <MetricItem
                  label={t('Prefill speed (estimated)')}
                  value={formatSpeed(
                    result.performance.prefill_tokens_per_second
                  )}
                />
                <MetricItem
                  label={t('Decode speed (estimated)')}
                  value={formatSpeed(
                    result.performance.decode_tokens_per_second
                  )}
                />
                <MetricItem
                  label={t('Generation time')}
                  value={formatMilliseconds(
                    result.performance.generation_ms,
                    t
                  )}
                />
                <MetricItem
                  label={t('Total time')}
                  value={formatDuration(
                    result.performance.total_duration_ms,
                    t
                  )}
                />
                <MetricItem
                  label={t('Prompt tokens')}
                  value={String(result.performance.prompt_tokens)}
                />
                <MetricItem
                  label={t('Completion tokens')}
                  value={String(result.performance.completion_tokens)}
                />
                <MetricItem
                  label={t('Usage source')}
                  value={t(
                    result.performance.usage_source === 'adapter'
                      ? 'Adapter reported'
                      : result.performance.usage_source === 'estimated'
                        ? 'Local estimate'
                        : 'Unavailable'
                  )}
                />
                <MetricItem
                  label={t('Stream end reason')}
                  value={result.performance.stream_end_reason || '-'}
                />
              </div>
              {result.performance.error && (
                <Alert
                  variant={
                    result.performance.status === 'skipped'
                      ? 'default'
                      : 'destructive'
                  }
                >
                  <AlertDescription>
                    {result.performance.error}
                  </AlertDescription>
                </Alert>
              )}
            </CardContent>
          </Card>

          <Card size='sm'>
            <CardHeader>
              <CardTitle>{t('Tool calling')}</CardTitle>
              <CardDescription>
                {t(
                  'Validates the gateway tool-call path; this does not prove native upstream function calling.'
                )}
              </CardDescription>
              <CardAction>
                <StatusBadge
                  label={statusDisplay(result.tool_call.status, t).label}
                  variant={statusDisplay(result.tool_call.status, t).variant}
                  size='sm'
                  copyable={false}
                />
              </CardAction>
            </CardHeader>
            <CardContent className='flex flex-col gap-3'>
              <div className='grid grid-cols-2 gap-3 lg:grid-cols-3'>
                <MetricItem
                  label={t('Expected function')}
                  value={result.tool_call.expected_function}
                />
                <MetricItem
                  label={t('Actual function')}
                  value={result.tool_call.function_name || '-'}
                />
                <MetricItem
                  label={t('Total time')}
                  value={formatDuration(result.tool_call.duration_ms, t)}
                />
                <MetricItem
                  label={t('Location argument')}
                  value={result.tool_call.location || '-'}
                />
                <MetricItem
                  label={t('Valid JSON arguments')}
                  value={
                    result.tool_call.status === 'skipped'
                      ? '-'
                      : result.tool_call.arguments_valid
                        ? t('Yes')
                        : t('No')
                  }
                />
              </div>
              {result.tool_call.arguments && (
                <div className='flex flex-col gap-2'>
                  <Label>{t('Tool arguments')}</Label>
                  <pre className='bg-muted/50 max-h-48 overflow-auto rounded-md border p-3 font-mono text-xs break-all whitespace-pre-wrap'>
                    {formatArguments(result.tool_call.arguments)}
                  </pre>
                </div>
              )}
              {result.tool_call.error && (
                <Alert
                  variant={
                    result.tool_call.status === 'skipped'
                      ? 'default'
                      : 'destructive'
                  }
                >
                  <AlertDescription>{result.tool_call.error}</AlertDescription>
                </Alert>
              )}
            </CardContent>
          </Card>

          <Collapsible>
            <div className='flex items-center gap-2'>
              <CollapsibleTrigger
                render={<Button type='button' variant='ghost' size='sm' />}
              >
                {t('Raw JSON')}
              </CollapsibleTrigger>
              <CopyButton
                value={rawResult}
                tooltip={t('Copy detailed result')}
                successTooltip={t('Copied!')}
              />
            </div>
            <CollapsibleContent>
              <pre className='bg-muted/50 mt-2 max-h-72 overflow-auto rounded-md border p-3 font-mono text-xs break-all whitespace-pre-wrap'>
                {rawResult}
              </pre>
            </CollapsibleContent>
          </Collapsible>
        </div>
      )}
    </div>
  )
}
