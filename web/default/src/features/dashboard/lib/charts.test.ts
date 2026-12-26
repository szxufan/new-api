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
import { describe, it, expect, vi } from 'vitest'
import type {
  QuotaDataItem,
  ChannelQuotaDataItem,
} from '@/features/dashboard/types'
import {
  processChartData,
  processUserChartData,
  processUserModelChartData,
  processChannelModelChartData,
  getChannelSeriesName,
  buildCacheHitRateData,
  buildCacheHitRateSpec,
} from './charts'
import { SERIES_LEGEND_ID } from './legend-selection'

vi.mock('@visactor/vchart/esm/theme/color-scheme/builtin/default', () => ({
  dataScheme: [
    { maxDomainLength: 3, scheme: ['#5B8FF9', '#5AD8A6', '#F6BD16'] },
    {
      maxDomainLength: 10,
      scheme: [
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
      ],
    },
  ],
}))

vi.mock('@/lib/currency', () => ({
  getCurrencyDisplay: () => ({
    config: { quotaPerUnit: 1000 },
    meta: { kind: 'currency', symbol: '$', exchangeRate: 1 },
  }),
}))

const mockT = ((key: string) => key) as never

describe('processChartData - spec_quota_pie', () => {
  it('should use quota (not count) for spec_quota_pie values', () => {
    const data: QuotaDataItem[] = [
      { created_at: 1700000000, model_name: 'gpt-4', quota: 500000, count: 10 },
      { created_at: 1700000000, model_name: 'claude', quota: 300000, count: 5 },
    ]

    const result = processChartData(data, 'day', mockT, 'default')
    const values = result.spec_quota_pie.data[0].values

    expect(values).toHaveLength(2)
    expect(values[0]).toEqual({ type: 'gpt-4', value: 500000 })
    expect(values[1]).toEqual({ type: 'claude', value: 300000 })
  })

  it('should sort spec_quota_pie values descending by quota', () => {
    const data: QuotaDataItem[] = [
      { created_at: 1700000000, model_name: 'low', quota: 100, count: 50 },
      { created_at: 1700000000, model_name: 'high', quota: 900, count: 1 },
      { created_at: 1700000000, model_name: 'mid', quota: 500, count: 20 },
    ]

    const result = processChartData(data, 'day', mockT, 'default')
    const values = result.spec_quota_pie.data[0].values

    expect(values[0].type).toBe('high')
    expect(values[0].value).toBe(900)
    expect(values[1].type).toBe('mid')
    expect(values[2].type).toBe('low')
  })

  it('should return valid empty spec for spec_quota_pie when data is empty', () => {
    const result = processChartData([], 'day', mockT, 'default')

    expect(result.spec_quota_pie).toBeDefined()
    expect(result.spec_quota_pie.type).toBe('pie')
    expect(result.spec_quota_pie.data[0].values).toEqual([])
    expect(result.spec_quota_pie.valueField).toBe('value')
    expect(result.spec_quota_pie.categoryField).toBe('type')
  })

  it('should return valid empty spec for spec_quota_pie when data is null', () => {
    const result = processChartData(
      null as unknown as QuotaDataItem[],
      'day',
      mockT,
      'default'
    )

    expect(result.spec_quota_pie).toBeDefined()
    expect(result.spec_quota_pie.data[0].values).toEqual([])
  })

  it('should filter out zero-quota models from spec_quota_pie', () => {
    const data: QuotaDataItem[] = [
      { created_at: 1700000000, model_name: 'gpt-4', quota: 500000, count: 10 },
      { created_at: 1700000000, model_name: 'zero', quota: 0, count: 5 },
    ]

    const result = processChartData(data, 'day', mockT, 'default')
    const values = result.spec_quota_pie.data[0].values

    expect(values).toHaveLength(1)
    expect(values[0]).toEqual({ type: 'gpt-4', value: 500000 })
  })
})

// VChart / vrender 的离散图例只识别 'multiple'（多选）与 'single'（单选隔离）。
// 'multi' 是非法值，会被静默当成 'single'，这正是历史 bug 的成因，这里显式防回归。
const VALID_LEGEND_SELECT_MODES = ['multiple', 'single']

describe('processChartData - model legend isolate-then-multi', () => {
  // /dashboard/models 折线/柱状图的图例被接管：filter:false + selectMode:'multiple' + 固定 id，
  // 组件层据此实现「首次点击隔离、后续点击叠加」。
  const legendSeriesSpecKeys = [
    'spec_line',
    'spec_area',
    'spec_model_line',
    'spec_rank_bar',
  ] as const

  const sampleData: QuotaDataItem[] = [
    { created_at: 1700000000, model_name: 'gpt-4', quota: 500000, count: 10 },
    { created_at: 1700000000, model_name: 'claude', quota: 300000, count: 5 },
  ]

  const expectedLegend = expect.objectContaining({
    id: SERIES_LEGEND_ID,
    visible: true,
    filter: false,
    selectMode: 'multiple',
  })

  it('should configure taken-over legends for all model series charts', () => {
    const result = processChartData(sampleData, 'day', mockT, 'default')

    legendSeriesSpecKeys.forEach((key) => {
      expect(result[key].legends).toEqual(expectedLegend)
    })
  })

  it('should keep taken-over legend config when data is empty', () => {
    const result = processChartData([], 'day', mockT, 'default')

    legendSeriesSpecKeys.forEach((key) => {
      expect(result[key].legends).toEqual(expectedLegend)
    })
  })

  it('should never use the invalid selectMode value "multi"', () => {
    const result = processChartData(sampleData, 'day', mockT, 'default')

    legendSeriesSpecKeys.forEach((key) => {
      const { selectMode } = result[key].legends
      if (selectMode !== undefined) {
        expect(VALID_LEGEND_SELECT_MODES).toContain(selectMode)
      }
    })
  })

  it('should leave pie chart legends on the VChart default (multiple) mode', () => {
    const result = processChartData(sampleData, 'day', mockT, 'default')

    expect(result.spec_pie.legends.selectMode).toBeUndefined()
    expect(result.spec_quota_pie.legends.selectMode).toBeUndefined()
  })
})

describe('processUserChartData - user chart legend multi-select', () => {
  // /dashboard/users 页面：用户消费趋势图（系列 = 用户）与用户模型排行图
  // （系列 = 模型）都希望通过图例叠加显示多个系列，而不是「点一个取消上一个」。
  const userData: QuotaDataItem[] = [
    {
      created_at: 1700000000,
      username: 'alice',
      model_name: 'gpt-4',
      quota: 500000,
      count: 10,
    },
    {
      created_at: 1700000000,
      username: 'bob',
      model_name: 'gpt-4',
      quota: 300000,
      count: 5,
    },
  ]

  it('should configure taken-over legend for spec_user_trend', () => {
    const result = processUserChartData(userData, 'day', mockT, 10, 'default')

    expect(result.spec_user_trend.legends).toEqual(
      expect.objectContaining({
        id: SERIES_LEGEND_ID,
        visible: true,
        filter: false,
        selectMode: 'multiple',
      })
    )
  })

  it('should keep taken-over legend config for spec_user_trend when data is empty', () => {
    const result = processUserChartData([], 'day', mockT, 10, 'default')

    expect(result.spec_user_trend.legends).toEqual(
      expect.objectContaining({
        id: SERIES_LEGEND_ID,
        visible: true,
        filter: false,
        selectMode: 'multiple',
      })
    )
  })

  it('should not use the invalid "multi" value for spec_user_trend', () => {
    const result = processUserChartData(userData, 'day', mockT, 10, 'default')

    expect(VALID_LEGEND_SELECT_MODES).toContain(
      result.spec_user_trend.legends.selectMode
    )
  })
})

describe('processUserModelChartData', () => {
  const normalData: QuotaDataItem[] = [
    {
      username: 'alice',
      model_name: 'gpt-4',
      quota: 500000,
      count: 10,
      created_at: 0,
    },
    {
      username: 'alice',
      model_name: 'claude',
      quota: 300000,
      count: 5,
      created_at: 0,
    },
    {
      username: 'bob',
      model_name: 'gpt-4',
      quota: 200000,
      count: 8,
      created_at: 0,
    },
    {
      username: 'bob',
      model_name: 'claude',
      quota: 100000,
      count: 3,
      created_at: 0,
    },
    {
      username: 'charlie',
      model_name: 'gpt-4',
      quota: 50000,
      count: 2,
      created_at: 0,
    },
  ]

  it('should return spec with xField Quota for quota rank chart', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')

    expect(result.spec_user_model_quota_rank).toBeDefined()
    expect(result.spec_user_model_quota_rank.type).toBe('bar')
    expect(result.spec_user_model_quota_rank.xField).toBe('Quota')
  })

  it('should return spec with xField Count for count rank chart', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')

    expect(result.spec_user_model_count_rank).toBeDefined()
    expect(result.spec_user_model_count_rank.type).toBe('bar')
    expect(result.spec_user_model_count_rank.xField).toBe('Count')
  })

  it('should sort data by user total quota descending', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')
    const quotaData = result.spec_user_model_quota_rank.data[0].values

    const userOrder = quotaData.map((d: { User: string }) => d.User)
    const firstAlice = userOrder.indexOf('alice')
    const firstBob = userOrder.indexOf('bob')
    const firstCharlie = userOrder.indexOf('charlie')

    expect(firstAlice).toBeLessThan(firstBob)
    expect(firstBob).toBeLessThan(firstCharlie)
  })

  it('should respect Top N user limit', () => {
    const result = processUserModelChartData(normalData, mockT, 2, 'default')
    const quotaData = result.spec_user_model_quota_rank.data[0].values
    const users = new Set(quotaData.map((d: { User: string }) => d.User))

    expect(users.size).toBe(2)
    expect(users.has('alice')).toBe(true)
    expect(users.has('bob')).toBe(true)
    expect(users.has('charlie')).toBe(false)
  })

  it('should also limit count rank to Top N users', () => {
    const result = processUserModelChartData(normalData, mockT, 2, 'default')
    const countData = result.spec_user_model_count_rank.data[0].values
    const users = new Set(countData.map((d: { User: string }) => d.User))

    expect(users.size).toBe(2)
    expect(users.has('alice')).toBe(true)
    expect(users.has('bob')).toBe(true)
  })

  it('should return valid empty specs when data is empty', () => {
    const result = processUserModelChartData([], mockT, 10, 'default')

    expect(result.spec_user_model_quota_rank).toBeDefined()
    expect(result.spec_user_model_quota_rank.type).toBe('bar')
    expect(result.spec_user_model_quota_rank.data[0].values).toEqual([])
    expect(result.spec_user_model_quota_rank.xField).toBe('Quota')
    expect(result.spec_user_model_quota_rank.yField).toBe('User')
    expect(result.spec_user_model_quota_rank.direction).toBe('horizontal')

    expect(result.spec_user_model_count_rank).toBeDefined()
    expect(result.spec_user_model_count_rank.type).toBe('bar')
    expect(result.spec_user_model_count_rank.data[0].values).toEqual([])
    expect(result.spec_user_model_count_rank.xField).toBe('Count')
    expect(result.spec_user_model_count_rank.yField).toBe('User')
    expect(result.spec_user_model_count_rank.direction).toBe('horizontal')
  })

  it('should return valid empty specs when data is null', () => {
    const result = processUserModelChartData(
      null as unknown as QuotaDataItem[],
      mockT,
      10,
      'default'
    )

    expect(result.spec_user_model_quota_rank).toBeDefined()
    expect(result.spec_user_model_count_rank).toBeDefined()
    expect(result.spec_user_model_quota_rank.data[0].values).toEqual([])
    expect(result.spec_user_model_count_rank.data[0].values).toEqual([])
  })

  it('should have correct quota values in quota rank chart', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')
    const quotaData = result.spec_user_model_quota_rank.data[0].values

    const aliceGpt4 = quotaData.find(
      (d: { User: string; Model: string }) =>
        d.User === 'alice' && d.Model === 'gpt-4'
    )
    expect(aliceGpt4).toBeDefined()
    expect(aliceGpt4.Quota).toBe(500000)
  })

  it('should have correct count values in count rank chart', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')
    const countData = result.spec_user_model_count_rank.data[0].values

    const aliceGpt4 = countData.find(
      (d: { User: string; Model: string }) =>
        d.User === 'alice' && d.Model === 'gpt-4'
    )
    expect(aliceGpt4).toBeDefined()
    expect(aliceGpt4.Count).toBe(10)
  })

  it('should set horizontal direction for rank charts', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')

    expect(result.spec_user_model_quota_rank.direction).toBe('horizontal')
    expect(result.spec_user_model_count_rank.direction).toBe('horizontal')
  })

  it('should handle single user single model data', () => {
    const singleData: QuotaDataItem[] = [
      {
        username: 'solo',
        model_name: 'gpt-4',
        quota: 1000,
        count: 1,
        created_at: 0,
      },
    ]

    const result = processUserModelChartData(singleData, mockT, 10, 'default')

    const quotaData = result.spec_user_model_quota_rank.data[0].values
    expect(quotaData).toHaveLength(1)
    expect(quotaData[0]).toEqual({
      User: 'solo',
      Model: 'gpt-4',
      Quota: 1000,
    })

    const countData = result.spec_user_model_count_rank.data[0].values
    expect(countData).toHaveLength(1)
    expect(countData[0]).toEqual({
      User: 'solo',
      Model: 'gpt-4',
      Count: 1,
    })
  })

  it('should pad zero for missing (user, model) combinations to enable stacking', () => {
    const data: QuotaDataItem[] = [
      {
        username: 'alice',
        model_name: 'gpt-4',
        quota: 500000,
        count: 10,
        created_at: 0,
      },
      {
        username: 'alice',
        model_name: 'claude',
        quota: 300000,
        count: 5,
        created_at: 0,
      },
      {
        username: 'bob',
        model_name: 'gpt-4',
        quota: 200000,
        count: 8,
        created_at: 0,
      },
    ]

    const result = processUserModelChartData(data, mockT, 10, 'default')
    const quotaData = result.spec_user_model_quota_rank.data[0].values

    expect(quotaData).toHaveLength(4)

    const aliceGpt4 = quotaData.find(
      (d: { User: string; Model: string }) =>
        d.User === 'alice' && d.Model === 'gpt-4'
    )
    const aliceClaude = quotaData.find(
      (d: { User: string; Model: string }) =>
        d.User === 'alice' && d.Model === 'claude'
    )
    const bobGpt4 = quotaData.find(
      (d: { User: string; Model: string }) =>
        d.User === 'bob' && d.Model === 'gpt-4'
    )
    const bobClaude = quotaData.find(
      (d: { User: string; Model: string }) =>
        d.User === 'bob' && d.Model === 'claude'
    )

    expect(aliceGpt4).toBeDefined()
    expect(aliceGpt4.Quota).toBe(500000)
    expect(aliceClaude).toBeDefined()
    expect(aliceClaude.Quota).toBe(300000)
    expect(bobGpt4).toBeDefined()
    expect(bobGpt4.Quota).toBe(200000)
    expect(bobClaude).toBeDefined()
    expect(bobClaude.Quota).toBe(0)
  })

  it('should use color.specified (Record<string, string>) for model color mapping', () => {
    const result = processUserModelChartData(normalData, mockT, 10, 'default')

    const quotaColor = result.spec_user_model_quota_rank.color
    expect(quotaColor).toBeDefined()
    expect(quotaColor).toHaveProperty('specified')
    expect(typeof quotaColor.specified).toBe('object')

    const countColor = result.spec_user_model_count_rank.color
    expect(countColor).toBeDefined()
    expect(countColor).toHaveProperty('specified')
    expect(typeof countColor.specified).toBe('object')
  })
})

describe('processChannelModelChartData', () => {
  const normalData: ChannelQuotaDataItem[] = [
    {
      channel_id: 1,
      channel_name: 'openai-main',
      model_name: 'gpt-4',
      quota: 500000,
      count: 10,
      created_at: 0,
    },
    {
      channel_id: 1,
      channel_name: 'openai-main',
      model_name: 'claude',
      quota: 300000,
      count: 5,
      created_at: 0,
    },
    {
      channel_id: 2,
      channel_name: 'claude-relay',
      model_name: 'gpt-4',
      quota: 200000,
      count: 8,
      created_at: 0,
    },
    {
      channel_id: 2,
      channel_name: 'claude-relay',
      model_name: 'claude',
      quota: 100000,
      count: 3,
      created_at: 0,
    },
    {
      // 已删除渠道：名称为空，回退 #id
      channel_id: 99,
      channel_name: '',
      model_name: 'gpt-4',
      quota: 50000,
      count: 2,
      created_at: 0,
    },
  ]

  it('should return horizontal stacked bar specs keyed by Channel/Model', () => {
    const result = processChannelModelChartData(
      normalData,
      mockT,
      10,
      'default'
    )

    expect(result.spec_channel_model_quota_rank).toBeDefined()
    expect(result.spec_channel_model_quota_rank.type).toBe('bar')
    expect(result.spec_channel_model_quota_rank.xField).toBe('Quota')
    expect(result.spec_channel_model_quota_rank.yField).toBe('Channel')
    expect(result.spec_channel_model_quota_rank.seriesField).toBe('Model')
    expect(result.spec_channel_model_quota_rank.stack).toBe(true)
    expect(result.spec_channel_model_quota_rank.direction).toBe('horizontal')

    expect(result.spec_channel_model_count_rank).toBeDefined()
    expect(result.spec_channel_model_count_rank.xField).toBe('Count')
    expect(result.spec_channel_model_count_rank.yField).toBe('Channel')
  })

  it('should sort channels by total quota descending', () => {
    const result = processChannelModelChartData(
      normalData,
      mockT,
      10,
      'default'
    )
    const quotaData = result.spec_channel_model_quota_rank.data[0].values

    const channelOrder = quotaData.map((d: { Channel: string }) => d.Channel)
    const firstOpenai = channelOrder.indexOf('openai-main')
    const firstRelay = channelOrder.indexOf('claude-relay')
    const firstDeleted = channelOrder.indexOf('#99')

    expect(firstOpenai).toBeLessThan(firstRelay)
    expect(firstRelay).toBeLessThan(firstDeleted)
  })

  it('should respect Top N channel limit', () => {
    const result = processChannelModelChartData(normalData, mockT, 2, 'default')
    const quotaData = result.spec_channel_model_quota_rank.data[0].values
    const channels = new Set(
      quotaData.map((d: { Channel: string }) => d.Channel)
    )

    expect(channels.size).toBe(2)
    expect(channels.has('openai-main')).toBe(true)
    expect(channels.has('claude-relay')).toBe(true)
    expect(channels.has('#99')).toBe(false)
  })

  it('should have correct quota/count values per channel-model cell', () => {
    const result = processChannelModelChartData(
      normalData,
      mockT,
      10,
      'default'
    )

    const quotaData = result.spec_channel_model_quota_rank.data[0].values
    const openaiGpt4 = quotaData.find(
      (d: { Channel: string; Model: string }) =>
        d.Channel === 'openai-main' && d.Model === 'gpt-4'
    )
    expect(openaiGpt4).toBeDefined()
    expect(openaiGpt4.Quota).toBe(500000)

    const countData = result.spec_channel_model_count_rank.data[0].values
    const relayClaude = countData.find(
      (d: { Channel: string; Model: string }) =>
        d.Channel === 'claude-relay' && d.Model === 'claude'
    )
    expect(relayClaude).toBeDefined()
    expect(relayClaude.Count).toBe(3)
  })

  it('should pad zero for missing (channel, model) combinations to enable stacking', () => {
    const result = processChannelModelChartData(
      normalData,
      mockT,
      10,
      'default'
    )
    const quotaData = result.spec_channel_model_quota_rank.data[0].values

    // Top3 渠道 × 2 模型 = 6 行
    expect(quotaData).toHaveLength(6)

    const deletedClaude = quotaData.find(
      (d: { Channel: string; Model: string }) =>
        d.Channel === '#99' && d.Model === 'claude'
    )
    expect(deletedClaude).toBeDefined()
    expect(deletedClaude.Quota).toBe(0)
  })

  it('should return valid empty specs when data is empty or null', () => {
    const empty = processChannelModelChartData([], mockT, 10, 'default')
    expect(empty.spec_channel_model_quota_rank.data[0].values).toEqual([])
    expect(empty.spec_channel_model_count_rank.data[0].values).toEqual([])

    const nullData = processChannelModelChartData(
      null as unknown as ChannelQuotaDataItem[],
      mockT,
      10,
      'default'
    )
    expect(nullData.spec_channel_model_quota_rank.data[0].values).toEqual([])
    expect(nullData.spec_channel_model_count_rank.data[0].values).toEqual([])
  })

  it('should use color.specified for model color mapping', () => {
    const result = processChannelModelChartData(
      normalData,
      mockT,
      10,
      'default'
    )

    expect(result.spec_channel_model_quota_rank.color).toHaveProperty(
      'specified'
    )
    expect(result.spec_channel_model_count_rank.color).toHaveProperty(
      'specified'
    )
  })
})

describe('processChartData - channel dimension', () => {
  const channelData: ChannelQuotaDataItem[] = [
    {
      created_at: 1700000000,
      channel_id: 1,
      channel_name: 'openai-main',
      quota: 500000,
      count: 10,
      token_used: 1000,
    },
    {
      // 同一渠道不同小时桶，应按渠道聚合成同一系列
      created_at: 1700003600,
      channel_id: 1,
      channel_name: 'openai-main',
      quota: 300000,
      count: 5,
      token_used: 500,
    },
    {
      created_at: 1700000000,
      channel_id: 2,
      channel_name: 'claude-relay',
      quota: 200000,
      count: 3,
      token_used: 300,
    },
  ]

  it('should aggregate by channel name instead of model_name', () => {
    const result = processChartData(
      channelData,
      'hour',
      mockT,
      'default',
      undefined,
      getChannelSeriesName
    )
    const values = result.spec_quota_pie.data[0].values

    expect(values).toHaveLength(2)
    expect(values[0]).toEqual({ type: 'openai-main', value: 800000 })
    expect(values[1]).toEqual({ type: 'claude-relay', value: 200000 })
  })

  it('should rank channels by call count in spec_rank_bar', () => {
    const result = processChartData(
      channelData,
      'hour',
      mockT,
      'default',
      undefined,
      getChannelSeriesName
    )
    const values = result.spec_rank_bar.data[0].values

    expect(values).toHaveLength(2)
    expect(values[0]).toEqual({ Model: 'openai-main', Count: 15 })
    expect(values[1]).toEqual({ Model: 'claude-relay', Count: 3 })
  })

  it('should merge channels beyond Top 20 into Other in spec_rank_bar', () => {
    const manyChannels: ChannelQuotaDataItem[] = Array.from(
      { length: 25 },
      (_, i) => ({
        created_at: 1700000000,
        channel_id: i + 1,
        channel_name: `channel-${i + 1}`,
        quota: 0,
        count: i + 1,
      })
    )

    const result = processChartData(
      manyChannels,
      'hour',
      mockT,
      'default',
      undefined,
      getChannelSeriesName
    )
    const values = result.spec_rank_bar.data[0].values

    expect(values).toHaveLength(21)
    expect(values[20].Model).toBe('Other')
    // 全部 25 个渠道 count 总和 325，Top20 为 25..6 合计 310，Other = 5+4+3+2+1 = 15
    expect(values[20].Count).toBe(15)
  })

  it('should fall back to #id for deleted channels and Unknown for channel 0', () => {
    expect(
      getChannelSeriesName({
        created_at: 0,
        channel_id: 99,
        channel_name: '',
      } as ChannelQuotaDataItem)
    ).toBe('#99')
    expect(
      getChannelSeriesName({
        created_at: 0,
        channel_id: 0,
        channel_name: '',
      } as ChannelQuotaDataItem)
    ).toBe('Unknown')
    expect(
      getChannelSeriesName({
        created_at: 0,
        channel_id: 1,
        channel_name: 'named',
      } as ChannelQuotaDataItem)
    ).toBe('named')
  })

  it('should return valid empty specs for channel dimension when data is empty', () => {
    const result = processChartData(
      [],
      'hour',
      mockT,
      'default',
      undefined,
      getChannelSeriesName
    )

    expect(result.spec_quota_pie.data[0].values).toEqual([])
    expect(result.spec_rank_bar.data[0].values).toEqual([])
    expect(result.totalCountDisplay).toBe('0')
  })
})

describe('buildCacheHitRateData - cache hit rate aggregation', () => {
  const T0 = 1700000000
  const hourKey = (ts: number) => {
    const d = new Date(ts * 1000)
    const pad = (n: number) => String(n).padStart(2, '0')
    return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:00`
  }

  it('should aggregate cache/prompt per time and series and compute rates', () => {
    const data: QuotaDataItem[] = [
      {
        created_at: T0,
        model_name: 'gpt',
        cache_tokens: 300,
        prompt_tokens: 1000,
      },
      // 同一小时同模型：合并为 400/1500 = 26.7%
      {
        created_at: T0 + 60,
        model_name: 'gpt',
        cache_tokens: 100,
        prompt_tokens: 500,
      },
      {
        created_at: T0,
        model_name: 'claude',
        cache_tokens: 500,
        prompt_tokens: 1000,
      },
      // 下一小时独立数据点
      {
        created_at: T0 + 3600,
        model_name: 'claude',
        cache_tokens: 200,
        prompt_tokens: 400,
      },
    ]

    const points = buildCacheHitRateData(data, 'hour')

    expect(points).toHaveLength(3)
    expect(points[0]).toEqual({
      Time: hourKey(T0),
      Model: 'claude',
      Rate: 50,
      CacheTokens: 500,
      PromptTokens: 1000,
    })
    expect(points[1]).toEqual({
      Time: hourKey(T0),
      Model: 'gpt',
      Rate: 26.7,
      CacheTokens: 400,
      PromptTokens: 1500,
    })
    expect(points[2]).toEqual({
      Time: hourKey(T0 + 3600),
      Model: 'claude',
      Rate: 50,
      CacheTokens: 200,
      PromptTokens: 400,
    })
  })

  it('should skip time buckets with zero prompt denominator', () => {
    const data: QuotaDataItem[] = [
      {
        created_at: T0,
        model_name: 'no-prompt',
        cache_tokens: 50,
        prompt_tokens: 0,
      },
      {
        created_at: T0,
        model_name: 'gpt',
        cache_tokens: 10,
        prompt_tokens: 100,
      },
    ]

    const points = buildCacheHitRateData(data, 'hour')

    expect(points).toHaveLength(1)
    expect(points[0].Model).toBe('gpt')
    expect(points[0].Rate).toBe(10)
  })

  it('should key series by channel when channel getter is injected', () => {
    const data: ChannelQuotaDataItem[] = [
      {
        created_at: T0,
        channel_id: 1,
        channel_name: 'openai',
        cache_tokens: 100,
        prompt_tokens: 400,
      },
      {
        created_at: T0,
        channel_id: 2,
        channel_name: '',
        cache_tokens: 50,
        prompt_tokens: 200,
      },
    ]

    const points = buildCacheHitRateData(data, 'hour', getChannelSeriesName)

    expect(points).toHaveLength(2)
    expect(points.map((p) => p.Model).sort()).toEqual(['#2', 'openai'])
    expect(points.find((p) => p.Model === '#2')?.Rate).toBe(25)
  })

  it('should return no points for empty data', () => {
    expect(buildCacheHitRateData([], 'hour')).toEqual([])
  })
})

describe('buildCacheHitRateSpec - cache hit rate spec', () => {
  const T0 = 1700000000

  it('should build a line spec with rate y-axis and series dimension', () => {
    const data: QuotaDataItem[] = [
      {
        created_at: T0,
        model_name: 'gpt',
        cache_tokens: 300,
        prompt_tokens: 1000,
      },
      {
        created_at: T0,
        model_name: 'claude',
        cache_tokens: 500,
        prompt_tokens: 1000,
      },
    ]

    const spec = buildCacheHitRateSpec(data, 'hour', mockT, 'default') as {
      type: string
      xField: string
      yField: string
      seriesField: string
      data: { values: unknown[] }[]
      axes: {
        min: number
        max: number
        label: {
          formatter?: unknown
          formatMethod?: (value: number | string) => string
        }
      }[]
      title: { text: string }
    }

    expect(spec.type).toBe('line')
    expect(spec.xField).toBe('Time')
    expect(spec.yField).toBe('Rate')
    expect(spec.seriesField).toBe('Model')
    expect(spec.data[0].values).toHaveLength(2)
    expect(spec.axes[0].min).toBe(0)
    expect(spec.axes[0].max).toBe(100)
    expect(spec.title.text).toBe('Cache Hit Rate')

    // 轴标签回调必须用 formatMethod：VChart 的 formatter 只接受字符串模板，
    // 传函数会在运行时被送进模板引擎执行 string.replace 而崩溃
    // （TypeError: i.replace is not a function）
    expect(spec.axes[0].label.formatter).toBeUndefined()
    expect(typeof spec.axes[0].label.formatMethod).toBe('function')
    expect(spec.axes[0].label.formatMethod?.(20)).toBe('20%')
    expect(spec.axes[0].label.formatMethod?.(33.333333)).toBe('33.3%')
  })
})
