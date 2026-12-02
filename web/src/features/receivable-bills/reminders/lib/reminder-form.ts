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
import { z } from 'zod'

import { isValidEmail } from '@/features/auth/lib/validation'

import type {
  ReceivableBillReminder,
  ReminderCombineMode,
  ReminderCycleType,
  ReminderPayload,
} from '../types'

export type ReminderFormMode = 'create' | 'update'

export const REMINDER_NAME_MAX_LENGTH = 64
export const REMINDER_EMAIL_MAX_RECIPIENTS = 20
const THRESHOLD_MAX_USD = 100_000_000
const CYCLE_MAX_DAY: Record<ReminderCycleType, number> = {
  week: 7,
  month: 31,
}

// A positive amount with at most 2 decimals, like the backend's decimal check.
const THRESHOLD_PATTERN = /^\d+(\.\d{1,2})?$/

// Counted in code points, matching the backend's per-character limit.
const charCount = (value: string) => [...value].length

const compareNumbers = (a: number, b: number) => a - b

export function getReminderFormSchema(t: TFunction, mode: ReminderFormMode) {
  return z
    .object({
      name: z.string(),
      // The select value; edit mode keeps the stored site, which cannot change.
      site_id: z.string(),
      amount_enabled: z.boolean(),
      amount_threshold: z.string(),
      cycle_enabled: z.boolean(),
      cycle_type: z.enum(['week', 'month'], {
        message: t('Cycle type must be week or month'),
      }),
      cycle_days: z.array(z.number()),
      combine_mode: z.enum(['concurrent', 'exclusive'], {
        message: t('Combine mode must be concurrent or exclusive'),
      }),
      email_recipients: z.array(z.string()),
      // MultiSelect values are strings.
      wecom_robot_ids: z.array(z.string()),
      enabled: z.boolean(),
    })
    .superRefine((values, ctx) => {
      const fail = (path: string, message: string) =>
        ctx.addIssue({ code: 'custom', path: [path], message })

      const name = values.name.trim()
      if (name === '') fail('name', t('Reminder name is required'))
      else if (charCount(name) > REMINDER_NAME_MAX_LENGTH) {
        fail('name', t('Reminder name must not exceed 64 characters'))
      }

      if (mode === 'create' && values.site_id === '') {
        fail('site_id', t('Select a site'))
      }

      if (!values.amount_enabled && !values.cycle_enabled) {
        fail(
          'amount_enabled',
          t('Enable at least one of the amount reminder and the cycle reminder')
        )
      }

      if (values.amount_enabled) {
        const threshold = values.amount_threshold.trim()
        const amount = Number(threshold)
        if (
          !THRESHOLD_PATTERN.test(threshold) ||
          amount <= 0 ||
          amount > THRESHOLD_MAX_USD
        ) {
          fail(
            'amount_threshold',
            t(
              'Amount threshold must be above 0 and at most 100000000, with up to 2 decimal places'
            )
          )
        }
      }

      if (values.cycle_enabled) {
        const maxDay = CYCLE_MAX_DAY[values.cycle_type]
        if (values.cycle_days.length === 0) {
          fail('cycle_days', t('Select at least one reminder day'))
        } else if (
          values.cycle_days.some(
            (day) => !Number.isInteger(day) || day < 1 || day > maxDay
          )
        ) {
          fail('cycle_days', t('Reminder day is out of range'))
        }
      }

      const emails = values.email_recipients.map((email) => email.trim())
      if (!emails.every(isValidEmail)) {
        fail('email_recipients', t('Email address is invalid'))
      } else if (
        // The server keeps one of two addresses that differ only in case.
        new Set(emails.map((email) => email.toLowerCase())).size !==
        emails.length
      ) {
        fail('email_recipients', t('Email addresses must not repeat'))
      } else if (emails.length > REMINDER_EMAIL_MAX_RECIPIENTS) {
        fail('email_recipients', t('At most 20 email recipients are allowed'))
      } else if (emails.length === 0 && values.wecom_robot_ids.length === 0) {
        fail('email_recipients', t('Select at least one notification channel'))
      }
    })
}

export type ReminderFormValues = z.infer<
  ReturnType<typeof getReminderFormSchema>
>

export const REMINDER_FORM_DEFAULTS: ReminderFormValues = {
  name: '',
  site_id: '',
  amount_enabled: false,
  amount_threshold: '',
  cycle_enabled: false,
  cycle_type: 'week',
  cycle_days: [],
  combine_mode: 'concurrent',
  email_recipients: [],
  wecom_robot_ids: [],
  enabled: true,
}

/** Every field the server can name in a validation error. */
export function isReminderFormField(
  value: unknown
): value is keyof ReminderFormValues {
  return (
    typeof value === 'string' && Object.hasOwn(REMINDER_FORM_DEFAULTS, value)
  )
}

export function toReminderFormValues(
  reminder: ReceivableBillReminder
): ReminderFormValues {
  return {
    name: reminder.name,
    site_id: String(reminder.site_id),
    amount_enabled: reminder.amount_enabled,
    amount_threshold: reminder.amount_threshold,
    cycle_enabled: reminder.cycle_enabled,
    cycle_type: reminder.cycle_type === '' ? 'week' : reminder.cycle_type,
    cycle_days: reminder.cycle_days,
    combine_mode: reminder.combine_mode,
    email_recipients: reminder.email_recipients,
    wecom_robot_ids: reminder.wecom_robot_ids.map(String),
    enabled: reminder.enabled,
  }
}

export function toReminderPayload(
  values: ReminderFormValues,
  mode: ReminderFormMode
): ReminderPayload {
  const both = values.amount_enabled && values.cycle_enabled
  const combineMode: ReminderCombineMode = both
    ? values.combine_mode
    : 'concurrent'
  const payload: ReminderPayload = {
    name: values.name.trim(),
    site_id: Number(values.site_id),
    amount_enabled: values.amount_enabled,
    amount_threshold: values.amount_enabled
      ? values.amount_threshold.trim()
      : '',
    cycle_enabled: values.cycle_enabled,
    cycle_type: values.cycle_enabled ? values.cycle_type : '',
    cycle_days: values.cycle_enabled
      ? [...values.cycle_days].sort(compareNumbers)
      : [],
    combine_mode: combineMode,
    email_recipients: values.email_recipients.map((email) => email.trim()),
    wecom_robot_ids: values.wecom_robot_ids.map(Number),
  }
  // The server ignores it when editing; the switch in the list changes it.
  if (mode === 'create') payload.enabled = values.enabled
  return payload
}

export type RestartNotices = {
  /** The amount reminder is turned on or its threshold changes: the total restarts. */
  amount: boolean
  /** The cycle reminder is turned on: it counts from the latest reminder day. */
  cycleTurnedOn: boolean
  /**
   * The cycle reminder stays on with other days: nothing restarts, and the next
   * notice runs on from the last one.
   */
  cycleRescheduled: boolean
}

/**
 * What saving an edit does to the running totals, as the server decides it.
 * The amount total restarts when the amount reminder is turned on or its
 * threshold changes. The cycle starts from the latest reminder day when it is
 * turned on; when it stays on and only its type or days change, it carries on
 * from the last notice instead, so no day is sent twice or left out.
 */
export function getRestartNotices(
  stored: ReceivableBillReminder,
  values: ReminderFormValues
): RestartNotices {
  const amount =
    values.amount_enabled &&
    (!stored.amount_enabled ||
      Number(values.amount_threshold.trim()) !==
        Number(stored.amount_threshold))

  const storedDays = [...stored.cycle_days].sort(compareNumbers)
  const days = [...values.cycle_days].sort(compareNumbers)
  const cycleTurnedOn = values.cycle_enabled && !stored.cycle_enabled
  const cycleRescheduled =
    values.cycle_enabled &&
    stored.cycle_enabled &&
    (stored.cycle_type !== values.cycle_type ||
      storedDays.join(',') !== days.join(','))

  return { amount, cycleTurnedOn, cycleRescheduled }
}
