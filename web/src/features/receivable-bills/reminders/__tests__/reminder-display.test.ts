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
import { createInstance } from 'i18next'
import { beforeAll, describe, expect, it } from 'vitest'

import {
  describeAmountProgress,
  describeChannelResults,
  describeChannels,
  describeCycle,
  formatAmount,
} from '../lib/reminder-display'
import type { ReceivableBillReminder } from '../types'

const zh = {
  '、': '、',
  Mon: '一',
  Tue: '二',
  Wed: '三',
  Thu: '四',
  'Every week on {{days}}': '每周{{days}}',
  'Every month on day {{days}}': '每月 {{days}} 号',
  'Email ({{count}})': '邮件 {{count}} 个',
  '{{threshold}} (accumulated {{amount}}, counted up to {{time}})':
    '{{threshold}}（已累计 {{amount}}，计至 {{time}}）',
  '{{threshold}} (accumulated {{amount}}, counted up to {{time}}, later hours not synced yet)':
    '{{threshold}}（已累计 {{amount}}，计至 {{time}}，之后的小时尚未同步）',
}

let t: ReturnType<ReturnType<typeof createInstance>['getFixedT']>

beforeAll(async () => {
  const i18n = createInstance()
  await i18n.init({
    lng: 'zh',
    resources: { zh: { translation: zh } },
    initAsync: false,
  })
  t = i18n.getFixedT('zh')
})

function reminder(
  progress: ReceivableBillReminder['amount_progress']
): ReceivableBillReminder {
  return {
    id: 1,
    site_id: 2,
    name: 'r',
    site_name: 'A',
    site_deleted: false,
    site_disabled: false,
    amount_enabled: true,
    amount_threshold: '1000',
    cycle_enabled: false,
    cycle_type: '',
    cycle_days: [],
    combine_mode: 'concurrent',
    email_recipients: [],
    wecom_robot_ids: [],
    enabled: true,
    last_notified_at: 0,
    last_notify_kind: '',
    last_notify_status: '',
    last_notify_detail: null,
    amount_progress: progress,
    created_time: 1,
    updated_time: 1,
  }
}

describe('describeCycle', () => {
  it('lists the weekdays of a weekly cycle', () => {
    expect(describeCycle(t, 'week', [1, 4])).toBe('每周一、四')
  })

  it('lists the days of a monthly cycle', () => {
    expect(describeCycle(t, 'month', [1, 15])).toBe('每月 1、15 号')
  })

  it('shows a dash when there is no cycle', () => {
    expect(describeCycle(t, '', [])).toBe('—')
    expect(describeCycle(t, 'week', [])).toBe('—')
  })
})

describe('describeChannels', () => {
  it('counts the emails and names the robots', () => {
    expect(describeChannels(t, ['a@x.com', 'b@x.com'], ['Finance group'])).toBe(
      '邮件 2 个、Finance group'
    )
  })

  it('shows a dash when there is no channel', () => {
    expect(describeChannels(t, [], [])).toBe('—')
  })
})

describe('formatAmount', () => {
  it('pads to the digits asked and groups the integer part', () => {
    expect(formatAmount('1000', 2, 'en')).toBe('1,000.00')
    expect(formatAmount('350.123456', 6, 'en')).toBe('350.123456')
  })

  it('cuts nothing off a six decimal total shown with six digits', () => {
    expect(formatAmount('0.000001', 6, 'en')).toBe('0.000001')
  })
})

describe('describeAmountProgress', () => {
  it('shows the threshold with two decimals and the total with six', () => {
    const text = describeAmountProgress(
      t,
      reminder({
        quota: 175060000,
        amount: '350.120000',
        from_hour: 1764547200,
        checked_end: 1764576000,
        complete: true,
      }),
      'en'
    )
    expect(text).toContain('$1,000.00')
    expect(text).toContain('$350.120000')
    expect(text).toMatch(
      /^\$1,000\.00（已累计 \$350\.120000，计至 \d{4}-\d\d-\d\d \d\d:00:00）$/
    )
  })

  it('says so when later hours are not synced yet', () => {
    const text = describeAmountProgress(
      t,
      reminder({
        quota: 1,
        amount: '0.000002',
        from_hour: 1764547200,
        checked_end: 1764576000,
        complete: false,
      }),
      'en'
    )
    expect(text).toContain('之后的小时尚未同步')
  })

  it('shows only the threshold when there is no progress to show', () => {
    expect(describeAmountProgress(t, reminder(null), 'en')).toBe('$1,000.00')
  })

  it('shows a dash when the amount reminder is off', () => {
    const off = { ...reminder(null), amount_enabled: false }
    expect(describeAmountProgress(t, off, 'en')).toBe('—')
  })
})

describe('describeChannelResults', () => {
  it('names each failed channel with its reason', () => {
    const lines = describeChannelResults(
      t,
      [
        { channel: 'email', recipients: 2, status: 'success' },
        {
          channel: 'wecom',
          robot_id: 7,
          status: 'failed',
          error: { key: 'The robot is disabled' },
        },
      ],
      new Map([[7, 'Finance group']])
    )
    expect(lines.map((line) => ({ ok: line.ok, text: line.text }))).toEqual([
      { ok: true, text: 'Email' },
      { ok: false, text: 'Finance group: The robot is disabled' },
    ])
  })

  it('keeps two robots of the same name failing for the same reason apart', () => {
    const failed = { key: 'The robot is disabled' }
    const lines = describeChannelResults(
      t,
      [
        { channel: 'wecom', robot_id: 7, status: 'failed', error: failed },
        { channel: 'wecom', robot_id: 8, status: 'failed', error: failed },
      ],
      new Map([
        [7, 'Finance group'],
        [8, 'Finance group'],
      ])
    )
    expect(lines.map((line) => line.text)).toEqual([
      'Finance group: The robot is disabled',
      'Finance group: The robot is disabled',
    ])
    expect(new Set(lines.map((line) => line.key)).size).toBe(2)
  })
})
