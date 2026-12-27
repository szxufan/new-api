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
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription } from '@/components/ui/alert'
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
import { CopyButton } from '@/components/copy-button'
import { StatusBadge } from '@/components/status-badge'
import {
  formatArguments,
  formatDuration,
  formatMilliseconds,
  formatSpeed,
  ITEM_LABELS,
  MODALITY_ITEMS,
  modalityFailureHint,
  skippedMessage,
  statusDisplay,
} from '../../lib/channel-detailed-test'
import type {
  ChannelDetailedModalityItem,
  ChannelDetailedModalityResult,
  ChannelDetailedTestResult,
} from '../../types'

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

function MultimodalItemBlock({
  item,
  title,
  result,
}: {
  item: ChannelDetailedModalityItem
  title: string
  result: ChannelDetailedModalityResult
}) {
  const { t } = useTranslation()
  const skipped = result.status === 'skipped'
  const status = statusDisplay(result.status, t)
  return (
    <div className='flex min-w-0 flex-col gap-3 rounded-lg border p-3'>
      <div className='flex items-center justify-between gap-2'>
        <span className='text-sm font-medium'>{title}</span>
        <StatusBadge
          label={status.label}
          variant={status.variant}
          size='sm'
          copyable={false}
        />
      </div>
      {item === 'image' && result.image_url && (
        <img
          src={result.image_url}
          alt={t('Test image')}
          className='max-h-40 w-auto max-w-full rounded-md border object-contain'
        />
      )}
      {!skipped && (
        <>
          <div className='grid grid-cols-2 gap-3'>
            <MetricItem
              label={t('Expected answer')}
              value={result.expected || '-'}
            />
            <MetricItem
              label={t('Total time')}
              value={formatDuration(result.duration_ms, t)}
            />
          </div>
          {result.response_text && (
            <div className='flex flex-col gap-2'>
              <Label>{t('Model response')}</Label>
              <pre className='bg-muted/50 max-h-40 overflow-auto rounded-md border p-3 font-mono text-xs break-all whitespace-pre-wrap'>
                {result.response_text}
              </pre>
            </div>
          )}
        </>
      )}
      {result.error && (
        <Alert variant={skipped ? 'default' : 'destructive'}>
          <AlertDescription>
            {skipped ? (
              skippedMessage(result.failure_reason, result.error, t)
            ) : (
              <>
                {/* 上游拒绝时保留原始错误，便于定位是哪一层拒绝了请求 */}
                {modalityFailureHint(result.failure_reason, t) || result.error}
                {result.failure_reason === 'upstream_error' && (
                  <span className='block'>{result.error}</span>
                )}
              </>
            )}
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}

/** 单个模型的详细测试结果：总体状态 + 性能 / 工具调用 / 多模态卡片 + 原始 JSON */
export function ChannelDetailedTestResultView({
  result,
}: {
  result: ChannelDetailedTestResult
}) {
  const { t } = useTranslation()
  const overallStatus = statusDisplay(result.status, t)
  const performanceStatus = statusDisplay(result.performance.status, t)
  const toolCallStatus = statusDisplay(result.tool_call.status, t)
  const rawResult = JSON.stringify(result, null, 2)

  return (
    <div className='flex flex-col gap-4 py-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <StatusBadge
          label={overallStatus.label}
          variant={overallStatus.variant}
          copyable={false}
        />
        <span className='text-sm font-medium break-all'>{result.model}</span>
        {result.upstream_model && result.upstream_model !== result.model && (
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
              label={performanceStatus.label}
              variant={performanceStatus.variant}
              size='sm'
              copyable={false}
            />
          </CardAction>
        </CardHeader>
        <CardContent className='flex flex-col gap-3'>
          <div className='grid grid-cols-2 gap-3 lg:grid-cols-3'>
            <MetricItem
              label={t('First event')}
              value={formatMilliseconds(result.performance.first_event_ms, t)}
            />
            <MetricItem
              label={t('Time to first token (TTFT)')}
              value={formatMilliseconds(result.performance.first_token_ms, t)}
            />
            <MetricItem
              label={t('Prefill speed (estimated)')}
              value={formatSpeed(result.performance.prefill_tokens_per_second)}
            />
            <MetricItem
              label={t('Decode speed (estimated)')}
              value={formatSpeed(result.performance.decode_tokens_per_second)}
            />
            <MetricItem
              label={t('Generation time')}
              value={formatMilliseconds(result.performance.generation_ms, t)}
            />
            <MetricItem
              label={t('Total time')}
              value={formatDuration(result.performance.total_duration_ms, t)}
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
                {result.performance.status === 'skipped'
                  ? skippedMessage(
                      result.performance.failure_reason,
                      result.performance.error,
                      t
                    )
                  : result.performance.error}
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
              label={toolCallStatus.label}
              variant={toolCallStatus.variant}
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
              <AlertDescription>
                {result.tool_call.status === 'skipped'
                  ? skippedMessage(
                      result.tool_call.failure_reason,
                      result.tool_call.error,
                      t
                    )
                  : result.tool_call.error}
              </AlertDescription>
            </Alert>
          )}
        </CardContent>
      </Card>

      {result.multimodal && (
        <Card size='sm'>
          <CardHeader>
            <CardTitle>{t('Multimodal input')}</CardTitle>
            <CardDescription>
              {t(
                'Each item sends the media once; the model must read content that is not present in the prompt.'
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className='grid grid-cols-1 gap-3 lg:grid-cols-2'>
            {MODALITY_ITEMS.map((item) => (
              <MultimodalItemBlock
                key={item}
                item={item}
                title={t(ITEM_LABELS[item])}
                result={result.multimodal![item]}
              />
            ))}
          </CardContent>
        </Card>
      )}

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
  )
}
