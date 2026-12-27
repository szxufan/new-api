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
import { useMemo } from 'react'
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
import { StatusBadge } from '@/components/status-badge'
import {
  formatDuration,
  formatSpeed,
  skippedMessage,
  statusDisplay,
  type Translate,
} from '../../lib/channel-detailed-test'
import {
  buildCompareRows,
  findBestModels,
  type CompareEntries,
  type CompareModelEntry,
  type CompareRow,
} from '../../lib/channel-detailed-test-compare'
import type { ChannelDetailedTestItem } from '../../types'

// 行内最优值：与“通过”状态徽标同色，便于在同行中一眼定位
const BEST_VALUE_CLASS = 'font-medium text-success'
// 表头与首列固定，横向滚动时模型名与指标名始终可见
const STICKY_CELL_CLASS = 'bg-background sticky left-0 z-10 border-r'

type ChannelDetailedTestCompareTableProps = {
  // 列顺序即执行顺序
  models: string[]
  entries: CompareEntries
  items: ChannelDetailedTestItem[]
  onShowDetails: (model: string) => void
}

function formatMetricValue(
  value: number,
  format: 'duration' | 'speed' | 'count',
  t: Translate
) {
  switch (format) {
    case 'speed':
      return formatSpeed(value)
    case 'count':
      return String(value)
    default:
      return formatDuration(value, t)
  }
}

export function ChannelDetailedTestCompareTable(
  props: ChannelDetailedTestCompareTableProps
) {
  const { t } = useTranslation()
  const rows = useMemo(() => buildCompareRows(props.items, t), [props.items, t])
  // 每行里最优值所在的模型；未运行的行不会出现在结果里
  const bestByRow = useMemo(() => {
    const best: Record<string, string[]> = {}
    for (const row of rows) {
      if (row.kind === 'group' || !row.best) continue
      best[row.id] = findBestModels(props.models, props.entries, row, row.best)
    }
    return best
  }, [rows, props.models, props.entries])

  return (
    <div className='overflow-hidden rounded-lg border'>
      <Table className='w-full table-auto'>
        <TableHeader>
          <TableRow>
            <TableHead className={cn(STICKY_CELL_CLASS, 'w-44 min-w-44')}>
              {t('Metric')}
            </TableHead>
            {props.models.map((model) => {
              const entry = props.entries[model]
              const upstreamModel =
                entry?.state === 'done'
                  ? entry.result.upstream_model
                  : undefined
              const canShowDetails =
                entry?.state === 'done' || entry?.state === 'error'
              return (
                <TableHead
                  key={model}
                  className='min-w-44 align-top whitespace-normal'
                >
                  <div className='flex flex-col items-start gap-1'>
                    <span className='font-medium break-all'>{model}</span>
                    {upstreamModel && upstreamModel !== model && (
                      <span className='text-muted-foreground text-xs break-all'>
                        → {upstreamModel}
                      </span>
                    )}
                    {canShowDetails && (
                      <Button
                        variant='ghost'
                        size='sm'
                        className='h-7 px-2 text-xs'
                        onClick={() => props.onShowDetails(model)}
                      >
                        {t('Details')}
                      </Button>
                    )}
                  </div>
                </TableHead>
              )
            })}
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row, rowIndex) => {
            if (row.kind === 'group') {
              return (
                <TableRow key={row.id} className='hover:bg-transparent'>
                  <TableCell
                    colSpan={props.models.length + 1}
                    className='bg-muted/50 text-muted-foreground text-xs font-medium'
                  >
                    {row.label}
                  </TableCell>
                </TableRow>
              )
            }
            const bestModels = bestByRow[row.id] ?? []
            return (
              <TableRow key={row.id}>
                {/* 指标名作为行表头，读屏软件可逐行读出“指标 + 各模型的值” */}
                <TableHead
                  scope='row'
                  className={cn(
                    STICKY_CELL_CLASS,
                    'text-muted-foreground align-top'
                  )}
                >
                  {row.label}
                </TableHead>
                {props.models.map((model) => {
                  const entry = props.entries[model] ?? { state: 'pending' }
                  return (
                    <TableCell key={model} className='align-top'>
                      <CompareCell
                        row={row}
                        entry={entry}
                        primary={rowIndex === 0}
                        highlighted={bestModels.includes(model)}
                      />
                    </TableCell>
                  )
                })}
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </div>
  )
}

function CompareCell({
  row,
  entry,
  primary,
  highlighted,
}: {
  row: Exclude<CompareRow, { kind: 'group' }>
  entry: CompareModelEntry
  // 首行：展示执行状态；其余行未完成时留空
  primary: boolean
  highlighted: boolean
}) {
  const { t } = useTranslation()

  if (entry.state !== 'done') {
    if (!primary) {
      return <span className='text-muted-foreground'>-</span>
    }
    switch (entry.state) {
      case 'pending':
        return (
          <span className='text-muted-foreground text-xs'>{t('Queued')}</span>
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
      case 'running':
        return (
          <div className='text-muted-foreground flex items-center gap-2 text-sm'>
            <Spinner />
            <span>{t('Testing...')}</span>
          </div>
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
              className='text-destructive line-clamp-2 max-w-72 text-xs wrap-break-word whitespace-normal'
              title={entry.error}
            >
              {entry.error}
            </p>
          </div>
        )
      default:
        return null
    }
  }

  if (row.kind === 'item') {
    const summary = row.item(entry.result)
    const status = statusDisplay(summary.status, t)
    const message =
      summary.status === 'skipped'
        ? skippedMessage(summary.failureReason, summary.error, t)
        : summary.error
    return (
      <div className='flex flex-col items-start gap-1'>
        <StatusBadge
          label={status.label}
          variant={status.variant}
          size='sm'
          copyable={false}
        />
        {summary.durationMs > 0 && (
          <span
            className={cn(
              'text-muted-foreground text-xs tabular-nums',
              highlighted && BEST_VALUE_CLASS
            )}
            title={highlighted ? t('Best among compared models') : undefined}
          >
            {formatDuration(summary.durationMs, t)}
          </span>
        )}
        {message && (
          <p
            className={cn(
              'line-clamp-2 max-w-72 text-xs wrap-break-word whitespace-normal',
              summary.status === 'skipped'
                ? 'text-muted-foreground'
                : 'text-destructive'
            )}
            title={message}
          >
            {message}
          </p>
        )}
      </div>
    )
  }

  const value = row.value(entry.result)
  return (
    <span
      className={cn(
        'tabular-nums',
        value === null && 'text-muted-foreground',
        highlighted && BEST_VALUE_CLASS
      )}
      title={highlighted ? t('Best among compared models') : undefined}
    >
      {value === null ? '-' : formatMetricValue(value, row.format, t)}
    </span>
  )
}
