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
import { useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Loader2, RefreshCw, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { useIsMobile } from '@/hooks/use-mobile'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { StatusBadge } from '@/components/status-badge'
import { syncUpstream, previewUpstreamDiff } from '../../api'
import { getSyncLocaleOptions, getSyncSourceOptions } from '../../constants'
import { modelsQueryKeys, vendorsQueryKeys } from '../../lib'
import type { SyncDiffData, SyncLocale, SyncSource } from '../../types'
import { useModels } from '../models-provider'

type SyncWizardDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

type SyncStep = 'options' | 'confirm'

function SummaryStat({ label, value }: { label: string; value: number }) {
  return (
    <div className='rounded-lg border p-3 text-center sm:p-4'>
      <div className='text-2xl font-semibold tabular-nums'>{value}</div>
      <div className='text-muted-foreground mt-1 text-xs sm:text-sm'>
        {label}
      </div>
    </div>
  )
}

export function SyncWizardDialog({
  open,
  onOpenChange,
}: SyncWizardDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const {
    setOpen,
    setUpstreamConflicts,
    setSyncWizardOptions,
    syncWizardOptions,
  } = useModels()
  const isMobile = useIsMobile()
  const [locale, setLocale] = useState<SyncLocale>('zh')
  const [source, setSource] = useState<SyncSource>('official')
  const [step, setStep] = useState<SyncStep>('options')
  const [preview, setPreview] = useState<SyncDiffData | null>(null)
  const [previewOptions, setPreviewOptions] = useState<{
    locale: SyncLocale
    source: SyncSource
  } | null>(null)
  const [isPreviewing, setIsPreviewing] = useState(false)
  const [isSyncing, setIsSyncing] = useState(false)
  const [prevOpen, setPrevOpen] = useState(open)
  const requestGenerationRef = useRef(0)

  useEffect(() => {
    requestGenerationRef.current += 1
  }, [open])

  // Get translated options
  const SYNC_SOURCE_OPTIONS = getSyncSourceOptions(t)
  const SYNC_LOCALE_OPTIONS = getSyncLocaleOptions(t)

  // 打开向导时重置选项与步骤（渲染期调整状态，避免 effect 内同步 setState）
  if (open !== prevOpen) {
    setPrevOpen(open)
    setIsPreviewing(false)
    setIsSyncing(false)
    if (open) {
      setLocale(syncWizardOptions.locale || 'zh')
      const preferredSource = SYNC_SOURCE_OPTIONS.find(
        (option) => option.value === syncWizardOptions.source
      )
      setSource(
        preferredSource && !preferredSource.disabled
          ? (preferredSource.value as SyncSource)
          : 'official'
      )
      setStep('options')
      setPreview(null)
      setPreviewOptions(null)
    }
  }

  const missingModels = useMemo(() => preview?.missing || [], [preview])
  const missingVendors = useMemo(
    () => preview?.missing_vendors || [],
    [preview]
  )
  const conflicts = useMemo(() => preview?.conflicts || [], [preview])
  const conflictFieldCount = useMemo(
    () =>
      conflicts.reduce(
        (total, conflict) => total + (conflict.fields?.length || 0),
        0
      ),
    [conflicts]
  )
  const capabilitiesAvailable = preview?.capabilities_available !== false
  const nothingToSync =
    missingModels.length === 0 &&
    missingVendors.length === 0 &&
    conflicts.length === 0

  const handlePreview = async () => {
    const requestGeneration = ++requestGenerationRef.current
    const requestedOptions = { locale, source }
    setIsPreviewing(true)
    try {
      setSyncWizardOptions(requestedOptions)
      const previewRes = await previewUpstreamDiff(requestedOptions)
      if (requestGeneration !== requestGenerationRef.current) return

      if (!previewRes.success) {
        throw new Error(previewRes.message || 'Failed to preview upstream diff')
      }

      setPreview(previewRes.data || {})
      setPreviewOptions(requestedOptions)
      setStep('confirm')
    } catch (error: unknown) {
      if (requestGeneration !== requestGenerationRef.current) return
      toast.error((error as Error)?.message || 'Sync failed')
    } finally {
      if (requestGeneration === requestGenerationRef.current) {
        setIsPreviewing(false)
      }
    }
  }

  // 二次确认后才真正执行导入
  const handleConfirm = async () => {
    if (nothingToSync || !previewOptions) return
    const requestGeneration = ++requestGenerationRef.current
    const confirmedOptions = previewOptions
    const expectedMissingModels = [...missingModels]
    setIsSyncing(true)
    try {
      setSyncWizardOptions(confirmedOptions)

      let createdModels = 0
      let createdVendors = 0
      if (missingModels.length > 0 || missingVendors.length > 0) {
        const response = await syncUpstream({
          ...confirmedOptions,
          expected_missing_models: expectedMissingModels,
        })
        // 服务端已完成写入，即使弹窗已关闭或已进入新一轮请求也要刷新列表缓存
        if (response.success) {
          queryClient.invalidateQueries({ queryKey: modelsQueryKeys.lists() })
          queryClient.invalidateQueries({ queryKey: vendorsQueryKeys.lists() })
        }
        if (requestGeneration !== requestGenerationRef.current) return
        if (!response.success) {
          toast.error(response.message || 'Sync failed')
          return
        }
        createdModels = response.data?.created_models || 0
        createdVendors = response.data?.created_vendors || 0
        // skipped_models 还包含本地缺失但上游没有的模型，它们不在预览清单里，不算导入失败
        const skippedModels = (response.data?.skipped_models || []).filter(
          (name) => expectedMissingModels.includes(name)
        )
        if (skippedModels.length > 0) {
          toast.warning(
            t('Some models could not be imported: {{models}}', {
              models: skippedModels.join(', '),
            })
          )
        }
        if (response.data?.capabilities_available === false) {
          toast.warning(
            t(
              'Capability metadata could not be fetched from upstream. Only basic metadata was imported.'
            )
          )
        }
      }

      if (requestGeneration !== requestGenerationRef.current) return
      if (conflicts.length > 0) {
        if (createdModels > 0 || createdVendors > 0) {
          toast.info(
            t(
              'Created {{models}} models and {{vendors}} vendors. Review the conflicts to update existing models.',
              { models: createdModels, vendors: createdVendors }
            )
          )
        }
        setUpstreamConflicts(conflicts)
        setOpen('upstream-conflict')
        return
      }

      toast.success(
        t(
          'Sync completed! Created {{models}} models and {{vendors}} vendors.',
          { models: createdModels, vendors: createdVendors }
        )
      )
      onOpenChange(false)
    } catch (error: unknown) {
      if (requestGeneration !== requestGenerationRef.current) return
      toast.error((error as Error)?.message || 'Sync failed')
    } finally {
      if (requestGeneration === requestGenerationRef.current) {
        setIsSyncing(false)
      }
    }
  }

  const renderOptionsStep = () => (
    <div className='flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto'>
      <div className='space-y-3'>
        <div>
          <Label className='text-base'>{t('Select Sync Source')}</Label>
          <p className='text-muted-foreground text-sm'>
            {t('Choose where to fetch upstream metadata.')}
          </p>
        </div>
        <RadioGroup
          value={source}
          onValueChange={(value) => {
            if (isPreviewing) return
            const selected = SYNC_SOURCE_OPTIONS.find(
              (option) => option.value === value
            )
            if (!selected || selected.disabled) return
            setSource(selected.value)
          }}
          className='grid gap-3 md:grid-cols-2'
        >
          {SYNC_SOURCE_OPTIONS.map((option) => {
            const isActive = source === option.value
            const isDisabled = option.disabled
            return (
              <Label
                key={option.value}
                htmlFor={`sync-source-${option.value}`}
                className={cn(
                  'flex-col items-start gap-0 rounded-lg border p-4 font-normal transition-all',
                  isActive && 'border-primary ring-primary ring-1',
                  isDisabled
                    ? 'cursor-not-allowed opacity-60'
                    : 'hover:border-primary/60 cursor-pointer'
                )}
              >
                <div className='flex items-start gap-3'>
                  <RadioGroupItem
                    value={option.value}
                    id={`sync-source-${option.value}`}
                    disabled={isDisabled || isPreviewing}
                  />
                  <div className='space-y-1'>
                    <div className='flex items-center gap-2'>
                      <span className='font-medium'>{option.label}</span>
                      {option.value === 'official' && (
                        <StatusBadge
                          label='Default'
                          variant='neutral'
                          copyable={false}
                        />
                      )}
                    </div>
                    <p className='text-muted-foreground text-sm'>
                      {option.description}
                    </p>
                  </div>
                </div>
              </Label>
            )
          })}
        </RadioGroup>
      </div>

      <div className='space-y-2'>
        <Label className='text-base'>{t('Select Language')}</Label>
        <RadioGroup
          value={locale}
          onValueChange={(v) => {
            if (!isPreviewing) setLocale(v as SyncLocale)
          }}
          className='grid gap-3 sm:grid-cols-3'
        >
          {SYNC_LOCALE_OPTIONS.map((option) => (
            <div
              key={option.value}
              className='flex items-center space-x-2 rounded-lg border p-3'
            >
              <RadioGroupItem
                value={option.value}
                id={`locale-${option.value}`}
                disabled={isPreviewing}
              />
              <Label
                htmlFor={`locale-${option.value}`}
                className='cursor-pointer font-normal'
              >
                {option.label}
              </Label>
            </div>
          ))}
        </RadioGroup>
      </div>

      <div className='bg-muted/50 rounded-lg border p-4'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'The sync will fetch missing models and vendors from the selected source. Existing records are updated only when you approve conflicts.'
          )}
        </p>
      </div>
    </div>
  )

  const renderConfirmStep = () => (
    <div className='flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto'>
      <div className='grid grid-cols-3 gap-3'>
        <SummaryStat
          label={t('Models to create')}
          value={missingModels.length}
        />
        <SummaryStat
          label={t('Vendors to create')}
          value={missingVendors.length}
        />
        <SummaryStat
          label={t('Models with conflicts')}
          value={conflicts.length}
        />
      </div>

      {!capabilitiesAvailable && (
        <div className='border-warning/40 bg-warning/10 flex items-start gap-2 rounded-lg border p-3 text-sm'>
          <TriangleAlert className='text-warning mt-0.5 h-4 w-4 flex-shrink-0' />
          <span>
            {t(
              'Capability metadata (context length, max output tokens, multimodal inputs) could not be fetched from upstream. Only basic metadata will be imported.'
            )}
          </span>
        </div>
      )}

      {missingModels.length > 0 && (
        <div className='space-y-2'>
          <Label>{t('Models to create')}</Label>
          <div className='flex max-h-36 flex-wrap gap-1.5 overflow-y-auto rounded-lg border p-3'>
            {missingModels.slice(0, 200).map((name) => (
              <StatusBadge
                key={name}
                label={name}
                variant='neutral'
                size='sm'
                copyable={false}
              />
            ))}
            {missingModels.length > 200 && (
              <span className='text-muted-foreground self-center text-xs'>
                +{missingModels.length - 200}
              </span>
            )}
          </div>
        </div>
      )}

      {missingVendors.length > 0 && (
        <div className='space-y-2'>
          <Label>{t('Vendors to create')}</Label>
          <div className='flex max-h-24 flex-wrap gap-1.5 overflow-y-auto rounded-lg border p-3'>
            {missingVendors.map((name) => (
              <StatusBadge
                key={name}
                label={name}
                variant='neutral'
                size='sm'
                copyable={false}
              />
            ))}
          </div>
        </div>
      )}

      {conflicts.length > 0 && (
        <div className='bg-muted/50 rounded-lg border p-4'>
          <p className='text-muted-foreground text-sm'>
            {t(
              '{{models}} models have {{fields}} conflicting fields. After the import you will be asked which fields to overwrite with upstream values.',
              { models: conflicts.length, fields: conflictFieldCount }
            )}
          </p>
        </div>
      )}

      {nothingToSync && (
        <div className='rounded-lg border border-dashed p-6 text-center'>
          <p className='font-medium'>{t('Everything is up to date')}</p>
          <p className='text-muted-foreground mt-1 text-sm'>
            {t('No missing models and no conflicting fields were found.')}
          </p>
        </div>
      )}

      <div className='bg-muted/50 rounded-lg border p-4'>
        <p className='text-muted-foreground text-sm'>
          {t(
            'Only after you confirm will the sync create the models and vendors listed above. Existing models are never overwritten without your selection.'
          )}
        </p>
      </div>
    </div>
  )

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className='flex max-h-[90vh] w-full flex-col gap-4 p-4 sm:max-w-2xl sm:p-6'
        initialFocus={!isMobile}
      >
        <DialogHeader className='flex-shrink-0 text-start'>
          <DialogTitle>{t('Sync Upstream Models')}</DialogTitle>
          <DialogDescription>
            {step === 'options'
              ? t('Synchronize models and vendors from an upstream source')
              : t('Review the changes before applying them')}
          </DialogDescription>
        </DialogHeader>

        {step === 'options' ? renderOptionsStep() : renderConfirmStep()}

        <DialogFooter className='flex-shrink-0 gap-2 sm:justify-end'>
          {step === 'options' ? (
            <>
              <Button
                variant='outline'
                onClick={() => onOpenChange(false)}
                disabled={isPreviewing}
              >
                {t('Cancel')}
              </Button>
              <Button onClick={handlePreview} disabled={isPreviewing}>
                {isPreviewing && (
                  <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                )}
                <RefreshCw className='mr-2 h-4 w-4' />
                {isPreviewing ? t('Loading...') : t('Preview Changes')}
              </Button>
            </>
          ) : (
            <>
              <Button
                variant='outline'
                onClick={() => setStep('options')}
                disabled={isSyncing}
              >
                <ArrowLeft className='mr-2 h-4 w-4' />
                {t('Back')}
              </Button>
              <Button
                onClick={handleConfirm}
                disabled={isSyncing || nothingToSync}
              >
                {isSyncing && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
                {isSyncing ? t('Importing...') : t('Confirm Import')}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
