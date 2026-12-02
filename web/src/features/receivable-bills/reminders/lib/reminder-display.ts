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

import { formatTimestampToDate } from '@/lib/format'

import { WEEKDAY_LABEL_KEYS } from '../constants'
import type {
  ReceivableBillReminder,
  ReminderChannelResult,
  ReminderCycleType,
} from '../types'

export const EMPTY = '—'

/**
 * A dollar amount with a fixed number of decimals. The threshold is shown with 2
 * and the accumulated total with 6, as the daily bills and the exports show them.
 */
export function formatAmount(
  value: string,
  digits: number,
  locale?: string
): string {
  const number = Number(value)
  if (value === '' || Number.isNaN(number)) return value
  return new Intl.NumberFormat(locale, {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }).format(number)
}

export function describeCycle(
  t: TFunction,
  cycleType: ReminderCycleType | '',
  days: number[]
): string {
  if (days.length === 0) return EMPTY
  if (cycleType === 'week') {
    const names = days.map((day) =>
      t(WEEKDAY_LABEL_KEYS[day - 1] ?? String(day))
    )
    return t('Every week on {{days}}', { days: names.join(t('、')) })
  }
  if (cycleType === 'month') {
    return t('Every month on day {{days}}', { days: days.join(t('、')) })
  }
  return EMPTY
}

/** The channels of a reminder: how many emails, then the names of the robots. */
export function describeChannels(
  t: TFunction,
  emails: string[],
  robotNames: string[]
): string {
  const parts: string[] = []
  if (emails.length > 0) {
    parts.push(t('Email ({{count}})', { count: emails.length }))
  }
  parts.push(...robotNames)
  return parts.length > 0 ? parts.join(t('、')) : EMPTY
}

/** The threshold with how far the total has got, and the hour it counts up to. */
export function describeAmountProgress(
  t: TFunction,
  reminder: ReceivableBillReminder,
  locale?: string
): string {
  if (!reminder.amount_enabled || reminder.amount_threshold === '') {
    return EMPTY
  }
  const threshold = `$${formatAmount(reminder.amount_threshold, 2, locale)}`
  const progress = reminder.amount_progress
  if (!progress) return threshold

  const values = {
    threshold,
    amount: `$${formatAmount(progress.amount, 6, locale)}`,
    time: formatTimestampToDate(progress.checked_end),
  }
  if (progress.complete) {
    return t(
      '{{threshold}} (accumulated {{amount}}, counted up to {{time}})',
      values
    )
  }
  return t(
    '{{threshold}} (accumulated {{amount}}, counted up to {{time}}, later hours not synced yet)',
    values
  )
}

/**
 * One channel of a notice, to show on a line. The key tells the channels apart:
 * two robots may share a name and fail for the same reason, so the text cannot.
 */
export type ChannelResultLine = { key: string; ok: boolean; text: string }

/** One line per channel of a notice or a test: its name, and the reason when it failed. */
export function describeChannelResults(
  t: TFunction,
  results: ReminderChannelResult[],
  robotNames: ReadonlyMap<number, string>
): ChannelResultLine[] {
  return results.map((result) => {
    // A notice has one result per channel, and one per robot of the WeCom one.
    const key = `${result.channel}-${result.robot_id ?? 0}`
    let label = t('No channel')
    if (result.channel === 'email') {
      label = t('Email')
    } else if (result.channel === 'wecom') {
      const id = result.robot_id ?? 0
      label = robotNames.get(id) ?? t('Robot #{{id}}', { id })
    }
    if (result.status === 'success') return { key, ok: true, text: label }
    const reason = result.error
      ? t(result.error.key, result.error.params)
      : t('Failed')
    return { key, ok: false, text: `${label}: ${reason}` }
  })
}
