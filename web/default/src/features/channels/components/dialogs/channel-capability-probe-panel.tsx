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
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { MultiSelect } from '@/components/multi-select'
import { modelsQueryKeys } from '@/features/models/lib/query-keys'
import { applyChannelCapability, probeChannelCapability } from '../../api'
import { useDetailedTestRun } from '../../hooks/use-detailed-test-run'
import {
  CAPABILITY_PROBE_ITEMS,
  CAPABILITY_PROBE_ITEM_LABELS,
  COSTED_PROBE_ENDPOINT_TYPES,
  buildCapabilityApplyModel,
  capabilityWriteTarget,
  cancelPendingCapabilityEntries,
  createPendingCapabilityEntries,
  describeApplyResults,
  loadCapabilityProbeItems,
  probeModelCapabilities,
  ruleCoverageLabel,
  ruleLabel,
  saveCapabilityProbeItems,
  type CapabilityEntries,
  type CapabilityModelEntry,
  type CapabilityProbeItem,
} from '../../lib/channel-capability-probe'
import {
  getErrorMessage,
  orderSelectedModels,
  runModelComparison,
} from '../../lib/channel-detailed-test-compare'
import type {
  ChannelCapabilityApplyModel,
  ChannelCapabilityApplyResult,
  ChannelCapabilityApplyTarget,
  ChannelCapabilityMatchedRule,
} from '../../types'
import { ChannelCapabilityProbeDetails } from './channel-capability-probe-details'
import { ChannelCapabilityProbeTable } from './channel-capability-probe-table'

type ChannelCapabilityProbePanelProps = {
  channelId: number
  // 全部可选模型（已包含默认测试模型），顺序即渠道配置顺序
  modelOptions: string[]
  defaultModel: string
  endpointType: string
  onRunningChange?: (running: boolean) => void
}

function ProbeItemsSection({
  selectedItems,
  onToggleItem,
  disabled,
}: {
  selectedItems: CapabilityProbeItem[]
  onToggleItem: (item: CapabilityProbeItem) => void
  disabled: boolean
}) {
  const { t } = useTranslation()
  return (
    <div className='flex flex-col gap-2'>
      <Label>{t('Probe items')}</Label>
      <div className='flex flex-wrap gap-x-5 gap-y-2'>
        {CAPABILITY_PROBE_ITEMS.map((item) => (
          <label
            key={item}
            className='flex cursor-pointer items-center gap-2 text-sm'
          >
            <Checkbox
              checked={selectedItems.includes(item)}
              onCheckedChange={() => onToggleItem(item)}
              disabled={disabled}
            />
            {t(CAPABILITY_PROBE_ITEM_LABELS[item])}
          </label>
        ))}
      </div>
      {selectedItems.length === 0 ? (
        <p className='text-destructive text-xs'>
          {t('Select at least one probe item.')}
        </p>
      ) : (
        <p className='text-muted-foreground text-xs'>
          {selectedItems.includes('context')
            ? t(
                'Context probing doubles the prompt from 16K up to 1M tokens, switching to a fixed step of 32K tokens once a response takes over 30 seconds, so each model usually receives 250K–900K input tokens (slow models may receive more). Other items send only tiny requests.'
              )
            : t(
                'Upstream metadata that already states a limit is adopted directly, and the corresponding search is skipped.'
              )}
        </p>
      )}
    </div>
  )
}

// 运行前确认弹窗：列明将执行的探测项与费用提示
function ProbeConfirmDialog({
  open,
  onOpenChange,
  modelCount,
  items,
  costedEndpoints,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  modelCount: number
  items: CapabilityProbeItem[]
  costedEndpoints: string[]
  onConfirm: () => void
}) {
  const { t } = useTranslation()
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent className='sm:max-w-md'>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('Start capability probe?')}</AlertDialogTitle>
          <AlertDialogDescription
            render={<div className='space-y-2 text-sm' />}
          >
            <p>
              {t(
                'Probe {{count}} models with these items: {{items}}. Every request is sent to the real upstream and may incur charges.',
                {
                  count: modelCount,
                  items: items
                    .map((item) => t(CAPABILITY_PROBE_ITEM_LABELS[item]))
                    .join(', '),
                }
              )}
            </p>
            {items.includes('context') && (
              <p>
                {t(
                  'Context probing sends large prompts; slow models may receive well over 900K input tokens. Each request may take up to 90 seconds.'
                )}
              </p>
            )}
            {costedEndpoints.length > 0 && (
              <p>
                {t(
                  'These endpoint probes are billed per call by the upstream: {{endpoints}}.',
                  { endpoints: costedEndpoints.join(', ') }
                )}
              </p>
            )}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('Cancel')}</AlertDialogCancel>
          <AlertDialogAction onClick={onConfirm}>
            {t('Start probe')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

// 用户对「覆盖多个模型的规则」的选择：更新规则还是新建精确记录
type RuleChoice = Exclude<ChannelCapabilityApplyTarget, 'auto'>

/**
 * 写入前的选择：模型没有精确记录、命中的规则又覆盖多个模型时，
 * 由用户决定是更新这条规则（影响它覆盖的全部模型）还是只为这个模型新建精确记录。
 */
function RuleTargetDialog({
  models,
  entries,
  onConfirm,
  onOpenChange,
}: {
  // 需要选择的模型
  models: string[]
  entries: CapabilityEntries
  onConfirm: (choices: Record<string, RuleChoice>) => void
  onOpenChange: () => void
}) {
  const { t } = useTranslation()
  const [choices, setChoices] = useState<Record<string, RuleChoice>>({})
  const ruleOf = (model: string): ChannelCapabilityMatchedRule | undefined => {
    const entry = entries[model]
    if (!entry || !('result' in entry)) return undefined
    return entry.result.metadata?.rule
  }
  const confirm = () => {
    const resolved: Record<string, RuleChoice> = {}
    for (const model of models) resolved[model] = choices[model] ?? 'exact'
    onConfirm(resolved)
  }
  return (
    <AlertDialog open onOpenChange={onOpenChange}>
      <AlertDialogContent className='max-h-[85vh] overflow-y-auto sm:max-w-lg'>
        <AlertDialogHeader>
          <AlertDialogTitle>
            {t('Update the rule or create a new record?')}
          </AlertDialogTitle>
          <AlertDialogDescription
            render={<div className='space-y-2 text-sm' />}
          >
            <p>
              {t(
                'These models have no exact metadata record and are covered by a rule that matches several models. Updating the rule changes every model it covers; a new record only affects the probed model.'
              )}
            </p>
          </AlertDialogDescription>
        </AlertDialogHeader>
        <div className='flex flex-col gap-4'>
          {models.map((model) => {
            const rule = ruleOf(model)
            return (
              <div key={model} className='flex flex-col gap-2'>
                <span className='font-medium break-all'>{model}</span>
                {rule && (
                  <span className='text-muted-foreground text-xs'>
                    {ruleLabel(rule, t)} · {ruleCoverageLabel(rule, t)}
                  </span>
                )}
                <RadioGroup
                  value={choices[model] ?? 'exact'}
                  onValueChange={(value) =>
                    setChoices((prev) => ({
                      ...prev,
                      [model]: value === 'rule' ? 'rule' : 'exact',
                    }))
                  }
                  className='flex flex-col gap-2'
                >
                  <div className='flex items-start gap-2'>
                    <RadioGroupItem
                      value='exact'
                      id={`capability-rule-exact-${model}`}
                      className='mt-0.5'
                    />
                    <Label
                      htmlFor={`capability-rule-exact-${model}`}
                      className='flex cursor-pointer flex-col font-normal'
                    >
                      {t('Create a new record for this model')}
                      <span className='text-muted-foreground text-xs'>
                        {t(
                          'The rule and the other models it covers stay unchanged.'
                        )}
                      </span>
                    </Label>
                  </div>
                  <div className='flex items-start gap-2'>
                    <RadioGroupItem
                      value='rule'
                      id={`capability-rule-update-${model}`}
                      className='mt-0.5'
                    />
                    <Label
                      htmlFor={`capability-rule-update-${model}`}
                      className='flex cursor-pointer flex-col font-normal'
                    >
                      {rule &&
                        t('Update the rule {{rule}}', {
                          rule: rule.model_name,
                        })}
                      <span className='text-muted-foreground text-xs'>
                        {t(
                          'The probed fields of every model covered by this rule change together.'
                        )}
                      </span>
                    </Label>
                  </div>
                </RadioGroup>
              </div>
            )
          })}
        </div>
        <AlertDialogFooter>
          <AlertDialogCancel>{t('Cancel')}</AlertDialogCancel>
          <AlertDialogAction onClick={confirm}>
            {t('Write metadata')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

/**
 * 能力探测：多选模型后依次执行勾选的探测项，以表格展示结果与来源，
 * 并可一键把有结论的字段新建或更新到模型元数据（没有精确记录但命中只覆盖本模型的规则时更新该规则，
 * 命中覆盖多个模型的规则时先让用户选择）。
 */
export function ChannelCapabilityProbePanel(
  props: ChannelCapabilityProbePanelProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [selectedModels, setSelectedModels] = useState<string[]>(() =>
    props.defaultModel ? [props.defaultModel] : []
  )
  const [selectedItems, setSelectedItems] = useState<CapabilityProbeItem[]>(
    loadCapabilityProbeItems
  )
  const [runModels, setRunModels] = useState<string[]>([])
  const [entries, setEntries] = useState<CapabilityEntries>({})
  const [currentModel, setCurrentModel] = useState<string | null>(null)
  const [confirmOpen, setConfirmOpen] = useState(false)
  const [applying, setApplying] = useState(false)
  const [applyResults, setApplyResults] = useState<
    Record<string, ChannelCapabilityApplyResult>
  >({})
  // 侧栏的开关与展示内容分开保存：关闭动画期间内容仍需可见
  const [detailsOpen, setDetailsOpen] = useState(false)
  const [details, setDetails] = useState<{
    model: string
    entry: CapabilityModelEntry
  } | null>(null)
  // 用户对覆盖多个模型的规则做出的选择（更新规则 / 新建精确记录）
  const [ruleChoices, setRuleChoices] = useState<Record<string, RuleChoice>>({})
  // 非空时显示选择对话框；models 是本次要写入的全部模型（含不需要选择的），undecided 是其中需要选择的
  const [pendingRule, setPendingRule] = useState<{
    models: string[]
    undecided: string[]
  } | null>(null)
  const { isRunning, start, cancel, isCurrent, finish } = useDetailedTestRun(
    props.onRunningChange
  )

  const orderedModels = useMemo(
    () => orderSelectedModels(selectedModels, props.modelOptions),
    [selectedModels, props.modelOptions]
  )
  const selectOptions = useMemo(
    () => props.modelOptions.map((model) => ({ label: model, value: model })),
    [props.modelOptions]
  )

  const showDetails = (model: string) => {
    const entry = entries[model]
    if (!entry) return
    setDetails({ model, entry })
    setDetailsOpen(true)
  }

  const toggleItem = useCallback(
    (item: CapabilityProbeItem) => {
      const next = selectedItems.includes(item)
        ? selectedItems.filter((value) => value !== item)
        : CAPABILITY_PROBE_ITEMS.filter(
            (value) => value === item || selectedItems.includes(value)
          )
      setSelectedItems(next)
      if (next.length > 0) {
        saveCapabilityProbeItems(next)
      }
    },
    [selectedItems]
  )

  const errorMessage = useCallback(
    (caught: unknown, fallbackKey: string) =>
      getErrorMessage(caught, t(fallbackKey)),
    [t]
  )

  const probeStep = useCallback(
    async (
      model: string,
      step: Parameters<typeof probeChannelCapability>[1]['step'],
      signal: AbortSignal
    ) => {
      const response = await probeChannelCapability(
        props.channelId,
        {
          model,
          // 端点探测固定覆盖全部类型；其余步骤沿用弹窗选择的端点
          endpoint_type:
            step.kind === 'endpoint' || props.endpointType === 'auto'
              ? undefined
              : props.endpointType,
          step,
        },
        signal
      )
      if (!response.success) {
        throw new Error(response.message || t('Capability probe failed'))
      }
      if (!response.data) {
        throw new Error(t('Capability probe returned no data'))
      }
      return response.data
    },
    [props.channelId, props.endpointType, t]
  )

  const runProbe = useCallback(async () => {
    const models = orderedModels
    const { runId, controller } = start()
    setConfirmOpen(false)
    setRunModels(models)
    setEntries(createPendingCapabilityEntries(models))
    setApplyResults({})
    // 重新探测后规则可能变化，之前的选择不再适用
    setRuleChoices({})
    try {
      await runModelComparison(
        models,
        (model, signal) =>
          probeModelCapabilities(
            selectedItems,
            (step) => probeStep(model, step, signal),
            {
              signal,
              errorMessage,
              onUpdate: (result, progress) => {
                if (!isCurrent(runId)) return
                setCurrentModel(model)
                setEntries((prev) => ({
                  ...prev,
                  [model]: { state: 'running', progress, result },
                }))
              },
            }
          ),
        {
          signal: controller.signal,
          errorMessage: (caught) =>
            getErrorMessage(caught, t('Capability probe failed')),
          onModelStart: (model) => {
            if (!isCurrent(runId)) return
            setCurrentModel(model)
            setEntries((prev) => ({
              ...prev,
              [model]: { state: 'running', progress: null, result: {} },
            }))
          },
          onModelDone: (model, result) => {
            if (!isCurrent(runId)) return
            setEntries((prev) => ({
              ...prev,
              [model]: { state: 'done', result },
            }))
          },
          onModelError: (model, error) => {
            if (!isCurrent(runId)) return
            setEntries((prev) => ({
              ...prev,
              [model]: { state: 'error', error },
            }))
          },
        }
      )
    } finally {
      if (finish(runId)) setCurrentModel(null)
    }
  }, [
    orderedModels,
    selectedItems,
    start,
    probeStep,
    errorMessage,
    isCurrent,
    finish,
    t,
  ])

  const cancelProbe = useCallback(() => {
    setEntries((prev) => cancelPendingCapabilityEntries(prev))
    setCurrentModel(null)
    cancel()
  }, [cancel])

  // 有可写字段且已完成的模型
  const writableModels = useMemo(
    () =>
      runModels.filter((model) => {
        const entry = entries[model]
        if (entry?.state !== 'done') return false
        return buildCapabilityApplyModel(model, entry.result) !== null
      }),
    [runModels, entries]
  )

  const applyModels = useCallback(
    async (models: string[], choices: Record<string, RuleChoice>) => {
      const payloads = models
        .map((model) => {
          const entry = entries[model]
          return entry?.state === 'done'
            ? buildCapabilityApplyModel(
                model,
                entry.result,
                choices[model] ?? 'auto'
              )
            : null
        })
        .filter(
          (payload): payload is ChannelCapabilityApplyModel => payload !== null
        )
      if (payloads.length === 0) return
      setApplying(true)
      try {
        const response = await applyChannelCapability(props.channelId, {
          models: payloads,
        })
        if (!response.success) {
          throw new Error(response.message || t('Write failed'))
        }
        const results = response.data?.results ?? []
        setApplyResults((prev) => {
          const next = { ...prev }
          for (const result of results) {
            next[result.model_name] = result
          }
          return next
        })
        if (
          results.some(
            (result) =>
              result.action === 'created' || result.action === 'updated'
          )
        ) {
          void queryClient.invalidateQueries({ queryKey: modelsQueryKeys.all })
        }
        const failed = results.filter((result) => result.action === 'error')
        if (failed.length > 0) {
          toast.error(
            `${describeApplyResults(results, t)}: ${failed.map((result) => result.message).join('; ')}`
          )
        } else {
          toast.success(describeApplyResults(results, t))
        }
      } catch (caught: unknown) {
        toast.error(getErrorMessage(caught, t('Write failed')))
      } finally {
        setApplying(false)
      }
    },
    [props.channelId, entries, queryClient, t]
  )

  // 写入入口：有尚未选择的多模型规则时先弹窗，否则直接写入
  const requestApply = useCallback(
    (models: string[]) => {
      const undecided = models.filter((model) => {
        const entry = entries[model]
        if (entry?.state !== 'done') return false
        return (
          capabilityWriteTarget(entry.result) === 'choice' &&
          !ruleChoices[model]
        )
      })
      if (undecided.length > 0) {
        setPendingRule({ models, undecided })
        return
      }
      void applyModels(models, ruleChoices)
    },
    [applyModels, entries, ruleChoices]
  )

  const currentIndex = currentModel ? runModels.indexOf(currentModel) : -1
  const canRun = orderedModels.length > 0 && selectedItems.length > 0
  const costedEndpoints = selectedItems.includes('endpoints')
    ? [...COSTED_PROBE_ENDPOINT_TYPES]
    : []
  let writeButtonLabel: string
  if (applying) {
    writeButtonLabel = t('Writing...')
  } else if (writableModels.length === 1) {
    writeButtonLabel = t('Write metadata for 1 model')
  } else {
    writeButtonLabel = t('Write metadata for {{count}} models', {
      count: writableModels.length,
    })
  }

  return (
    <div className='flex flex-col gap-4 py-4'>
      <Alert>
        <AlertTitle>{t('Real upstream requests')}</AlertTitle>
        <AlertDescription>
          {t(
            'Each probe item sends real requests to this channel and may incur charges. Results are estimates unless the upstream reports exact limits; only fields with a conclusion are written to model metadata.'
          )}
        </AlertDescription>
      </Alert>

      <div className='flex flex-col gap-2'>
        <Label>{t('Models to probe')}</Label>
        <div className='flex flex-col gap-2 sm:flex-row sm:items-start'>
          <MultiSelect
            className='flex-1'
            options={selectOptions}
            selected={orderedModels}
            onChange={setSelectedModels}
            placeholder={t('Select models to probe')}
          />
          <div className='flex shrink-0 gap-2'>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setSelectedModels([...props.modelOptions])}
              disabled={props.modelOptions.length === 0 || isRunning}
            >
              {t('Select all')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setSelectedModels([])}
              disabled={selectedModels.length === 0 || isRunning}
            >
              {t('Clear')}
            </Button>
          </div>
        </div>
        {props.modelOptions.length === 0 && (
          <p className='text-muted-foreground text-xs'>
            {t('This channel has no configured models.')}
          </p>
        )}
      </div>

      <ProbeItemsSection
        selectedItems={selectedItems}
        onToggleItem={toggleItem}
        disabled={isRunning}
      />

      <div className='flex flex-wrap items-center gap-3'>
        {isRunning ? (
          <Button type='button' variant='outline' onClick={cancelProbe}>
            {t('Cancel probe')}
          </Button>
        ) : (
          <Button
            type='button'
            onClick={() => setConfirmOpen(true)}
            disabled={!canRun || applying}
          >
            {orderedModels.length === 1
              ? t('Probe 1 model')
              : t('Probe {{count}} models', {
                  count: orderedModels.length,
                })}
          </Button>
        )}
        {currentModel && (
          <span className='text-muted-foreground text-sm break-all'>
            {t('Probing {{index}} of {{total}}: {{model}}', {
              index: currentIndex + 1,
              total: runModels.length,
              model: currentModel,
            })}
          </span>
        )}
      </div>

      {runModels.length > 0 && (
        <ChannelCapabilityProbeTable
          models={runModels}
          entries={entries}
          applyResults={applyResults}
          onShowDetails={showDetails}
          onApplyModel={
            isRunning || applying ? undefined : (model) => requestApply([model])
          }
        />
      )}

      {writableModels.length > 0 && !isRunning && (
        <div className='flex flex-wrap items-center gap-3'>
          <Button
            type='button'
            variant='secondary'
            disabled={applying}
            onClick={() => requestApply(writableModels)}
          >
            {writeButtonLabel}
          </Button>
          <span className='text-muted-foreground text-xs'>
            {t(
              'Create metadata for models without an entry; existing entries are updated only for the probed fields.'
            )}
          </span>
          <span className='text-muted-foreground text-xs'>
            {t(
              'Endpoints are merged with the existing configuration and the channel defaults; nothing is removed.'
            )}
          </span>
        </div>
      )}

      {pendingRule && (
        <RuleTargetDialog
          models={pendingRule.undecided}
          entries={entries}
          onOpenChange={() => setPendingRule(null)}
          onConfirm={(choices) => {
            setRuleChoices((prev) => ({ ...prev, ...choices }))
            const models = pendingRule.models
            setPendingRule(null)
            // 写入本次请求的全部模型，不只是弹窗里需要选择的那些
            void applyModels(models, { ...ruleChoices, ...choices })
          }}
        />
      )}
      <ProbeConfirmDialog
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        modelCount={orderedModels.length}
        items={selectedItems}
        costedEndpoints={costedEndpoints}
        onConfirm={() => void runProbe()}
      />

      <ChannelCapabilityProbeDetails
        model={details?.model ?? ''}
        entry={details?.entry ?? null}
        open={detailsOpen}
        onOpenChange={(open) => {
          if (!open) setDetailsOpen(false)
        }}
      />
    </div>
  )
}
