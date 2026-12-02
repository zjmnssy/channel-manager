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
import type { StatusVariant } from '@/components/status-badge'

import type {
  ReminderCombineMode,
  ReminderNotifyKind,
  ReminderNotifyStatus,
} from './types'

export const REMINDERS_QUERY_KEY = ['receivable-bills', 'reminders'] as const

/** A test send can wait out the WeCom rate limit (3 tries of about 60 s each). */
export const REMINDER_TEST_TIMEOUT_MS = 300_000

export const SUCCESS_MESSAGES = {
  REMINDER_CREATED: 'Reminder created successfully',
  REMINDER_UPDATED: 'Reminder updated successfully',
  REMINDER_DELETED: 'Reminder deleted successfully',
  REMINDER_ENABLED: 'Reminder enabled',
  REMINDER_DISABLED: 'Reminder disabled',
  TEST_SENT: 'Test notice sent',
} as const

/** Days offered for a monthly reminder. */
export const MONTH_DAYS = Array.from({ length: 31 }, (_, i) => i + 1)

export const WEEKDAY_LABEL_KEYS = [
  'Mon',
  'Tue',
  'Wed',
  'Thu',
  'Fri',
  'Sat',
  'Sun',
] as const

export const COMBINE_MODE_LABEL_KEYS: Record<ReminderCombineMode, string> = {
  concurrent: 'Concurrent',
  exclusive: 'Exclusive',
}

export const NOTIFY_KIND_LABEL_KEYS: Record<ReminderNotifyKind, string> = {
  amount: 'Amount reminder',
  cycle: 'Cycle reminder',
  cycle_skipped: 'Cycle reminder skipped',
}

export const NOTIFY_STATUS_DISPLAY: Record<
  ReminderNotifyStatus,
  { labelKey: string; variant: StatusVariant }
> = {
  success: { labelKey: 'Success', variant: 'success' },
  partial: { labelKey: 'Partially failed', variant: 'warning' },
  failed: { labelKey: 'Failed', variant: 'danger' },
  skipped: { labelKey: 'Skipped', variant: 'neutral' },
}
