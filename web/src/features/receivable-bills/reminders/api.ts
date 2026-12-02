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
import { api } from '@/lib/api'

import { REMINDER_TEST_TIMEOUT_MS } from './constants'
import type {
  ApiResponse,
  ReceivableBillReminder,
  ReminderChannelResult,
  ReminderPayload,
} from './types'

const BASE = '/api/receivable_bill/reminders'

export async function listReminders(): Promise<
  ApiResponse<ReceivableBillReminder[]>
> {
  const res = await api.get(BASE)
  return res.data
}

export async function createReminder(
  payload: ReminderPayload
): Promise<ApiResponse<ReceivableBillReminder>> {
  const res = await api.post(BASE, payload)
  return res.data
}

export async function updateReminder(
  id: number,
  payload: ReminderPayload
): Promise<ApiResponse<ReceivableBillReminder>> {
  const res = await api.put(`${BASE}/${id}`, payload)
  return res.data
}

export async function deleteReminder(id: number): Promise<ApiResponse<null>> {
  const res = await api.delete(`${BASE}/${id}`)
  return res.data
}

export async function setReminderEnabled(
  id: number,
  enabled: boolean
): Promise<ApiResponse<ReceivableBillReminder>> {
  const res = await api.post(`${BASE}/${id}/enabled`, { enabled })
  return res.data
}

export async function testReminder(
  id: number
): Promise<ApiResponse<ReminderChannelResult[]>> {
  const res = await api.post(`${BASE}/${id}/test`, undefined, {
    timeout: REMINDER_TEST_TIMEOUT_MS,
  })
  return res.data
}
