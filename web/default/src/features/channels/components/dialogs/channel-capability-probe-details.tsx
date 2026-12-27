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
import { useIsMobile } from '@/hooks/use-mobile'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { StatusBadge } from '@/components/status-badge'
import {
  CAPABILITY_PROBE_ITEM_LABELS,
  CONTEXT_STAGE_LABELS,
  type CapabilityModelEntry,
  type CapabilityModelResult,
  type ContextSearchStatus,
  endpointStatusLabel,
  formatProbeValue,
  modalityBadge,
  type ProbeValueSource,
  ruleCoverageLabel,
  ruleLabel,
  sourceLabel,
} from '../../lib/channel-capability-probe'
import { formatDuration } from '../../lib/channel-detailed-test'
import type {
  ChannelCapabilityExistingMeta,
  ChannelCapabilityModalityResult,
  ChannelCapabilityReasoningResult,
} from '../../types'

export function ChannelCapabilityProbeDetails({
  model,
  entry,
  open,
  onOpenChange,
}: {
  model: string
  // 打开时快照该模型的结果，之后的重新运行不影响正在查看的内容
  entry: CapabilityModelEntry | null
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const isMobile = useIsMobile()

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side={isMobile ? 'bottom' : 'right'}
        className={
          isMobile
            ? 'max-h-[85dvh] gap-0 overflow-hidden rounded-t-xl p-0'
            : 'h-dvh w-full gap-0 overflow-hidden p-0 sm:max-w-3xl'
        }
      >
        {entry && (
          <>
            <SheetHeader className='border-b px-4 py-3 text-start sm:px-5 sm:py-4'>
              <SheetTitle className='pr-10 break-all'>{model}</SheetTitle>
              <SheetDescription className='pr-10'>
                {t('Capability probe result')}
              </SheetDescription>
            </SheetHeader>
            <div className='min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4 sm:px-5'>
              {entry.state === 'error' ? (
                <Alert variant='destructive'>
                  <AlertTitle>{t('Capability probe failed')}</AlertTitle>
                  <AlertDescription>{entry.error}</AlertDescription>
                </Alert>
              ) : (
                (entry.state === 'done' || entry.state === 'running') && (
                  <DetailsBody entry={entry} />
                )
              )}
              {entry.state === 'canceled' && (
                <p className='text-muted-foreground text-sm'>
                  {t('Cancelled')}
                </p>
              )}
            </div>
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}

function Section({
  title,
  error,
  children,
}: {
  title: string
  error?: string | null
  children: ReactNode
}) {
  return (
    <section className='space-y-2'>
      <div className='text-sm font-medium'>{title}</div>
      {error && (
        <p className='text-destructive text-xs wrap-break-word'>{error}</p>
      )}
      {children}
    </section>
  )
}

function DetailsBody({
  entry,
}: {
  entry: Extract<CapabilityModelEntry, { state: 'running' } | { state: 'done' }>
}) {
  const { t } = useTranslation()
  const result: Partial<CapabilityModelResult> = entry.result
  const context = result.context
  const maxOutput = result.maxOutput

  return (
    <>
      {result.upstreamModel && (
        <Section title={t('Upstream model')}>
          <p className='text-sm break-all'>{result.upstreamModel}</p>
        </Section>
      )}

      <Section
        title={t(CAPABILITY_PROBE_ITEM_LABELS.context)}
        error={context ? undefined : result.metadataError}
      >
        {context ? (
          <>
            <LimitSummary
              value={context.value}
              source={context.source}
              lowerBound={context.lowerBound}
              status={context.status}
              error={context.error}
            />
            {context.trace.length > 0 && (
              <TraceTable
                columns={[
                  'Stage',
                  'Target tokens',
                  'Accepted',
                  'Tokens',
                  'Status',
                  'Duration',
                  'Message',
                ].map((column) => t(column))}
                rows={context.trace.map((item) => [
                  t(CONTEXT_STAGE_LABELS[item.stage]),
                  formatProbeValue(item.target),
                  item.accepted ? t('Yes') : t('No'),
                  formatProbeValue(item.tokens),
                  item.statusCode ? String(item.statusCode) : '-',
                  formatDuration(item.durationMs, t),
                  item.message ?? '',
                ])}
              />
            )}
          </>
        ) : (
          <EmptyNote />
        )}
      </Section>

      <Section
        title={t(CAPABILITY_PROBE_ITEM_LABELS.max_output)}
        error={result.maxOutputError}
      >
        {maxOutput ? (
          <>
            <LimitSummary
              value={maxOutput.value}
              source={maxOutput.source ?? null}
              lowerBound={maxOutput.lower_bound ?? 0}
              status={maxOutput.value === null ? 'inconclusive' : 'done'}
              error={maxOutput.error}
            />
            {maxOutput.trace.length > 0 && (
              <TraceTable
                columns={[
                  'Step',
                  'Accepted',
                  'Tokens',
                  'Reported limit',
                  'Status',
                  'Duration',
                  'Message',
                ].map((column) => t(column))}
                rows={maxOutput.trace.map((item) => [
                  item.label,
                  item.accepted ? t('Yes') : t('No'),
                  formatProbeValue(item.tokens),
                  formatProbeValue(item.reported_limit),
                  item.status_code ? String(item.status_code) : '-',
                  formatDuration(item.duration_ms, t),
                  item.message ?? '',
                ])}
              />
            )}
          </>
        ) : (
          <EmptyNote />
        )}
      </Section>

      <Section
        title={t(CAPABILITY_PROBE_ITEM_LABELS.modality)}
        error={result.modalityError}
      >
        <ModalityRow label={t('Image input')} modality={result.image} />
        <ModalityRow label={t('Video input')} modality={result.video} />
        {!result.image && !result.video && <EmptyNote />}
      </Section>

      <Section
        title={t(CAPABILITY_PROBE_ITEM_LABELS.reasoning)}
        error={result.reasoningError}
      >
        {result.reasoning ? (
          <>
            <ReasoningSummary reasoning={result.reasoning} />
            {result.reasoning.levels.length > 0 && (
              <TraceTable
                columns={[
                  'Level',
                  'Accepted',
                  'Reasoning tokens',
                  'Message',
                ].map((column) => t(column))}
                rows={result.reasoning.levels.map((level) => [
                  level.level,
                  level.accepted ? t('Yes') : t('No'),
                  formatProbeValue(level.reasoning_tokens),
                  level.message ?? '',
                ])}
              />
            )}
          </>
        ) : (
          <EmptyNote />
        )}
      </Section>

      <Section
        title={t(CAPABILITY_PROBE_ITEM_LABELS.endpoints)}
        error={result.endpointsError}
      >
        {result.endpoints ? (
          <TraceTable
            columns={[
              'Endpoint',
              'Status',
              'Status code',
              'Duration',
              'Message',
            ].map((column) => t(column))}
            rows={result.endpoints.map((endpoint) => [
              endpoint.type,
              endpointStatusLabel(endpoint.status, t),
              endpoint.status_code ? String(endpoint.status_code) : '-',
              formatDuration(endpoint.duration_ms, t),
              endpoint.message ?? '',
            ])}
          />
        ) : (
          <EmptyNote />
        )}
      </Section>

      {result.metadata?.existing && (
        <Section title={t('Existing metadata')}>
          <ExistingMetaList meta={result.metadata.existing} />
        </Section>
      )}

      {result.metadata?.rule && (
        <Section title={t('Matched rule')}>
          <p className='text-sm break-all'>
            {ruleLabel(result.metadata.rule, t)}
            <span className='text-muted-foreground'>
              {' · '}
              {ruleCoverageLabel(result.metadata.rule, t)}
              {result.metadata.rule.only_this
                ? ` ${t('Only matches this model; writing updates this rule.')}`
                : ''}
            </span>
          </p>
        </Section>
      )}
    </>
  )
}

function EmptyNote() {
  const { t } = useTranslation()
  return <p className='text-muted-foreground text-xs'>{t('Not probed')}</p>
}

function LimitSummary({
  value,
  source,
  lowerBound,
  status,
  error,
}: {
  value: number | null
  source: ProbeValueSource | null
  lowerBound: number
  status: ContextSearchStatus
  error?: string
}) {
  const { t } = useTranslation()
  let text = '-'
  if (value !== null) {
    text = formatProbeValue(value)
  } else if (lowerBound > 0) {
    text = `≥ ${formatProbeValue(lowerBound)}`
  }
  return (
    <div className='space-y-1 text-sm'>
      <div className='flex flex-wrap items-center gap-2'>
        <span className='font-medium tabular-nums'>{text}</span>
        {source && (
          <StatusBadge
            label={sourceLabel(source, t)}
            variant='info'
            size='sm'
            copyable={false}
          />
        )}
        {status === 'cap_reached' && (
          <span className='text-muted-foreground text-xs'>
            {t('Every request up to 1M tokens was accepted.')}
          </span>
        )}
      </div>
      {error && (
        <p className='text-muted-foreground text-xs wrap-break-word'>{error}</p>
      )}
    </div>
  )
}

function ModalityRow({
  label,
  modality,
}: {
  label: string
  modality: ChannelCapabilityModalityResult | null | undefined
}) {
  const { t } = useTranslation()
  if (!modality) return null
  const badge = modalityBadge(modality, t)
  return (
    <div className='space-y-1'>
      <div className='flex flex-wrap items-center gap-2 text-sm'>
        <span>{label}</span>
        {badge && (
          <StatusBadge
            label={badge.label}
            variant={badge.variant}
            size='sm'
            copyable={false}
          />
        )}
        <span className='text-muted-foreground text-xs'>
          {formatDuration(modality.duration_ms, t)}
        </span>
      </div>
      {modality.error && (
        <p className='text-muted-foreground text-xs wrap-break-word'>
          {modality.error}
        </p>
      )}
    </div>
  )
}

function ReasoningSummary({
  reasoning,
}: {
  reasoning: ChannelCapabilityReasoningResult
}) {
  const { t } = useTranslation()
  if (reasoning.confidence === 'verified') {
    return (
      <div className='flex flex-wrap items-center gap-1.5'>
        {reasoning.options?.map((level) => (
          <StatusBadge
            key={level}
            label={level}
            variant='info'
            size='sm'
            copyable={false}
          />
        ))}
      </div>
    )
  }
  if (reasoning.confidence === 'none') {
    return (
      <div className='space-y-1'>
        <StatusBadge
          label={t('No reasoning levels')}
          variant='neutral'
          size='sm'
          copyable={false}
        />
        <p className='text-muted-foreground text-xs'>
          {t('The model rejected reasoning_effort for every level.')}
        </p>
      </div>
    )
  }
  return (
    <div className='space-y-1'>
      <StatusBadge
        label={t('Inconclusive')}
        variant='warning'
        size='sm'
        copyable={false}
      />
      <p className='text-muted-foreground text-xs'>
        {reasoning.error ??
          t(
            'Every level was accepted, but the response gave no evidence that it took effect.'
          )}
      </p>
    </div>
  )
}

function ExistingMetaList({ meta }: { meta: ChannelCapabilityExistingMeta }) {
  const { t } = useTranslation()
  const rows: Array<[string, string]> = [
    [t('Context length'), formatProbeValue(meta.context_length)],
    [t('Max output tokens'), formatProbeValue(meta.max_output_tokens)],
    [
      t('Image input'),
      meta.support_image_input ? t('Supported') : t('Not supported'),
    ],
    [
      t('Video input'),
      meta.support_video_input ? t('Supported') : t('Not supported'),
    ],
    [t('Reasoning effort'), meta.reasoning_options.join(', ') || '-'],
    [t('Endpoints'), meta.endpoints.join(', ') || '-'],
  ]
  return (
    <dl className='grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm'>
      {rows.map(([label, value]) => (
        <div key={label} className='contents'>
          <dt className='text-muted-foreground'>{label}</dt>
          <dd className='break-all'>{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function TraceTable({
  columns,
  rows,
}: {
  columns: string[]
  rows: string[][]
}) {
  return (
    <div className='overflow-hidden rounded-md border'>
      <Table className='w-full table-auto'>
        <TableHeader>
          <TableRow>
            {columns.map((column) => (
              <TableHead key={column} className='text-xs'>
                {column}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row, index) => (
            <TableRow key={index}>
              {row.map((cell, cellIndex) => (
                <TableCell
                  key={cellIndex}
                  className='py-1.5 text-xs whitespace-normal'
                  title={cell}
                >
                  {cell || '-'}
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
