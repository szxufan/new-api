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
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import {
  DETAILED_TEST_ITEMS,
  ITEM_LABELS,
  loadSelectedItems,
  saveSelectedItems,
} from '../../lib/channel-detailed-test'
import type { ChannelDetailedTestItem } from '../../types'
import { ChannelDetailedTestCompare } from './channel-detailed-test-compare'
import { ChannelDetailedTestSingle } from './channel-detailed-test-single'

type ChannelDetailedTestPanelProps = {
  channelId: number
  models: string[]
  defaultTestModel?: string
  endpointType: string
  onRunningChange?: (running: boolean) => void
}

// single：选一个模型执行并查看完整结果；compare：多选模型依次执行并以表格对比
type DetailedTestMode = 'single' | 'compare'

function TestItemsSection({
  selectedItems,
  onToggleItem,
  disabled,
}: {
  selectedItems: ChannelDetailedTestItem[]
  onToggleItem: (item: ChannelDetailedTestItem) => void
  disabled: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className='flex flex-col gap-2'>
      <Label>{t('Test items')}</Label>
      <div className='flex flex-wrap gap-x-5 gap-y-2'>
        {DETAILED_TEST_ITEMS.map((item) => (
          <label
            key={item}
            className='flex cursor-pointer items-center gap-2 text-sm'
          >
            <Checkbox
              checked={selectedItems.includes(item)}
              onCheckedChange={() => onToggleItem(item)}
              disabled={disabled}
            />
            {t(ITEM_LABELS[item])}
          </label>
        ))}
      </div>
      {selectedItems.length === 0 ? (
        <p className='text-destructive text-xs'>
          {t('Select at least one test item.')}
        </p>
      ) : (
        <p className='text-muted-foreground text-xs'>
          {t('PDF, audio, and video input are supported by only a few models.')}
        </p>
      )}
    </div>
  )
}

export function ChannelDetailedTestPanel(props: ChannelDetailedTestPanelProps) {
  const { t } = useTranslation()
  const [mode, setMode] = useState<DetailedTestMode>('single')
  const [selectedItems, setSelectedItems] =
    useState<ChannelDetailedTestItem[]>(loadSelectedItems)
  // 两种模式各自持有运行控制，这里只汇总“是否运行中”用于禁用切换与子项勾选
  const [isRunning, setIsRunning] = useState(false)

  const modelOptions = useMemo(
    () =>
      Array.from(
        new Set(
          [props.defaultTestModel?.trim(), ...props.models].filter(Boolean)
        )
      ) as string[],
    [props.defaultTestModel, props.models]
  )
  const defaultModel = props.defaultTestModel?.trim() || modelOptions[0] || ''

  // 两种模式的运行控制内部用 ref 保存该回调，不依赖其引用稳定，无需 useCallback
  const handleRunningChange = (running: boolean) => {
    setIsRunning(running)
    props.onRunningChange?.(running)
  }

  const toggleItem = useCallback(
    (item: ChannelDetailedTestItem) => {
      const next = selectedItems.includes(item)
        ? selectedItems.filter((value) => value !== item)
        : DETAILED_TEST_ITEMS.filter(
            (value) => value === item || selectedItems.includes(value)
          )
      setSelectedItems(next)
      if (next.length > 0) {
        saveSelectedItems(next)
      }
    },
    [selectedItems]
  )

  // ToggleGroup 的值类型为 string[]，这里收敛回模式类型
  const handleModeChange = useCallback((value: string[]) => {
    const next = value[0]
    if (next === 'single' || next === 'compare') setMode(next)
    // 单选分组里再次点击已选中的项会得到空数组，保持当前模式不变
  }, [])

  const modeProps = {
    channelId: props.channelId,
    modelOptions,
    defaultModel,
    endpointType: props.endpointType,
    selectedItems,
    onRunningChange: handleRunningChange,
  }

  return (
    <div className='flex flex-col gap-4 py-4'>
      <Alert>
        <AlertTitle>{t('Real upstream requests')}</AlertTitle>
        <AlertDescription>
          {mode === 'compare'
            ? t(
                'Every model runs the selected items one after another, and each item sends one real upstream request that may incur token charges.'
              )
            : t(
                'Each selected item sends one real upstream request and may incur token charges.'
              )}
        </AlertDescription>
      </Alert>

      <div className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
        <Label id='detailed-test-mode-label'>{t('Test mode')}</Label>
        <ToggleGroup
          variant='outline'
          size='sm'
          aria-labelledby='detailed-test-mode-label'
          value={[mode]}
          onValueChange={handleModeChange}
          disabled={isRunning}
        >
          <ToggleGroupItem value='single'>{t('Single model')}</ToggleGroupItem>
          <ToggleGroupItem value='compare'>
            {t('Compare models')}
          </ToggleGroupItem>
        </ToggleGroup>
      </div>

      {mode === 'single' ? (
        <ChannelDetailedTestSingle {...modeProps} />
      ) : (
        <ChannelDetailedTestCompare {...modeProps} />
      )}

      <TestItemsSection
        selectedItems={selectedItems}
        onToggleItem={toggleItem}
        disabled={isRunning}
      />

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
            {t('Each item may take up to 90 seconds.')}
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}
