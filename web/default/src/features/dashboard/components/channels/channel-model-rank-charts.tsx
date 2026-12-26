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
import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Boxes, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { computeTimeRange } from '@/lib/time'
import { useThemeCustomization } from '@/context/theme-customization-provider'
import { useTheme } from '@/context/theme-provider'
import { Skeleton } from '@/components/ui/skeleton'
import { getChannelQuotaDataByChannelAndModel } from '@/features/dashboard/api'
import { VChartLegendIsolate } from '@/features/dashboard/components/ui/vchart-legend-isolate'
import {
  getDefaultDays,
  processChannelModelChartData,
} from '@/features/dashboard/lib'
import type {
  DashboardFilters,
  ProcessedChannelModelChartData,
} from '@/features/dashboard/types'

let themeManagerPromise: Promise<
  (typeof import('@visactor/vchart'))['ThemeManager']
> | null = null

const CHANNEL_MODEL_CHARTS: {
  value: string
  labelKey: string
  specKey: keyof ProcessedChannelModelChartData
}[] = [
  {
    value: 'quota_rank',
    labelKey: 'Channel Model Consumption Ranking',
    specKey: 'spec_channel_model_quota_rank',
  },
  {
    value: 'count_rank',
    labelKey: 'Channel Model Call Count Ranking',
    specKey: 'spec_channel_model_count_rank',
  },
]

const TOP_CHANNEL_LIMIT_OPTIONS = [5, 10, 20, 50]

interface ChannelModelRankChartsProps {
  filters?: DashboardFilters
}

/**
 * 渠道模型排行卡片：Y 轴 Top N 渠道、系列为模型的堆叠条形图，
 * 与用户看板的用户模型消耗/调用次数排行对称。
 * 数据来自 /api/data/channels/models（渠道 × 模型聚合，仅管理员），
 * 时间范围跟随渠道看板共享筛选器。
 */
export function ChannelModelRankCharts(props: ChannelModelRankChartsProps) {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const { customization } = useThemeCustomization()
  const [themeReady, setThemeReady] = useState(false)
  const themeManagerRef = useRef<
    (typeof import('@visactor/vchart'))['ThemeManager'] | null
  >(null)
  const [topChannelLimit, setTopChannelLimit] = useState(10)

  useEffect(() => {
    const updateTheme = async () => {
      setThemeReady(false)
      if (!themeManagerPromise) {
        themeManagerPromise = import('@visactor/vchart').then(
          (m) => m.ThemeManager
        )
      }
      const ThemeManager = await themeManagerPromise
      themeManagerRef.current = ThemeManager
      ThemeManager.setCurrentTheme(resolvedTheme === 'dark' ? 'dark' : 'light')
      setThemeReady(true)
    }
    updateTheme()
  }, [resolvedTheme])

  const timeRange = useMemo(
    () =>
      computeTimeRange(
        getDefaultDays(props.filters?.time_granularity),
        props.filters?.start_timestamp,
        props.filters?.end_timestamp
      ),
    [props.filters]
  )

  const { data: channelModelData, isLoading } = useQuery({
    queryKey: ['dashboard', 'channel-model-quota', timeRange],
    queryFn: () => getChannelQuotaDataByChannelAndModel(timeRange),
    select: (res) => (res.success ? res.data : []),
    staleTime: 60_000,
  })

  const chartData = useMemo(
    () =>
      processChannelModelChartData(
        isLoading ? [] : (channelModelData ?? []),
        t,
        topChannelLimit,
        customization.preset
      ),
    [channelModelData, isLoading, t, topChannelLimit, customization.preset]
  )

  return (
    <div className='grid gap-3'>
      <div className='flex items-center gap-1.5 overflow-x-auto pb-1 sm:gap-2'>
        <div className='flex shrink-0 items-center gap-1.5 rounded-lg border p-0.5'>
          <span className='text-muted-foreground px-2 text-xs font-medium'>
            {t('Top Channels')}
          </span>
          {TOP_CHANNEL_LIMIT_OPTIONS.map((limit) => (
            <button
              key={limit}
              type='button'
              onClick={() => setTopChannelLimit(limit)}
              className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors ${
                topChannelLimit === limit
                  ? 'bg-primary text-primary-foreground shadow-sm'
                  : 'text-muted-foreground hover:bg-muted hover:text-foreground'
              }`}
            >
              {t('Top {{count}}', { count: limit })}
            </button>
          ))}
        </div>

        {isLoading && (
          <Loader2 className='text-muted-foreground size-4 animate-spin' />
        )}
      </div>

      {CHANNEL_MODEL_CHARTS.map((chart) => {
        const spec = chartData[chart.specKey]
        return (
          <div key={chart.value} className='overflow-hidden rounded-lg border'>
            <div className='flex w-full items-center gap-2 border-b px-3 py-2 sm:px-5 sm:py-3'>
              <Boxes className='text-muted-foreground/60 size-4' />
              <div className='text-sm font-semibold'>{t(chart.labelKey)}</div>
            </div>

            <div className='h-[300px] p-1.5 sm:h-96 sm:p-2'>
              {isLoading ? (
                <Skeleton className='h-full w-full' />
              ) : (
                themeReady &&
                spec && (
                  <VChartLegendIsolate
                    spec={spec}
                    chartKey={`channel-model-${chart.value}-${topChannelLimit}-${resolvedTheme}-${customization.preset}`}
                    resolvedTheme={resolvedTheme}
                  />
                )
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}
