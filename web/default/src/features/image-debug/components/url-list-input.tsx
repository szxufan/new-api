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
import { useState, type KeyboardEvent } from 'react'
import { PlusIcon, XIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

interface UrlListInputProps {
  id: string
  label: string
  /** label 下方的格式与数量说明（已翻译） */
  hint?: string
  value: string[]
  onChange: (urls: string[]) => void
  max: number
  /** 允许的地址前缀（不区分大小写） */
  allowedSchemes: readonly string[]
  placeholder?: string
  disabled?: boolean
}

/**
 * 地址列表输入：回车 / 失焦 / 按钮添加，去重并按 max 截断，前缀不在
 * allowedSchemes 内时给出错误提示。每项独占一行并截断显示——上游返回的
 * 带签名地址常长达数百字符，放进 TagInput 的徽标会撑破容器。
 */
export function UrlListInput({
  id,
  label,
  hint,
  value,
  onChange,
  max,
  allowedSchemes,
  placeholder,
  disabled = false,
}: UrlListInputProps) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState('')
  const [invalid, setInvalid] = useState(false)

  const addDraft = () => {
    if (disabled) return
    const url = draft.trim()
    if (!url) return
    const lower = url.toLowerCase()
    if (!allowedSchemes.some((scheme) => lower.startsWith(scheme))) {
      setInvalid(true)
      return
    }
    setInvalid(false)
    setDraft('')
    // 重复地址与超出上限的条目直接忽略
    if (value.includes(url) || value.length >= max) {
      return
    }
    onChange([...value, url])
  }

  const handleKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      addDraft()
    }
  }

  return (
    <div className='space-y-2'>
      <Label htmlFor={id}>{label}</Label>
      {hint && <p className='text-muted-foreground text-xs'>{hint}</p>}
      <div className='flex gap-2'>
        <Input
          id={id}
          type='text'
          inputMode='url'
          value={draft}
          onChange={(e) => {
            setDraft(e.target.value)
            if (invalid) setInvalid(false)
          }}
          onKeyDown={handleKeyDown}
          onBlur={addDraft}
          placeholder={placeholder}
          aria-invalid={invalid || undefined}
          disabled={disabled}
        />
        <Button
          type='button'
          variant='outline'
          onClick={addDraft}
          disabled={disabled || !draft.trim()}
        >
          <PlusIcon className='size-4' aria-hidden='true' />
          {t('Add')}
        </Button>
      </div>
      {value.length > 0 && (
        <ul className='space-y-1'>
          {value.map((url) => (
            <li key={url} className='flex items-center gap-2 text-xs'>
              <span className='min-w-0 flex-1 truncate' title={url}>
                {url}
              </span>
              {!disabled && (
                <button
                  type='button'
                  onClick={() => onChange(value.filter((item) => item !== url))}
                  className='text-muted-foreground hover:text-destructive shrink-0'
                  aria-label={t('Remove')}
                >
                  <XIcon className='size-3.5' aria-hidden='true' />
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {invalid && (
        <p className='text-destructive text-xs'>{t('Enter a valid URL.')}</p>
      )}
    </div>
  )
}
