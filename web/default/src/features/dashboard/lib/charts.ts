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
import { dataScheme as vchartDefaultDataScheme } from '@visactor/vchart/esm/theme/color-scheme/builtin/default'
import { getCurrencyDisplay } from '@/lib/currency'
import { formatChartTime, type TimeGranularity } from '@/lib/time'
import { MAX_CHART_TREND_POINTS } from '@/features/dashboard/constants'
import type {
  QuotaDataItem,
  ChannelQuotaDataItem,
  ProcessedChartData,
  ProcessedUserChartData,
  ProcessedChannelModelChartData,
} from '@/features/dashboard/types'
import { SERIES_LEGEND_ID } from './legend-selection'

/**
 * 生成「可隔离 + 可叠加多选」图例配置。
 *
 * - `selectMode: 'multiple'` 保证每次点击只翻转一个图例项，组件层据此用对称差
 *   反推被点击项（见 lib/legend-selection.ts）。
 * - `filter: false` 关闭 VChart 的默认点击过滤，改由组件在 `legendItemClick`
 *   回调中调用 `setLegendSelectedDataById` 接管，实现「首次点击隔离、后续叠加」。
 * - `id` 固定为 {@link SERIES_LEGEND_ID}，供组件定位图例组件实例。
 */
function makeSeriesLegend(
  orient?: 'top' | 'left' | 'right' | 'bottom'
): Record<string, unknown> {
  return {
    id: SERIES_LEGEND_ID,
    visible: true,
    filter: false,
    selectMode: 'multiple',
    ...(orient ? { orient } : {}),
  }
}

type TFunction = (key: string) => string
type TooltipLineItem = {
  key: string
  value: string | number
  datum?: Record<string, unknown>
  hasShape?: boolean
  shapeType?: string
  shapeFill?: string
  shapeStroke?: string
  shapeSize?: number
}

const THEME_CHART_COLOR_VARIABLES = [
  '--chart-1',
  '--chart-2',
  '--chart-3',
  '--chart-4',
  '--chart-5',
] as const

function getThemeChartColors(themeKey?: string): string[] {
  if (typeof document === 'undefined') return []
  void themeKey

  const bodyStyle = window.getComputedStyle(document.body)
  const rootStyle = window.getComputedStyle(document.documentElement)

  return THEME_CHART_COLOR_VARIABLES.map((name) => {
    return (
      bodyStyle.getPropertyValue(name) || rootStyle.getPropertyValue(name)
    ).trim()
  }).filter(Boolean)
}

function getVChartDefaultColors(domainLength: number, themeKey?: string) {
  const themeColors = getThemeChartColors(themeKey)
  if (themeColors.length > 0) {
    return Array.from(
      { length: Math.max(domainLength, themeColors.length) },
      (_, index) => themeColors[index % themeColors.length]
    )
  }

  const scheme =
    vchartDefaultDataScheme.find(
      (item) => !item.maxDomainLength || domainLength <= item.maxDomainLength
    ) ?? vchartDefaultDataScheme[vchartDefaultDataScheme.length - 1]

  return scheme.scheme
}

function renderQuotaCompat(rawQuota: number, digits = 4): string {
  const { config, meta } = getCurrencyDisplay()
  if (meta.kind === 'tokens') return rawQuota.toLocaleString()
  const usd = rawQuota / config.quotaPerUnit
  const rate = 'exchangeRate' in meta ? meta.exchangeRate : 1
  const symbol = 'symbol' in meta ? meta.symbol : '$'
  const value = usd * rate
  const fixed = value.toFixed(digits)
  if (parseFloat(fixed) === 0 && rawQuota > 0 && value > 0) {
    return symbol + Math.pow(10, -digits).toFixed(digits)
  }
  return symbol + fixed
}

/**
 * 图表系列名取值器：模型看板取 model_name，渠道看板取渠道名。
 * spec 内部字段名沿用 Model/Time 等历史 key，仅为数据字段，不影响展示文案。
 */
export type SeriesNameGetter = (item: QuotaDataItem) => string

const defaultSeriesNameGetter: SeriesNameGetter = (item) =>
  item.model_name || 'Unknown'

/** 渠道系列名：优先渠道名；已删除渠道（名称为空）回退为 #id；无渠道日志归入 Unknown */
export const getChannelSeriesName: SeriesNameGetter = (item) => {
  const channel = item as ChannelQuotaDataItem
  if (channel.channel_name) return channel.channel_name
  return channel.channel_id ? `#${channel.channel_id}` : 'Unknown'
}

/**
 * Process and aggregate chart data
 *
 * 图例（legends）交互约定：
 * - 模型趋势 / 排行这类多序列图（spec_line、spec_area、spec_model_line、
 *   spec_rank_bar）统一使用 `selectMode: 'multiple'`，点击图例只会切换被点击
 *   项的显示 / 隐藏，其余项保持不变，因此可以叠加显示多个模型做对比。
 * - 注意：VChart / vrender 只识别 `'multiple'` 与 `'single'`，写成 `'multi'`
 *   属于非法值，会静默回退成单选隔离（点一个取消上一个），务必不要写错。
 * - 饼图（spec_pie、spec_quota_pie）不显式设置 selectMode，沿用 VChart 默认的 `'multiple'` 行为。
 */
export function processChartData(
  data: QuotaDataItem[],
  timeGranularity: TimeGranularity = 'day',
  t?: TFunction,
  themeKey?: string,
  chartCornerRadius?: number,
  getSeriesName: SeriesNameGetter = defaultSeriesNameGetter
): ProcessedChartData {
  const tt: TFunction = t ?? ((x) => x)
  const otherLabel = tt('Other')

  const formatInt = (value: number) =>
    Intl.NumberFormat(undefined, { maximumFractionDigits: 0 }).format(value)
  const formatQuotaValue = (value: number) => renderQuotaCompat(value, 4)
  const formatQuotaTotal = (value: number) => renderQuotaCompat(value, 2)

  const MAX_TOOLTIP_MODELS = 15
  const isOtherTooltipKey = (key: string) =>
    key === 'Other' || key === otherLabel

  const makeTooltipDimensionUpdateContent = (options?: {
    collapseOverflow?: boolean
  }) => {
    const collapseOverflow = options?.collapseOverflow ?? true

    return (array: TooltipLineItem[]) => {
      const modelItems = array.filter((item) => !isOtherTooltipKey(item.key))
      const otherItems = array.filter((item) => isOtherTooltipKey(item.key))
      modelItems.sort((a, b) => (Number(b.value) || 0) - (Number(a.value) || 0))
      array = [...modelItems, ...otherItems]

      let sum = 0
      for (let i = 0; i < array.length; i++) {
        const v = Number(array[i].value) || 0
        if (
          array[i].datum &&
          (array[i].datum as Record<string, unknown>)?.TimeSum
        ) {
          sum =
            Number((array[i].datum as Record<string, unknown>)?.TimeSum) || sum
        }
        array[i].value = formatQuotaValue(v)
      }

      if (collapseOverflow && array.length > MAX_TOOLTIP_MODELS) {
        const visible = modelItems.slice(0, MAX_TOOLTIP_MODELS)
        const otherSum = [
          ...modelItems.slice(MAX_TOOLTIP_MODELS),
          ...otherItems,
        ].reduce((sum, item) => {
          const raw = item.datum
            ? Number((item.datum as Record<string, unknown>)?.rawQuota) || 0
            : 0
          return sum + raw
        }, 0)
        array = [
          ...visible,
          {
            key: otherLabel,
            value: formatQuotaValue(otherSum),
            hasShape: true,
            shapeType: 'square',
            shapeFill: otherTooltipColor,
            shapeStroke: otherTooltipColor,
            shapeSize: 8,
          },
        ]
      }

      array.unshift({
        key: tt('Total:'),
        value: formatQuotaValue(sum),
      })
      return array
    }
  }

  if (!data || data.length === 0) {
    return {
      spec_pie: {
        type: 'pie',
        data: [{ id: 'id0', values: [] }],
        outerRadius: 0.8,
        innerRadius: 0.5,
        padAngle: 0.6,
        valueField: 'value',
        categoryField: 'type',
        title: {
          visible: true,
          text: tt('Call Count Distribution'),
          subtext: tt('No data available'),
        },
        legends: { visible: false },
        label: { visible: false },
        tooltip: {
          mark: {
            content: [],
          },
        },
      },
      spec_line: {
        type: 'bar',
        data: [{ id: 'barData', values: [] }],
        xField: 'Time',
        yField: 'Usage',
        seriesField: 'Model',
        stack: true,
        legends: makeSeriesLegend(),
      },
      spec_area: {
        type: 'area',
        data: [{ id: 'areaData', values: [] }],
        xField: 'Time',
        yField: 'Usage',
        seriesField: 'Model',
        stack: true,
        legends: makeSeriesLegend(),
      },
      spec_model_line: {
        type: 'area',
        data: [{ id: 'lineData', values: [] }],
        xField: 'Time',
        yField: 'Count',
        seriesField: 'Model',
        legends: makeSeriesLegend(),
        title: {
          visible: true,
          text: tt('Call Trend'),
        },
      },
      spec_rank_bar: {
        type: 'bar',
        data: [{ id: 'rankData', values: [] }],
        xField: 'Model',
        yField: 'Count',
        seriesField: 'Model',
        legends: makeSeriesLegend(),
        title: {
          visible: true,
          text: tt('Call Count Ranking'),
        },
      },
      spec_quota_pie: {
        type: 'pie',
        data: [{ id: 'id0', values: [] }],
        outerRadius: 0.8,
        innerRadius: 0.5,
        padAngle: 0.6,
        valueField: 'value',
        categoryField: 'type',
        title: {
          visible: true,
          text: tt('Quota Distribution'),
          subtext: tt('No data available'),
        },
        legends: { visible: false },
        label: { visible: false },
        tooltip: {
          mark: {
            content: [],
          },
        },
      },
      totalQuotaDisplay: formatQuotaTotal(0),
      totalCountDisplay: formatInt(0),
    }
  }

  const { config } = getCurrencyDisplay()
  const quotaPerUnit = config.quotaPerUnit

  // Aggregate all metrics by time and model
  const timeModelMap = new Map<
    string,
    Map<string, { quota: number; count: number; tokens: number }>
  >()
  const modelTotalsMap = new Map<
    string,
    { quota: number; count: number; tokens: number }
  >()

  data.forEach((item) => {
    const timestamp = Number(item.created_at)
    const timeKey = formatChartTime(timestamp, timeGranularity)
    const model = getSeriesName(item)
    const quota = Number(item.quota) || 0
    const count = Number(item.count) || 0
    const tokens = Number(item.token_used) || 0

    // Aggregate by time and model
    if (!timeModelMap.has(timeKey)) {
      timeModelMap.set(timeKey, new Map())
    }
    const modelMap = timeModelMap.get(timeKey)!
    const existing = modelMap.get(model) || { quota: 0, count: 0, tokens: 0 }
    modelMap.set(model, {
      quota: existing.quota + quota,
      count: existing.count + count,
      tokens: existing.tokens + tokens,
    })

    // Calculate totals
    const totalExisting = modelTotalsMap.get(model) || {
      quota: 0,
      count: 0,
      tokens: 0,
    }
    modelTotalsMap.set(model, {
      quota: totalExisting.quota + quota,
      count: totalExisting.count + count,
      tokens: totalExisting.tokens + tokens,
    })
  })

  const allModels = Array.from(modelTotalsMap.keys())
  const sortedTimes = Array.from(timeModelMap.keys()).sort()
  const sortedModels = [...allModels].sort()
  const modelColorDomain = Array.from(new Set([...sortedModels, otherLabel]))
  const modelColorRange = getVChartDefaultColors(
    modelColorDomain.length,
    themeKey
  )
  const otherColor = modelColorRange[modelColorDomain.indexOf(otherLabel)]
  const otherTooltipColor =
    typeof otherColor === 'string' ? otherColor : '#FF8A00'
  const modelColor = {
    type: 'ordinal',
    domain: modelColorDomain,
    range: modelColorRange,
  }

  // Pad time points if too few (default 7 points)
  const MAX_TREND_POINTS = MAX_CHART_TREND_POINTS
  const fillTimePoints = (times: string[]) => {
    if (times.length >= MAX_TREND_POINTS) return times
    const lastTime = Math.max(
      ...data.map((item) => Number(item.created_at) || 0)
    )
    const intervalSec =
      timeGranularity === 'week'
        ? 604800
        : timeGranularity === 'day'
          ? 86400
          : 3600
    const padded = Array.from({ length: MAX_TREND_POINTS }, (_, i) =>
      formatChartTime(
        lastTime - (MAX_TREND_POINTS - 1 - i) * intervalSec,
        timeGranularity
      )
    )
    return padded
  }
  const chartTimes = fillTimePoints(sortedTimes)

  const totalTimes = Array.from(modelTotalsMap.values()).reduce(
    (sum, x) => sum + (Number(x.count) || 0),
    0
  )
  const totalQuotaRaw = Array.from(modelTotalsMap.values()).reduce(
    (sum, x) => sum + (Number(x.quota) || 0),
    0
  )

  // Pie chart (model call count proportion)
  const pieValues = Array.from(modelTotalsMap.entries())
    .map(([model, stats]) => ({
      type: model,
      value: Number(stats.count) || 0,
    }))
    .sort((a, b) => b.value - a.value)

  // Stacked bar: model quota distribution (quota -> USD)
  const lineValues: Array<{
    Time: string
    Model: string
    rawQuota: number
    Usage: number
    TimeSum: number
  }> = []

  chartTimes.forEach((time) => {
    let timeData = sortedModels.map((model) => {
      const stats = timeModelMap.get(time)?.get(model)
      const rawQuota = Number(stats?.quota) || 0
      const usd = rawQuota ? rawQuota / quotaPerUnit : 0
      // Match legacy frontend getQuotaWithUnit(..., 4)
      const usage = usd ? Number(usd.toFixed(4)) : 0
      return {
        Time: time,
        Model: model,
        rawQuota,
        Usage: usage,
        TimeSum: 0,
      }
    })

    const timeSum = timeData.reduce((sum, item) => sum + item.rawQuota, 0)
    timeData.sort((a, b) => b.rawQuota - a.rawQuota)
    timeData = timeData.map((item) => ({ ...item, TimeSum: timeSum }))
    lineValues.push(...timeData)
  })
  lineValues.sort((a, b) => a.Time.localeCompare(b.Time))

  // Area chart: top models by quota + "Other" bucket (too many series = unreadable)
  const MAX_AREA_MODELS = 15
  const rankedQuotaModels = Array.from(modelTotalsMap.entries())
    .map(([model, stats]) => ({
      Model: model,
      Quota: Number(stats.quota) || 0,
    }))
    .sort((a, b) => b.Quota - a.Quota)
  const topAreaModels = new Set(
    rankedQuotaModels.slice(0, MAX_AREA_MODELS).map((m) => m.Model)
  )

  const areaValues: typeof lineValues = []
  chartTimes.forEach((time) => {
    const buckets = new Map<string, { rawQuota: number; usage: number }>()
    const modelMap = timeModelMap.get(time)
    let timeSum = 0
    sortedModels.forEach((model) => {
      const stats = modelMap?.get(model)
      const rawQuota = Number(stats?.quota) || 0
      const usd = rawQuota ? rawQuota / quotaPerUnit : 0
      const usage = usd ? Number(usd.toFixed(4)) : 0
      timeSum += rawQuota
      const key = topAreaModels.has(model) ? model : otherLabel
      const prev = buckets.get(key) || { rawQuota: 0, usage: 0 }
      buckets.set(key, {
        rawQuota: prev.rawQuota + rawQuota,
        usage: Number((prev.usage + usage).toFixed(4)),
      })
    })
    for (const [model, vals] of buckets) {
      areaValues.push({
        Time: time,
        Model: model,
        rawQuota: vals.rawQuota,
        Usage: vals.usage,
        TimeSum: timeSum,
      })
    }
  })
  areaValues.sort((a, b) => a.Time.localeCompare(b.Time))

  // Line chart: model call trend (top models + "Other" bucket)
  const MAX_TREND_MODELS = 20
  const rankedTrendModels = Array.from(modelTotalsMap.entries())
    .map(([model, stats]) => ({
      Model: model,
      Count: Number(stats.count) || 0,
    }))
    .sort((a, b) => b.Count - a.Count)
  const topTrendModels = rankedTrendModels
    .slice(0, MAX_TREND_MODELS)
    .map((item) => item.Model)
  const otherTrendModels = rankedTrendModels
    .slice(MAX_TREND_MODELS)
    .map((item) => item.Model)

  const modelLineValues: Array<{
    Time: string
    Model: string
    Count: number
  }> = []
  chartTimes.forEach((time) => {
    const timeData = topTrendModels.map((model) => {
      const stats = timeModelMap.get(time)?.get(model)
      return {
        Time: time,
        Model: model,
        Count: Number(stats?.count) || 0,
      }
    })
    if (otherTrendModels.length > 0) {
      const otherCount = otherTrendModels.reduce((sum, model) => {
        const stats = timeModelMap.get(time)?.get(model)
        return sum + (Number(stats?.count) || 0)
      }, 0)
      timeData.push({
        Time: time,
        Model: otherLabel,
        Count: otherCount,
      })
    }
    modelLineValues.push(...timeData)
  })
  modelLineValues.sort((a, b) => a.Time.localeCompare(b.Time))

  // Rank bar: model call count ranking (top 20 + "Other" bucket)
  const MAX_RANK_MODELS = 20
  const allRankValues = Array.from(modelTotalsMap.entries())
    .map(([model, stats]) => ({
      Model: model,
      Count: Number(stats.count) || 0,
    }))
    .sort((a, b) => b.Count - a.Count)

  let rankValues: typeof allRankValues
  if (allRankValues.length > MAX_RANK_MODELS) {
    const topModels = allRankValues.slice(0, MAX_RANK_MODELS)
    const otherCount = allRankValues
      .slice(MAX_RANK_MODELS)
      .reduce((sum, item) => sum + item.Count, 0)
    rankValues = [...topModels, { Model: otherLabel, Count: otherCount }]
  } else {
    rankValues = allRankValues
  }

  return {
    spec_pie: {
      type: 'pie',
      data: [{ id: 'id0', values: pieValues }],
      outerRadius: 0.8,
      innerRadius: 0.5,
      padAngle: 0.6,
      valueField: 'value',
      categoryField: 'type',
      pie: {
        style:
          chartCornerRadius == null ? {} : { cornerRadius: chartCornerRadius },
        state: {
          hover: { outerRadius: 0.85, stroke: '#000', lineWidth: 1 },
          selected: { outerRadius: 0.85, stroke: '#000', lineWidth: 1 },
        },
      },
      title: {
        visible: true,
        text: tt('Call Count Distribution'),
      },
      legends: { visible: true, orient: 'left' },
      label: { visible: true },
      color: modelColor,
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.type,
              value: (datum: Record<string, unknown>) =>
                formatInt(Number(datum?.value) || 0),
            },
          ],
        },
      },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_line: {
      type: 'bar',
      data: [{ id: 'barData', values: lineValues }],
      xField: 'Time',
      yField: 'Usage',
      seriesField: 'Model',
      stack: true,
      legends: makeSeriesLegend(),
      color: modelColor,
      bar: {
        state: {
          hover: { stroke: '#000', lineWidth: 1 },
        },
      },
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                formatQuotaValue(Number(datum?.rawQuota) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                Number(datum?.rawQuota) || 0,
            },
          ],
          updateContent: makeTooltipDimensionUpdateContent(),
        },
      },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_area: {
      type: 'area',
      data: [{ id: 'areaData', values: areaValues }],
      xField: 'Time',
      yField: 'Usage',
      seriesField: 'Model',
      stack: false,
      legends: makeSeriesLegend(),
      color: modelColor,
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                formatQuotaValue(Number(datum?.rawQuota) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                Number(datum?.rawQuota) || 0,
            },
          ],
          updateContent: makeTooltipDimensionUpdateContent({
            collapseOverflow: false,
          }),
        },
      },
      area: {
        style: {
          fillOpacity: 0.08,
          curveType: 'monotone',
        },
      },
      line: {
        style: {
          lineWidth: 2,
          curveType: 'monotone',
        },
      },
      point: { visible: false },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_model_line: {
      type: 'area',
      data: [{ id: 'lineData', values: modelLineValues }],
      xField: 'Time',
      yField: 'Count',
      seriesField: 'Model',
      stack: false,
      legends: makeSeriesLegend(),
      color: modelColor,
      title: {
        visible: true,
        text: tt('Call Trend'),
      },
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                formatInt(Number(datum?.Count) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                Number(datum?.Count) || 0,
            },
          ],
          updateContent: (
            array: Array<{
              key: string
              value: string | number
            }>
          ) => {
            const modelItems = array.filter(
              (item) => !isOtherTooltipKey(item.key)
            )
            const otherItems = array.filter((item) =>
              isOtherTooltipKey(item.key)
            )
            modelItems.sort(
              (a, b) => (Number(b.value) || 0) - (Number(a.value) || 0)
            )
            array = [...modelItems, ...otherItems]

            let sum = 0
            for (let i = 0; i < array.length; i++) {
              const v = Number(array[i].value) || 0
              sum += v
              array[i].value = formatInt(v)
            }
            array.unshift({
              key: tt('Total:'),
              value: formatInt(sum),
            })
            return array
          },
        },
      },
      area: {
        style: {
          fillOpacity: 0.08,
          curveType: 'monotone',
        },
      },
      line: {
        style: {
          lineWidth: 2,
          curveType: 'monotone',
        },
      },
      point: { visible: false },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_rank_bar: {
      type: 'bar',
      data: [{ id: 'rankData', values: rankValues }],
      xField: 'Model',
      yField: 'Count',
      seriesField: 'Model',
      legends: makeSeriesLegend(),
      color: modelColor,
      title: {
        visible: true,
        text: tt('Call Count Ranking'),
      },
      bar: {
        state: {
          hover: { stroke: '#000', lineWidth: 1 },
        },
      },
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                formatInt(Number(datum?.Count) || 0),
            },
          ],
        },
      },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_quota_pie: (() => {
      const quotaPieValues = Array.from(modelTotalsMap.entries())
        .map(([model, stats]) => ({
          type: model,
          value: Number(stats.quota) || 0,
        }))
        .filter((item) => item.value > 0)
        .sort((a, b) => b.value - a.value)

      return {
        type: 'pie',
        data: [{ id: 'id0', values: quotaPieValues }],
        outerRadius: 0.8,
        innerRadius: 0.5,
        padAngle: 0.6,
        valueField: 'value',
        categoryField: 'type',
        pie: {
          style:
            chartCornerRadius == null
              ? {}
              : { cornerRadius: chartCornerRadius },
          state: {
            hover: { outerRadius: 0.85, stroke: '#000', lineWidth: 1 },
            selected: { outerRadius: 0.85, stroke: '#000', lineWidth: 1 },
          },
        },
        title: {
          visible: true,
          text: tt('Quota Distribution'),
        },
        legends: { visible: true, orient: 'left' },
        label: { visible: true },
        color: modelColor,
        tooltip: {
          mark: {
            content: [
              {
                key: (datum: Record<string, unknown>) => datum?.type,
                value: (datum: Record<string, unknown>) =>
                  formatQuotaValue(Number(datum?.value) || 0),
              },
            ],
          },
        },
        background: { fill: 'transparent' },
        animation: true,
      }
    })(),
    totalQuotaDisplay: formatQuotaTotal(totalQuotaRaw),
    totalCountDisplay: formatInt(totalTimes),
  }
}

// ============================================================================
// Cache hit rate（独立图表卡片）
// ============================================================================

export interface CacheHitRatePoint {
  Time: string
  Model: string
  Rate: number // 0-100，保留一位小数
  CacheTokens: number
  PromptTokens: number
}

/**
 * 按 时间 × 系列 聚合缓存命中率：命中率 = sum(cache_tokens) / sum(prompt_tokens)。
 * 口径见 QuotaDataItem 注释：prompt_tokens 为后端归一化分母
 * （OpenAI 语义 = 原始 prompt；Claude 语义 = input + cache_read）。
 * prompt 累计为 0 的时间桶不产出数据点（与 0% 命中率区分）；
 * 不做 fillTimePoints 补点，避免为无请求的时段捏造平线。
 */
export function buildCacheHitRateData(
  data: QuotaDataItem[],
  timeGranularity: TimeGranularity = 'day',
  getSeriesName: SeriesNameGetter = defaultSeriesNameGetter
): CacheHitRatePoint[] {
  const buckets = new Map<
    string,
    Map<string, { cache: number; prompt: number }>
  >()

  data.forEach((item) => {
    const timeKey = formatChartTime(Number(item.created_at), timeGranularity)
    const series = getSeriesName(item)
    const cache = Number(item.cache_tokens) || 0
    const prompt = Number(item.prompt_tokens) || 0

    if (!buckets.has(timeKey)) {
      buckets.set(timeKey, new Map())
    }
    const seriesMap = buckets.get(timeKey)!
    const existing = seriesMap.get(series) || { cache: 0, prompt: 0 }
    seriesMap.set(series, {
      cache: existing.cache + cache,
      prompt: existing.prompt + prompt,
    })
  })

  const points: CacheHitRatePoint[] = []
  for (const [time, seriesMap] of buckets) {
    for (const [series, stats] of seriesMap) {
      if (stats.prompt <= 0) continue
      points.push({
        Time: time,
        Model: series,
        Rate: Number(((stats.cache / stats.prompt) * 100).toFixed(1)),
        CacheTokens: stats.cache,
        PromptTokens: stats.prompt,
      })
    }
  }
  points.sort(
    (a, b) => a.Time.localeCompare(b.Time) || a.Model.localeCompare(b.Model)
  )
  return points
}

/**
 * 缓存命中率折线图 spec：每个模型/渠道一条线，Y 轴 0–100%。
 * 图例遵循多序列图约定（见 processChartData 注释）：makeSeriesLegend / selectMode: 'multiple'。
 */
export function buildCacheHitRateSpec(
  data: QuotaDataItem[],
  timeGranularity: TimeGranularity = 'day',
  t?: TFunction,
  themeKey?: string,
  getSeriesName: SeriesNameGetter = defaultSeriesNameGetter
): Record<string, unknown> {
  const tt: TFunction = (key) => (t ? t(key) : key)
  const points = buildCacheHitRateData(data, timeGranularity, getSeriesName)
  const seriesDomain = Array.from(new Set(points.map((p) => p.Model)))
  const formatRate = (raw: number) => `${Number(raw || 0).toFixed(1)}%`

  return {
    type: 'line',
    data: [{ id: 'cacheHitRateData', values: points }],
    xField: 'Time',
    yField: 'Rate',
    seriesField: 'Model',
    legends: makeSeriesLegend(),
    color: {
      type: 'ordinal',
      domain: seriesDomain,
      range: getVChartDefaultColors(Math.max(seriesDomain.length, 1), themeKey),
    },
    title: {
      visible: true,
      text: tt('Cache Hit Rate'),
    },
    axes: [
      {
        orient: 'left',
        min: 0,
        max: 100,
        label: {
          // VChart 轴标签的 formatter 只接受字符串模板，传回调函数会被送进
          // 模板引擎（FormatterPlugin）执行 string.replace 而崩溃，
          // 回调格式化必须用 formatMethod（首个参数为刻度原始数值）
          formatMethod: (value: number | string) =>
            `${Math.round(Number(value) * 10) / 10}%`,
        },
      },
    ],
    tooltip: {
      mark: {
        content: [
          {
            key: (datum: Record<string, unknown>) => datum?.Model,
            value: (datum: Record<string, unknown>) =>
              formatRate(Number(datum?.Rate) || 0),
          },
        ],
      },
    },
    line: {
      style: {
        lineWidth: 2,
        curveType: 'monotone',
      },
    },
    point: { visible: false },
    background: { fill: 'transparent' },
    animation: true,
  }
}

const USER_COLOR_FALLBACKS = [
  '#5B8FF9',
  '#5AD8A6',
  '#F6BD16',
  '#E8684A',
  '#6DC8EC',
  '#9270CA',
  '#FF9D4D',
  '#269A99',
  '#FF99C3',
  '#5D7092',
]

/**
 * 处理 /dashboard/users 页面的用户维度图表数据。
 *
 * 图例（legends）交互约定与 /dashboard/models 保持一致：
 * `spec_user_trend`（用户消费趋势）使用合法值 `selectMode: 'multiple'`，
 * 默认显示全部系列，点击图例只切换被点击项的显示 / 隐藏、不影响其他项，
 * 因此能叠加查看多个系列，避免 `'single'`（及非法值 `'multi'`）那种
 * "点一个把上一个取消掉" 的单选隔离体验。
 */
export function processUserChartData(
  data: QuotaDataItem[],
  timeGranularity: TimeGranularity = 'day',
  t?: TFunction,
  limit = 10,
  themeKey?: string
): ProcessedUserChartData {
  const tt: TFunction = t ?? ((x) => x)
  const { config } = getCurrencyDisplay()
  const quotaPerUnit = config.quotaPerUnit
  const themeUserColors = getThemeChartColors(themeKey)
  const userColorRange =
    themeUserColors.length > 0
      ? Array.from(
          { length: Math.max(limit, themeUserColors.length) },
          (_, index) => themeUserColors[index % themeUserColors.length]
        )
      : USER_COLOR_FALLBACKS

  const formatVal = (raw: number) => renderQuotaCompat(raw, 2)

  const emptyResult: ProcessedUserChartData = {
    spec_user_rank: {
      type: 'bar',
      data: [{ id: 'userRankData', values: [] }],
      xField: 'rawQuota',
      yField: 'User',
      seriesField: 'User',
      direction: 'horizontal',
      title: {
        visible: true,
        text: tt('User Consumption Ranking'),
        subtext: tt('No data available'),
      },
      legends: { visible: false },
      color: { type: 'ordinal', range: userColorRange },
      background: { fill: 'transparent' },
    },
    spec_user_trend: {
      type: 'area',
      data: [{ id: 'userTrendData', values: [] }],
      xField: 'Time',
      yField: 'rawQuota',
      seriesField: 'User',
      title: {
        visible: true,
        text: tt('User Consumption Trend'),
        subtext: tt('No data available'),
      },
      legends: makeSeriesLegend(),
      color: { type: 'ordinal', range: userColorRange },
      point: { visible: false },
      background: { fill: 'transparent' },
    },
    spec_user_model_quota_rank: {
      type: 'bar',
      data: [{ id: 'userModelQuotaData', values: [] }],
      xField: 'Quota',
      yField: 'User',
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: {
        visible: true,
        text: tt('User Model Consumption Ranking'),
        subtext: tt('No data available'),
      },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      background: { fill: 'transparent' },
    },
    spec_user_model_count_rank: {
      type: 'bar',
      data: [{ id: 'userModelCountData', values: [] }],
      xField: 'Count',
      yField: 'User',
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: {
        visible: true,
        text: tt('User Model Call Count Ranking'),
        subtext: tt('No data available'),
      },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      background: { fill: 'transparent' },
    },
  }

  if (!data || data.length === 0) return emptyResult

  const userQuotaTotal = new Map<string, number>()
  data.forEach((item) => {
    const username = item.username || 'unknown'
    const prev = userQuotaTotal.get(username) || 0
    userQuotaTotal.set(username, prev + (Number(item.quota) || 0))
  })

  const sorted = Array.from(userQuotaTotal.entries()).sort(
    (a, b) => b[1] - a[1]
  )
  const topUsers = sorted.slice(0, limit).map(([u]) => u)
  const topUserSet = new Set(topUsers)
  const totalQuota = sorted.slice(0, limit).reduce((s, [, q]) => s + q, 0)

  const rankValues = sorted.slice(0, limit).map(([username, quota]) => ({
    User: username,
    rawQuota: quota,
    Usage: Number((quota / quotaPerUnit).toFixed(4)),
  }))

  const userColorMap = topUsers.reduce<Record<string, string>>(
    (acc, user, i) => {
      acc[user] = userColorRange[i % userColorRange.length]
      return acc
    },
    {}
  )

  const timeUserMap = new Map<string, Map<string, number>>()
  const allTimePoints = new Set<string>()

  data.forEach((item) => {
    const ts = Number(item.created_at)
    const timeKey = formatChartTime(ts, timeGranularity)
    allTimePoints.add(timeKey)
    const user = item.username || 'unknown'
    if (!topUserSet.has(user)) return
    if (!timeUserMap.has(timeKey)) timeUserMap.set(timeKey, new Map())
    const map = timeUserMap.get(timeKey)!
    map.set(user, (map.get(user) || 0) + (Number(item.quota) || 0))
  })

  const sortedTimePoints = Array.from(allTimePoints).sort()
  const trendValues: Array<{
    Time: string
    User: string
    rawQuota: number
    Usage: number
  }> = []

  sortedTimePoints.forEach((time) => {
    topUsers.forEach((user) => {
      const q = timeUserMap.get(time)?.get(user) || 0
      trendValues.push({
        Time: time,
        User: user,
        rawQuota: q,
        Usage: Number((q / quotaPerUnit).toFixed(4)),
      })
    })
  })

  return {
    spec_user_rank: {
      type: 'bar',
      data: [{ id: 'userRankData', values: rankValues }],
      xField: 'rawQuota',
      yField: 'User',
      seriesField: 'User',
      direction: 'horizontal',
      title: {
        visible: true,
        text: tt('User Consumption Ranking'),
        subtext: `${tt('Total:')} ${formatVal(totalQuota)}`,
      },
      legends: { visible: false },
      bar: {
        state: { hover: { stroke: '#000', lineWidth: 1 } },
      },
      label: {
        visible: true,
        position: 'outside',
        formatMethod: (value: number) => formatVal(value),
        style: { fontSize: 11 },
      },
      axes: [
        { orient: 'left', type: 'band' },
        { orient: 'bottom', type: 'linear', visible: false },
      ],
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.User,
              value: (datum: Record<string, unknown>) =>
                formatVal(Number(datum?.rawQuota) || 0),
            },
          ],
          updateContent: (
            array: Array<{
              key: string
              value: string | number
              datum?: Record<string, unknown>
            }>
          ) => {
            for (let i = 0; i < array.length; i++) {
              const rawQuota = array[i].datum?.rawQuota
              const value =
                rawQuota === undefined ? array[i].value : Number(rawQuota)
              array[i].value = formatVal(Number(value) || 0)
            }
            return array
          },
        },
      },
      color: { specified: userColorMap },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_user_trend: {
      type: 'area',
      data: [{ id: 'userTrendData', values: trendValues }],
      xField: 'Time',
      yField: 'rawQuota',
      seriesField: 'User',
      stack: false,
      title: {
        visible: true,
        text: tt('User Consumption Trend'),
        subtext: `${tt('Total:')} ${formatVal(totalQuota)}`,
      },
      legends: makeSeriesLegend(),
      axes: [
        { orient: 'bottom', type: 'band' },
        {
          orient: 'left',
          type: 'linear',
          label: {
            formatMethod: (value: number) => formatVal(value),
          },
        },
      ],
      tooltip: {
        mark: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.User,
              value: (datum: Record<string, unknown>) =>
                formatVal(Number(datum?.rawQuota) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.User,
              value: (datum: Record<string, unknown>) =>
                Number(datum?.rawQuota) || 0,
            },
          ],
          updateContent: (
            array: Array<{
              key: string
              value: string | number
            }>
          ) => {
            array.sort(
              (a, b) => (Number(b.value) || 0) - (Number(a.value) || 0)
            )
            let sum = 0
            for (let i = 0; i < array.length; i++) {
              const v = Number(array[i].value) || 0
              sum += v
              array[i].value = formatVal(v)
            }
            array.unshift({
              key: tt('Total:'),
              value: formatVal(sum),
            })
            return array
          },
        },
      },
      area: {
        style: {
          fillOpacity: 0.15,
          curveType: 'monotone',
        },
      },
      line: {
        style: {
          lineWidth: 2,
          curveType: 'monotone',
        },
      },
      point: { visible: false },
      color: { specified: userColorMap },
      background: { fill: 'transparent' },
      animation: true,
    },
    spec_user_model_quota_rank: {
      type: 'bar',
      data: [{ id: 'userModelQuotaData', values: [] }],
      xField: 'Quota',
      yField: 'User',
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: {
        visible: true,
        text: tt('User Model Consumption Ranking'),
        subtext: tt('Requires user-model data'),
      },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      background: { fill: 'transparent' },
    },
    spec_user_model_count_rank: {
      type: 'bar',
      data: [{ id: 'userModelCountData', values: [] }],
      xField: 'Count',
      yField: 'User',
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: {
        visible: true,
        text: tt('User Model Call Count Ranking'),
        subtext: tt('Requires user-model data'),
      },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      background: { fill: 'transparent' },
    },
  }
}

/**
 * 「分类 × 模型」堆叠排行图构建器：Y 轴为分类（用户/渠道），系列为模型。
 * 用户看板（用户模型消耗/调用次数排行）与渠道看板（渠道模型消耗/调用次数排行）共用，
 * 仅分类取值器、datum 字段名与标题文案不同。
 */
interface CategoryModelRankOptions {
  // 从数据行取分类名（用户名 / 渠道名）
  getCategory: (item: QuotaDataItem) => string
  // datum 中分类字段名（同时作为 yField）
  categoryField: string
  quotaTitleKey: string
  countTitleKey: string
  quotaDataId: string
  countDataId: string
}

function buildCategoryModelRankSpecs(
  data: QuotaDataItem[],
  t: TFunction | undefined,
  limit: number,
  themeKey: string | undefined,
  options: CategoryModelRankOptions
) {
  const tt: TFunction = t ?? ((x) => x)
  const themeModelColors = getThemeChartColors(themeKey)
  const modelColorRange =
    themeModelColors.length > 0 ? themeModelColors : USER_COLOR_FALLBACKS

  const formatQuotaVal = (raw: number) => renderQuotaCompat(raw, 4)
  const formatInt = (value: number) =>
    Intl.NumberFormat(undefined, { maximumFractionDigits: 0 }).format(value)

  const categoryField = options.categoryField

  const emptyResult = {
    quotaSpec: {
      type: 'bar',
      data: [{ id: options.quotaDataId, values: [] }],
      xField: 'Quota',
      yField: categoryField,
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: {
        visible: true,
        text: tt(options.quotaTitleKey),
        subtext: tt('No data available'),
      },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      background: { fill: 'transparent' },
    },
    countSpec: {
      type: 'bar',
      data: [{ id: options.countDataId, values: [] }],
      xField: 'Count',
      yField: categoryField,
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: {
        visible: true,
        text: tt(options.countTitleKey),
        subtext: tt('No data available'),
      },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      background: { fill: 'transparent' },
    },
    quotaRows: [] as Array<Record<string, string | number>>,
    countRows: [] as Array<Record<string, string | number>>,
  }

  if (!data || data.length === 0) return emptyResult

  const categoryQuotaMap = new Map<string, number>()
  data.forEach((item) => {
    const category = options.getCategory(item)
    categoryQuotaMap.set(
      category,
      (categoryQuotaMap.get(category) || 0) + (Number(item.quota) || 0)
    )
  })

  const topCategories = Array.from(categoryQuotaMap.entries())
    .sort((a, b) => b[1] - a[1])
    .slice(0, limit)
    .map(([c]) => c)
  const topCategorySet = new Set(topCategories)

  const allModels = new Set<string>()
  data.forEach((item) => {
    if (topCategorySet.has(options.getCategory(item))) {
      allModels.add(item.model_name || 'Unknown')
    }
  })
  const modelList = Array.from(allModels).sort()
  const modelColorMap = modelList.reduce<Record<string, string>>(
    (acc, model, i) => {
      acc[model] = modelColorRange[i % modelColorRange.length]
      return acc
    },
    {}
  )

  const quotaRows: Array<Record<string, string | number>> = []
  const countRows: Array<Record<string, string | number>> = []

  topCategories.forEach((category) => {
    const modelData = new Map<string, { quota: number; count: number }>()
    data.forEach((item) => {
      if (options.getCategory(item) !== category) return
      const model = item.model_name || 'Unknown'
      const prev = modelData.get(model) || { quota: 0, count: 0 }
      modelData.set(model, {
        quota: prev.quota + (Number(item.quota) || 0),
        count: prev.count + (Number(item.count) || 0),
      })
    })
    modelList.forEach((model) => {
      const d = modelData.get(model)
      quotaRows.push({
        [categoryField]: category,
        Model: model,
        Quota: d?.quota || 0,
      })
      countRows.push({
        [categoryField]: category,
        Model: model,
        Count: d?.count || 0,
      })
    })
  })

  return {
    quotaSpec: {
      type: 'bar',
      data: [{ id: options.quotaDataId, values: quotaRows }],
      xField: 'Quota',
      yField: categoryField,
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: { visible: true, text: tt(options.quotaTitleKey) },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      color: { specified: modelColorMap },
      axes: [
        { orient: 'left', type: 'band' },
        {
          orient: 'bottom',
          type: 'linear',
          label: { formatMethod: (value: number) => formatQuotaVal(value) },
        },
      ],
      bar: { state: { hover: { stroke: '#000', lineWidth: 1 } } },
      tooltip: {
        mark: {
          title: {
            value: (datum: Record<string, unknown>) => datum?.Model,
          },
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.[categoryField],
              value: (datum: Record<string, unknown>) =>
                formatQuotaVal(Number(datum?.Quota) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                Number(datum?.Quota) || 0,
            },
          ],
          updateContent: (
            array: Array<{
              key: string
              value: string | number
            }>
          ) => {
            array.sort(
              (a, b) => (Number(b.value) || 0) - (Number(a.value) || 0)
            )
            let sum = 0
            for (let i = 0; i < array.length; i++) {
              const v = Number(array[i].value) || 0
              sum += v
              array[i].value = formatQuotaVal(v)
            }
            array.unshift({
              key: tt('Total:'),
              value: formatQuotaVal(sum),
            })
            return array
          },
        },
      },
      background: { fill: 'transparent' },
      animation: true,
    },
    countSpec: {
      type: 'bar',
      data: [{ id: options.countDataId, values: countRows }],
      xField: 'Count',
      yField: categoryField,
      seriesField: 'Model',
      direction: 'horizontal',
      stack: true,
      title: { visible: true, text: tt(options.countTitleKey) },
      legends: makeSeriesLegend('top'),
      label: { visible: false },
      color: { specified: modelColorMap },
      axes: [
        { orient: 'left', type: 'band' },
        {
          orient: 'bottom',
          type: 'linear',
          label: { formatMethod: (value: number) => formatInt(value) },
        },
      ],
      bar: { state: { hover: { stroke: '#000', lineWidth: 1 } } },
      tooltip: {
        mark: {
          title: {
            value: (datum: Record<string, unknown>) => datum?.Model,
          },
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.[categoryField],
              value: (datum: Record<string, unknown>) =>
                formatInt(Number(datum?.Count) || 0),
            },
          ],
        },
        dimension: {
          content: [
            {
              key: (datum: Record<string, unknown>) => datum?.Model,
              value: (datum: Record<string, unknown>) =>
                Number(datum?.Count) || 0,
            },
          ],
          updateContent: (
            array: Array<{
              key: string
              value: string | number
            }>
          ) => {
            array.sort(
              (a, b) => (Number(b.value) || 0) - (Number(a.value) || 0)
            )
            let sum = 0
            for (let i = 0; i < array.length; i++) {
              const v = Number(array[i].value) || 0
              sum += v
              array[i].value = formatInt(v)
            }
            array.unshift({
              key: tt('Total:'),
              value: formatInt(sum),
            })
            return array
          },
        },
      },
      background: { fill: 'transparent' },
      animation: true,
    },
    quotaRows,
    countRows,
  }
}

export function processUserModelChartData(
  userModelData: QuotaDataItem[],
  t?: TFunction,
  limit = 10,
  themeKey?: string
): Pick<
  ProcessedUserChartData,
  'spec_user_model_quota_rank' | 'spec_user_model_count_rank'
> {
  const { quotaSpec, countSpec } = buildCategoryModelRankSpecs(
    userModelData,
    t,
    limit,
    themeKey,
    {
      getCategory: (item) => item.username || 'unknown',
      categoryField: 'User',
      quotaTitleKey: 'User Model Consumption Ranking',
      countTitleKey: 'User Model Call Count Ranking',
      quotaDataId: 'userModelQuotaData',
      countDataId: 'userModelCountData',
    }
  )
  return {
    spec_user_model_quota_rank: quotaSpec,
    spec_user_model_count_rank: countSpec,
  }
}

/**
 * 渠道模型排行（渠道调用分析看板）：Y 轴 Top N 渠道、系列为模型，
 * 与用户看板的用户模型排行对称，仅分类维度换为渠道。
 */
export function processChannelModelChartData(
  channelModelData: QuotaDataItem[],
  t?: TFunction,
  limit = 10,
  themeKey?: string
): Pick<
  ProcessedChannelModelChartData,
  'spec_channel_model_quota_rank' | 'spec_channel_model_count_rank'
> {
  const { quotaSpec, countSpec } = buildCategoryModelRankSpecs(
    channelModelData,
    t,
    limit,
    themeKey,
    {
      getCategory: getChannelSeriesName,
      categoryField: 'Channel',
      quotaTitleKey: 'Channel Model Consumption Ranking',
      countTitleKey: 'Channel Model Call Count Ranking',
      quotaDataId: 'channelModelQuotaData',
      countDataId: 'channelModelCountData',
    }
  )
  return {
    spec_channel_model_quota_rank: quotaSpec,
    spec_channel_model_count_rank: countSpec,
  }
}
