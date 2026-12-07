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
export type ReminderCycleType = 'week' | 'month'

export type ReminderCombineMode = 'concurrent' | 'exclusive'

export type ReminderNotifyKind = 'amount' | 'cycle' | 'cycle_skipped'

export type ReminderNotifyStatus = 'success' | 'partial' | 'failed' | 'skipped'

export type ReminderChannel = 'email' | 'wecom' | 'none'

export type ReminderMessage = { key: string; params?: Record<string, unknown> }

/** How one channel of one notice ended; a test send returns the same shape. */
export type ReminderChannelResult = {
  channel: ReminderChannel
  robot_id?: number
  recipients?: number
  status: 'success' | 'failed'
  error?: ReminderMessage
}

export type ReminderAmountProgress = {
  quota: number
  /** US dollars before discount, 6 decimals */
  amount: string
  /** Unix seconds of the hour the total counts from */
  from_hour: number
  /** Unix seconds of the first hour not counted */
  checked_end: number
  /** False while an hour is still being synced or has failed */
  complete: boolean
}

export type ReceivableBillReminder = {
  id: number
  site_id: number
  name: string
  site_name: string
  site_deleted: boolean
  site_disabled: boolean
  amount_enabled: boolean
  /** US dollars; empty when the amount reminder has no threshold */
  amount_threshold: string
  cycle_enabled: boolean
  cycle_type: ReminderCycleType | ''
  /** Weekdays 1-7 (1 = Monday) for week, days 1-31 for month */
  cycle_days: number[]
  combine_mode: ReminderCombineMode
  email_recipients: string[]
  wecom_robot_ids: number[]
  enabled: boolean
  /** Unix seconds; 0 when nothing has been sent yet */
  last_notified_at: number
  last_notify_kind: ReminderNotifyKind | ''
  last_notify_status: ReminderNotifyStatus | ''
  last_notify_detail: ReminderChannelResult[] | null
  amount_progress: ReminderAmountProgress | null
  created_time: number
  updated_time: number
}

export type ReminderPayload = {
  name: string
  site_id: number
  amount_enabled: boolean
  /** US dollars; empty when the amount reminder is off */
  amount_threshold: string
  cycle_enabled: boolean
  cycle_type: ReminderCycleType | ''
  cycle_days: number[]
  combine_mode: ReminderCombineMode
  email_recipients: string[]
  wecom_robot_ids: number[]
  /** Left out when editing: the switch in the list changes it */
  enabled?: boolean
}

export type ApiResponse<T> = {
  success: boolean
  message?: string
  message_key?: string
  message_params?: Record<string, unknown>
  field?: string
  data?: T
}
