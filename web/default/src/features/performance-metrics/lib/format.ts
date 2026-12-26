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
import type { TFunction } from 'i18next'

export function formatThroughput(tps: number): string {
  if (!Number.isFinite(tps) || tps <= 0) return '—'
  if (tps >= 1_000) return `${(tps / 1_000).toFixed(1)}K t/s`
  return `${tps.toFixed(tps < 10 ? 2 : 1)} t/s`
}

export function formatLatency(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '—'
  if (ms >= 1_000) return `${(ms / 1_000).toFixed(2)}s`
  return `${Math.round(ms)}ms`
}

export function formatUptimePct(pct: number): string {
  if (!Number.isFinite(pct)) return '—'
  return `${pct.toFixed(2)}%`
}

export function formatRequestCount(count: number): string {
  if (!Number.isFinite(count) || count < 0) return '—'
  if (count >= 1_000_000) return `${(count / 1_000_000).toFixed(1)}M`
  if (count >= 1_000) return `${(count / 1_000).toFixed(1)}K`
  return String(count)
}

// Formats a statistics window length as a localized compact duration, e.g.
// "45 min" / "3.2 h". Returns an empty string for invalid input so callers
// can fall back gracefully. Uses unit abbreviations and `value` (not `count`)
// so values like 1 or 3.2 never need plural-suffix lookups.
export function formatWindow(seconds: number, t: TFunction): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return ''
  // Rounding can turn a sub-hour value (e.g. 3599s) into 60 minutes, so the
  // minute branch is capped at 59 and the rest falls through to hours.
  const minutes = Math.max(1, Math.round(seconds / 60))
  if (minutes < 60) {
    return t('{{value}} min', { value: minutes })
  }
  const hours = seconds / 3600
  const value = hours < 10 ? Math.round(hours * 10) / 10 : Math.round(hours)
  return t('{{value}} h', { value })
}
