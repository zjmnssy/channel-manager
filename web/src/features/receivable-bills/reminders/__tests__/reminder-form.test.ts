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
import { describe, expect, it } from 'vitest'

import {
  getReminderFormSchema,
  getRestartNotices,
  REMINDER_FORM_DEFAULTS,
  toReminderFormValues,
  toReminderPayload,
  type ReminderFormMode,
  type ReminderFormValues,
} from '../lib/reminder-form'
import type { ReceivableBillReminder } from '../types'

const t = ((key: string) => key) as TFunction
const schema = getReminderFormSchema(t, 'create')

const valid: ReminderFormValues = {
  ...REMINDER_FORM_DEFAULTS,
  name: 'Monthly check',
  site_id: '3',
  amount_enabled: true,
  amount_threshold: '1000.00',
  email_recipients: ['a@example.com'],
}

function issues(values: ReminderFormValues, mode: ReminderFormMode = 'create') {
  const result = getReminderFormSchema(t, mode).safeParse(values)
  if (result.success) return []
  return result.error.issues.map((issue) => ({
    path: issue.path.join('.'),
    message: issue.message,
  }))
}

describe('reminder form schema', () => {
  it('accepts an amount reminder with one email recipient', () => {
    expect(schema.safeParse(valid).success).toBe(true)
  })

  it('accepts a weekly cycle reminder that sends to a robot only', () => {
    const values = {
      ...valid,
      amount_enabled: false,
      amount_threshold: '',
      cycle_enabled: true,
      cycle_type: 'week' as const,
      cycle_days: [1, 7],
      email_recipients: [],
      wecom_robot_ids: ['7'],
    }
    expect(schema.safeParse(values).success).toBe(true)
  })

  it('rejects a blank or over-long name on the name field', () => {
    expect(issues({ ...valid, name: '   ' })).toEqual([
      { path: 'name', message: 'Reminder name is required' },
    ])
    expect(issues({ ...valid, name: '字'.repeat(65) })).toEqual([
      { path: 'name', message: 'Reminder name must not exceed 64 characters' },
    ])
    expect(schema.safeParse({ ...valid, name: '字'.repeat(64) }).success).toBe(
      true
    )
  })

  it('requires a site when creating but not when editing', () => {
    expect(issues({ ...valid, site_id: '' })).toEqual([
      { path: 'site_id', message: 'Select a site' },
    ])
    expect(issues({ ...valid, site_id: '' }, 'update')).toEqual([])
  })

  it('rejects when neither reminder kind is on', () => {
    expect(
      issues({ ...valid, amount_enabled: false, cycle_enabled: false })
    ).toEqual([
      {
        path: 'amount_enabled',
        message:
          'Enable at least one of the amount reminder and the cycle reminder',
      },
    ])
  })

  it.each(['', '0', '0.00', '-5', '1.234', 'abc', '100000000.01', '1e3'])(
    'rejects the amount threshold %j',
    (threshold) => {
      expect(issues({ ...valid, amount_threshold: threshold })).toEqual([
        {
          path: 'amount_threshold',
          message:
            'Amount threshold must be above 0 and at most 100000000, with up to 2 decimal places',
        },
      ])
    }
  )

  it.each(['0.01', '1000', '1000.5', '100000000', ' 12.30 '])(
    'accepts the amount threshold %j',
    (threshold) => {
      expect(
        schema.safeParse({ ...valid, amount_threshold: threshold }).success
      ).toBe(true)
    }
  )

  it('ignores the threshold while the amount reminder is off', () => {
    const values = {
      ...valid,
      amount_enabled: false,
      amount_threshold: 'garbage',
      cycle_enabled: true,
      cycle_days: [1],
    }
    expect(schema.safeParse(values).success).toBe(true)
  })

  it('rejects a cycle reminder with no day selected', () => {
    const values = { ...valid, cycle_enabled: true, cycle_days: [] }
    expect(issues(values)).toEqual([
      { path: 'cycle_days', message: 'Select at least one reminder day' },
    ])
  })

  it('rejects a day outside the range of the cycle type', () => {
    const week = { ...valid, cycle_enabled: true, cycle_days: [8] }
    expect(issues(week)).toEqual([
      { path: 'cycle_days', message: 'Reminder day is out of range' },
    ])
    const month = {
      ...valid,
      cycle_enabled: true,
      cycle_type: 'month' as const,
      cycle_days: [31],
    }
    expect(schema.safeParse(month).success).toBe(true)
    expect(
      issues({ ...month, cycle_days: [32] }).map((issue) => issue.path)
    ).toEqual(['cycle_days'])
  })

  it('rejects when no channel is chosen', () => {
    expect(issues({ ...valid, email_recipients: [] })).toEqual([
      {
        path: 'email_recipients',
        message: 'Select at least one notification channel',
      },
    ])
  })

  it('rejects two addresses that differ only in case, as the server would keep one', () => {
    expect(
      issues({ ...valid, email_recipients: ['A@x.com', 'a@x.com'] })
    ).toEqual([
      { path: 'email_recipients', message: 'Email addresses must not repeat' },
    ])
  })

  it('rejects an invalid email address and more than 20 recipients', () => {
    expect(
      issues({ ...valid, email_recipients: ['a@example.com', 'not-an-email'] })
    ).toEqual([
      { path: 'email_recipients', message: 'Email address is invalid' },
    ])
    const many = Array.from({ length: 21 }, (_, i) => `u${i}@example.com`)
    expect(issues({ ...valid, email_recipients: many })).toEqual([
      {
        path: 'email_recipients',
        message: 'At most 20 email recipients are allowed',
      },
    ])
    expect(
      schema.safeParse({ ...valid, email_recipients: many.slice(0, 20) })
        .success
    ).toBe(true)
  })

  it('rejects an unknown combine mode on the combine mode field', () => {
    const unknown = 'both' as unknown as ReminderFormValues['combine_mode']
    expect(issues({ ...valid, combine_mode: unknown })).toEqual([
      {
        path: 'combine_mode',
        message: 'Combine mode must be concurrent or exclusive',
      },
    ])
  })
})

const stored: ReceivableBillReminder = {
  id: 5,
  site_id: 3,
  name: 'Monthly check',
  site_name: 'Site A',
  site_deleted: false,
  site_disabled: false,
  amount_enabled: true,
  amount_threshold: '1000',
  cycle_enabled: true,
  cycle_type: 'month',
  cycle_days: [1, 15],
  combine_mode: 'exclusive',
  email_recipients: ['a@example.com', 'b@example.com'],
  wecom_robot_ids: [7, 8],
  enabled: true,
  last_notified_at: 0,
  last_notify_kind: '',
  last_notify_status: '',
  last_notify_detail: null,
  amount_progress: null,
  created_time: 1,
  updated_time: 1,
}

describe('toReminderFormValues', () => {
  it('fills the recipients and robots of a stored reminder', () => {
    expect(toReminderFormValues(stored)).toEqual({
      name: 'Monthly check',
      site_id: '3',
      amount_enabled: true,
      amount_threshold: '1000',
      cycle_enabled: true,
      cycle_type: 'month',
      cycle_days: [1, 15],
      combine_mode: 'exclusive',
      email_recipients: ['a@example.com', 'b@example.com'],
      wecom_robot_ids: ['7', '8'],
      enabled: true,
    })
  })

  it('falls back to the defaults for the parts a stored reminder leaves off', () => {
    const values = toReminderFormValues({
      ...stored,
      cycle_enabled: false,
      cycle_type: '',
      cycle_days: [],
      amount_enabled: false,
      amount_threshold: '',
    })
    expect(values.cycle_type).toBe('week')
    expect(values.cycle_days).toEqual([])
    expect(values.amount_threshold).toBe('')
  })
})

describe('toReminderPayload', () => {
  it('sends trimmed values, numeric ids and the enabled flag when creating', () => {
    expect(
      toReminderPayload(
        {
          ...valid,
          name: ' Monthly check ',
          amount_threshold: ' 1000.00 ',
          email_recipients: [' a@example.com '],
          wecom_robot_ids: ['7'],
        },
        'create'
      )
    ).toEqual({
      name: 'Monthly check',
      site_id: 3,
      amount_enabled: true,
      amount_threshold: '1000.00',
      cycle_enabled: false,
      cycle_type: '',
      cycle_days: [],
      combine_mode: 'concurrent',
      email_recipients: ['a@example.com'],
      wecom_robot_ids: [7],
      enabled: true,
    })
  })

  it('leaves out what a switched-off reminder kind cannot use, and the enabled flag when editing', () => {
    const payload = toReminderPayload(
      {
        ...valid,
        amount_enabled: false,
        amount_threshold: '55',
        cycle_enabled: true,
        cycle_type: 'week',
        cycle_days: [1, 3],
        combine_mode: 'exclusive',
      },
      'update'
    )
    expect(payload.amount_threshold).toBe('')
    expect(payload.cycle_days).toEqual([1, 3])
    expect(payload.combine_mode).toBe('concurrent')
    expect('enabled' in payload).toBe(false)
  })
})

describe('getRestartNotices', () => {
  const same = toReminderFormValues(stored)
  const none = { amount: false, cycleTurnedOn: false, cycleRescheduled: false }

  it('shows nothing when the cursors stay where they are', () => {
    expect(getRestartNotices(stored, same)).toEqual(none)
    expect(
      getRestartNotices(stored, { ...same, amount_threshold: '1000.00' })
    ).toEqual(none)
    expect(getRestartNotices(stored, { ...same, cycle_days: [15, 1] })).toEqual(
      none
    )
  })

  it('flags the amount total when the threshold changes or the amount reminder is turned on', () => {
    expect(
      getRestartNotices(stored, { ...same, amount_threshold: '2000' }).amount
    ).toBe(true)
    const off = { ...stored, amount_enabled: false, amount_threshold: '' }
    expect(getRestartNotices(off, same).amount).toBe(true)
  })

  it('flags a cycle turned on as counting from the latest reminder day', () => {
    const off = { ...stored, cycle_enabled: false, cycle_type: '' as const }
    expect(getRestartNotices(off, same)).toEqual({
      ...none,
      cycleTurnedOn: true,
    })
  })

  it('flags new days or a new type of a cycle that stays on as carrying on, not restarting', () => {
    const rescheduled = { ...none, cycleRescheduled: true }
    expect(getRestartNotices(stored, { ...same, cycle_days: [1] })).toEqual(
      rescheduled
    )
    expect(getRestartNotices(stored, { ...same, cycle_type: 'week' })).toEqual(
      rescheduled
    )
  })

  it('flags nothing for a reminder kind that is switched off in the form', () => {
    expect(
      getRestartNotices(stored, {
        ...same,
        amount_enabled: false,
        cycle_enabled: false,
      })
    ).toEqual(none)
  })
})
