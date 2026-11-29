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
import { DatabaseZap } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { TimeGranularity } from '@/lib/time'
import { useThemeCustomization } from '@/context/theme-customization-provider'
import { useTheme } from '@/context/theme-provider'
import { VChartLegendIsolate } from '@/features/dashboard/components/ui/vchart-legend-isolate'
import { DEFAULT_TIME_GRANULARITY } from '@/features/dashboard/constants'
import {
  buildCacheHitRateData,
  buildCacheHitRateSpec,
  type SeriesNameGetter,
} from '@/features/dashboard/lib'
import type { QuotaDataItem } from '@/features/dashboard/types'

let themeManagerPromise: Promise<
  (typeof import('@visactor/vchart'))['ThemeManager']
> | null = null

interface CacheHitRateChartProps {
  data: QuotaDataItem[]
  loading?: boolean
  timeGranularity?: TimeGranularity
  // 系列维度可注入：渠道看板传入渠道名取值器
  getSeriesName?: SeriesNameGetter
}

/**
 * 缓存命中率卡片：每个模型/渠道一条命中率折线（0–100%）。
 * 数据口径见 QuotaDataItem/QuotaData 注释；无命中率数据（分母为 0）时显示占位文案。
 */
export function CacheHitRateChart(props: CacheHitRateChartProps) {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const { customization } = useThemeCustomization()
  const [themeReady, setThemeReady] = useState(false)
  const themeManagerRef = useRef<
    (typeof import('@visactor/vchart'))['ThemeManager'] | null
  >(null)
  const timeGranularity = props.timeGranularity ?? DEFAULT_TIME_GRANULARITY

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

  const data = props.loading ? [] : props.data
  const points = useMemo(
    () => buildCacheHitRateData(data, timeGranularity, props.getSeriesName),
    [data, timeGranularity, props.getSeriesName]
  )

  const spec = useMemo(
    () =>
      buildCacheHitRateSpec(
        data,
        timeGranularity,
        t,
        customization.preset,
        props.getSeriesName
      ),
    [data, timeGranularity, t, customization.preset, props.getSeriesName]
  )
  const chartKey = [
    props.loading ? 'loading' : 'ready',
    points.length,
    resolvedTheme,
    customization.preset,
    timeGranularity,
  ].join('-')

  return (
    <div className='overflow-hidden rounded-lg border'>
      <div className='flex w-full flex-col gap-1.5 border-b px-3 py-2 sm:gap-3 sm:px-5 sm:py-3'>
        <div className='flex items-center gap-2'>
          <DatabaseZap className='text-muted-foreground/60 size-4' />
          <div className='text-sm font-semibold'>{t('Cache Hit Rate')}</div>
          <span className='text-muted-foreground text-xs'>
            {t('Cache read tokens as a share of total prompt tokens')}
          </span>
        </div>
      </div>

      <div className='h-[300px] p-1.5 sm:h-96 sm:p-2'>
        {themeReady && points.length > 0 ? (
          <VChartLegendIsolate
            spec={spec}
            chartKey={chartKey}
            resolvedTheme={resolvedTheme}
          />
        ) : (
          <div className='text-muted-foreground flex h-full items-center justify-center text-sm'>
            {props.loading ? t('Loading...') : t('No cache hit rate data')}
          </div>
        )}
      </div>
    </div>
  )
}
