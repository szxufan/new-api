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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { StatusBadge } from '@/components/status-badge'
import {
  applyActionBadge,
  CONTEXT_PROBE_CAP_TOKENS,
  endpointStatusLabel,
  type CapabilityBadge,
  type CapabilityEntries,
  type CapabilityModelEntry,
  type CapabilityModelResult,
  formatProbeProgress,
  formatProbeValue,
  modalityBadge,
  ruleCoverageLabel,
  ruleLabel,
  sourceLabel,
  supportedEndpointTypes,
} from '../../lib/channel-capability-probe'
import type { Translate } from '../../lib/channel-detailed-test'
import type {
  ChannelCapabilityApplyResult,
  ChannelCapabilityModalityResult,
} from '../../types'

// 首列固定，横向滚动时模型名始终可见
const STICKY_CELL_CLASS = 'bg-background sticky left-0 z-10 border-r'
function EmptyCell() {
  return <span className='text-muted-foreground'>-</span>
}

type ChannelCapabilityProbeTableProps = {
  // 行顺序即执行顺序
  models: string[]
  entries: CapabilityEntries
  applyResults?: Record<string, ChannelCapabilityApplyResult>
  onShowDetails: (model: string) => void
  // 写入单个模型的探测结果；不可写入（没有可写字段或正在运行）时为 undefined
  onApplyModel?: (model: string) => void
}

export function ChannelCapabilityProbeTable(
  props: ChannelCapabilityProbeTableProps
) {
  const { t } = useTranslation()

  return (
    <div className='overflow-hidden rounded-lg border'>
      <Table className='w-max min-w-full table-auto'>
        <TableHeader>
          <TableRow>
            <TableHead className={cn(STICKY_CELL_CLASS, 'w-48 min-w-48')}>
              {t('Model')}
            </TableHead>
            <TableHead className='w-56 min-w-56'>{t('Status')}</TableHead>
            <TableHead className='w-44 min-w-44'>
              {t('Context length')}
            </TableHead>
            <TableHead className='w-44 min-w-44'>
              {t('Max output tokens')}
            </TableHead>
            <TableHead className='w-32 min-w-32'>{t('Image input')}</TableHead>
            <TableHead className='w-32 min-w-32'>{t('Video input')}</TableHead>
            <TableHead className='w-44 min-w-44'>
              {t('Reasoning effort')}
            </TableHead>
            <TableHead className='w-36 min-w-36'>{t('Endpoints')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {props.models.length === 0 ? (
            <TableRow>
              <TableCell
                colSpan={8}
                className='text-muted-foreground h-16 text-center text-sm'
              >
                {t('No models to probe.')}
              </TableCell>
            </TableRow>
          ) : (
            props.models.map((model) => (
              <TableRow key={model}>
                <TableHead
                  scope='row'
                  className={cn(STICKY_CELL_CLASS, 'align-top')}
                >
                  <ModelCell
                    model={model}
                    entry={props.entries[model]}
                    applyResult={props.applyResults?.[model]}
                    canApply={Boolean(
                      props.onApplyModel &&
                      props.entries[model]?.state === 'done'
                    )}
                    onShowDetails={() => props.onShowDetails(model)}
                    onApplyModel={() => props.onApplyModel?.(model)}
                  />
                </TableHead>
                {CAPABILITY_COLUMNS.map((column) => (
                  <TableCell key={column} className='align-top'>
                    <CapabilityCell
                      column={column}
                      entry={props.entries[model]}
                    />
                  </TableCell>
                ))}
              </TableRow>
            ))
          )}
        </TableBody>
      </Table>
    </div>
  )
}

const CAPABILITY_COLUMNS = [
  'status',
  'context',
  'max_output',
  'image',
  'video',
  'reasoning',
  'endpoints',
] as const

type CapabilityColumn = (typeof CAPABILITY_COLUMNS)[number]

// 写入结果显示写入结果；否则在元数据探测完成后提示写入会落到哪条记录：
// 已有精确记录、只覆盖本模型的规则（等同于精确匹配）、覆盖多个模型的规则（写入前需要选择）或新建
function metadataBadge(
  result: Partial<CapabilityModelResult> | undefined,
  applyResult: ChannelCapabilityApplyResult | undefined,
  t: Translate
): CapabilityBadge | null {
  if (applyResult) {
    if (applyResult.target === 'rule' && applyResult.action === 'updated') {
      return { label: t('Rule updated'), variant: 'success' }
    }
    return applyActionBadge(applyResult.action, t)
  }
  const metadata = result?.metadata
  if (metadata?.existing) {
    return { label: t('Metadata exists'), variant: 'info' }
  }
  if (metadata?.rule) {
    return { label: ruleLabel(metadata.rule, t), variant: 'info' }
  }
  if (metadata && !metadata.existing_error && !metadata.rule_error) {
    return { label: t('No metadata yet'), variant: 'neutral' }
  }
  if (result?.metadataError || metadata?.rule_error) {
    return { label: t('Upstream metadata unavailable'), variant: 'warning' }
  }
  return null
}

// 徽标的补充说明：命中规则时说明它覆盖了哪些模型、写入时会怎么处理
function metadataNote(
  result: Partial<CapabilityModelResult> | undefined,
  applyResult: ChannelCapabilityApplyResult | undefined,
  t: Translate
): string | null {
  if (applyResult) return null
  const rule = result?.metadata?.rule
  if (!rule) return null
  if (rule.only_this) {
    return t('Only matches this model; writing updates this rule.')
  }
  return `${ruleCoverageLabel(rule, t)} ${t('You will choose whether to update the rule or create a new record when writing.')}`
}

function ModelCell({
  model,
  entry,
  applyResult,
  canApply,
  onShowDetails,
  onApplyModel,
}: {
  model: string
  entry: CapabilityModelEntry | undefined
  applyResult?: ChannelCapabilityApplyResult
  canApply: boolean
  onShowDetails: () => void
  onApplyModel: () => void
}) {
  const { t } = useTranslation()
  const result = entry && 'result' in entry ? entry.result : undefined
  const upstreamModel = result?.upstreamModel ?? null
  const hasDetails =
    entry?.state === 'done' ||
    entry?.state === 'error' ||
    (entry?.state === 'running' && Object.keys(entry.result).length > 0)
  const badge = metadataBadge(result, applyResult, t)
  const note = metadataNote(result, applyResult, t)

  return (
    <div className='flex flex-col items-start gap-1'>
      <span className='font-medium break-all'>{model}</span>
      {upstreamModel && upstreamModel !== model && (
        <span className='text-muted-foreground text-xs break-all'>
          → {upstreamModel}
        </span>
      )}
      {badge && (
        <StatusBadge
          label={badge.label}
          variant={badge.variant}
          size='sm'
          copyable={false}
          title={note ?? undefined}
        />
      )}
      <div className='flex flex-wrap gap-1'>
        {hasDetails && (
          <Button
            variant='ghost'
            size='sm'
            className='h-7 px-2 text-xs'
            onClick={onShowDetails}
          >
            {t('Details')}
          </Button>
        )}
        {canApply && (
          <Button
            variant='outline'
            size='sm'
            className='h-7 px-2 text-xs'
            onClick={onApplyModel}
          >
            {t('Write metadata')}
          </Button>
        )}
      </div>
    </div>
  )
}

function CapabilityCell({
  column,
  entry,
}: {
  column: CapabilityColumn
  entry: CapabilityModelEntry | undefined
}) {
  if (column === 'status') {
    return <StatusCell entry={entry} />
  }
  if (!entry || !('result' in entry)) {
    return <EmptyCell />
  }
  const result = entry.result
  switch (column) {
    case 'context':
      return <LimitCell result={result} kind='context' />
    case 'max_output':
      return <LimitCell result={result} kind='max_output' />
    case 'image':
      return (
        <ModalityCell modality={result.image} error={result.modalityError} />
      )
    case 'video':
      return (
        <ModalityCell modality={result.video} error={result.modalityError} />
      )
    case 'reasoning':
      return <ReasoningCell result={result} />
    case 'endpoints':
      return <EndpointsCell result={result} />
    default:
      return <EmptyCell />
  }
}

function StatusCell({ entry }: { entry: CapabilityModelEntry | undefined }) {
  const { t } = useTranslation()
  switch (entry?.state) {
    case 'running':
      return (
        <div className='text-muted-foreground flex items-center gap-2 text-sm'>
          <Spinner />
          <span className='break-all'>
            {entry.progress
              ? formatProbeProgress(entry.progress, t)
              : t('Probing...')}
          </span>
        </div>
      )
    case 'done':
      return (
        <StatusBadge
          label={t('Done')}
          variant='success'
          size='sm'
          copyable={false}
        />
      )
    case 'error':
      return (
        <div className='flex flex-col items-start gap-1'>
          <StatusBadge
            label={t('Failed')}
            variant='danger'
            size='sm'
            copyable={false}
          />
          <p
            className='text-destructive line-clamp-2 max-w-56 text-xs wrap-break-word whitespace-normal'
            title={entry.error}
          >
            {entry.error}
          </p>
        </div>
      )
    case 'canceled':
      return (
        <StatusBadge
          label={t('Cancelled')}
          variant='neutral'
          size='sm'
          copyable={false}
        />
      )
    case 'pending':
      return (
        <span className='text-muted-foreground text-xs'>{t('Queued')}</span>
      )
    default:
      return <EmptyCell />
  }
}

function SourceTag({
  source,
  title,
}: {
  source: NonNullable<Parameters<typeof sourceLabel>[0]>
  title?: string
}) {
  const { t } = useTranslation()
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <StatusBadge
            label={sourceLabel(source, t)}
            variant='info'
            size='sm'
            copyable={false}
          />
        }
      />
      {title && <TooltipContent>{title}</TooltipContent>}
    </Tooltip>
  )
}

function LimitCell({
  result,
  kind,
}: {
  result: Partial<CapabilityModelResult>
  kind: 'context' | 'max_output'
}) {
  const { t } = useTranslation()
  if (kind === 'context') {
    const search = result.context
    if (!search) return <EmptyCell />
    if (search.status === 'cap_reached') {
      return (
        <ValueWithNote
          value={`≥ ${formatProbeValue(CONTEXT_PROBE_CAP_TOKENS)}`}
          note={t('Every request up to 1M tokens was accepted.')}
        />
      )
    }
    if (search.value === null) {
      return (
        <ValueWithNote
          value={
            search.lowerBound > 0
              ? `≥ ${formatProbeValue(search.lowerBound)}`
              : '-'
          }
          note={search.error}
          muted
        />
      )
    }
    return (
      <ValueWithNote value={formatProbeValue(search.value)} note={search.error}>
        {search.source && <SourceTag source={search.source} />}
      </ValueWithNote>
    )
  }
  const limit = result.maxOutput
  if (!limit && !result.maxOutputError) return <EmptyCell />
  if (!limit || limit.value === null) {
    return (
      <ValueWithNote
        value={
          limit?.lower_bound ? `≥ ${formatProbeValue(limit.lower_bound)}` : '-'
        }
        note={result.maxOutputError ?? limit?.error}
        muted
      />
    )
  }
  return (
    <ValueWithNote value={formatProbeValue(limit.value)} note={limit.error}>
      {limit.source && <SourceTag source={limit.source} />}
    </ValueWithNote>
  )
}

function ValueWithNote({
  value,
  note,
  muted,
  children,
}: {
  value: string
  note?: string
  muted?: boolean
  children?: ReactNode
}) {
  return (
    <div className='flex flex-col items-start gap-1'>
      <div className='flex flex-wrap items-center gap-1.5'>
        <span
          className={cn(
            'tabular-nums',
            (muted || value === '-') && 'text-muted-foreground'
          )}
        >
          {value}
        </span>
        {children}
      </div>
      {note && (
        <p
          className={cn(
            'line-clamp-2 max-w-56 text-xs wrap-break-word whitespace-normal',
            muted ? 'text-muted-foreground' : 'text-destructive'
          )}
          title={note}
        >
          {note}
        </p>
      )}
    </div>
  )
}

function ModalityCell({
  modality,
  error,
}: {
  modality: ChannelCapabilityModalityResult | null | undefined
  error: string | null | undefined
}) {
  const { t } = useTranslation()
  if (!modality) {
    return error ? (
      <ValueWithNote value='-' note={error} muted />
    ) : (
      <EmptyCell />
    )
  }
  const badge = modalityBadge(modality, t)
  const detail = modality.error || modality.failure_reason
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <StatusBadge
            label={badge?.label ?? '-'}
            variant={badge?.variant}
            size='sm'
            copyable={false}
          />
        }
      />
      {detail && <TooltipContent>{detail}</TooltipContent>}
    </Tooltip>
  )
}

function ReasoningCell({ result }: { result: Partial<CapabilityModelResult> }) {
  const { t } = useTranslation()
  const reasoning = result.reasoning
  if (!reasoning) {
    return result.reasoningError ? (
      <ValueWithNote value='-' note={result.reasoningError} muted />
    ) : (
      <EmptyCell />
    )
  }
  if (reasoning.confidence === 'verified' && reasoning.options?.length) {
    return (
      <Tooltip>
        <TooltipTrigger render={<div className='flex flex-wrap gap-1' />}>
          {reasoning.options.map((level) => (
            <StatusBadge
              key={level}
              label={level}
              variant='info'
              size='sm'
              copyable={false}
            />
          ))}
        </TooltipTrigger>
        <TooltipContent>{t('Functional test')}</TooltipContent>
      </Tooltip>
    )
  }
  if (reasoning.confidence === 'none') {
    return <SourceTag source='none' title={reasoning.error} />
  }
  return (
    <SourceTag
      source='uncertain'
      title={
        reasoning.error ??
        t(
          'Every level was accepted, but the response gave no evidence that it took effect.'
        )
      }
    />
  )
}

function EndpointsCell({ result }: { result: Partial<CapabilityModelResult> }) {
  const { t } = useTranslation()
  const endpoints = result.endpoints
  if (!endpoints) {
    return result.endpointsError ? (
      <ValueWithNote value='-' note={result.endpointsError} muted />
    ) : (
      <EmptyCell />
    )
  }
  const supported = supportedEndpointTypes(endpoints)
  const inconclusive = endpoints.filter(
    (endpoint) => endpoint.status === 'inconclusive'
  )
  const lines = endpoints.map((endpoint) => {
    const status = endpointStatusLabel(endpoint.status, t)
    const detail = endpoint.message ? ` — ${endpoint.message}` : ''
    return `${endpoint.type}: ${status}${detail}`
  })
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <div className='flex flex-col items-start gap-1 text-sm tabular-nums' />
        }
      >
        <span>
          {supported.length} / {endpoints.length} {t('supported')}
        </span>
        {inconclusive.length > 0 && (
          <span className='text-muted-foreground text-xs'>
            {inconclusive.length} {t('inconclusive')}
          </span>
        )}
      </TooltipTrigger>
      <TooltipContent className='max-w-96'>
        <ul className='space-y-0.5'>
          {lines.map((line) => (
            <li key={line} className='break-all'>
              {line}
            </li>
          ))}
        </ul>
      </TooltipContent>
    </Tooltip>
  )
}
