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

import type { ApiResponse, WecomRobot, WecomRobotPayload } from './types'

export async function getWecomRobots(): Promise<ApiResponse<WecomRobot[]>> {
  const res = await api.get('/api/wecom_robot/')
  return res.data
}

export async function createWecomRobot(
  payload: WecomRobotPayload
): Promise<ApiResponse<WecomRobot>> {
  const res = await api.post('/api/wecom_robot/', payload)
  return res.data
}

export async function updateWecomRobot(
  id: number,
  payload: WecomRobotPayload
): Promise<ApiResponse<WecomRobot>> {
  const res = await api.put(`/api/wecom_robot/${id}`, payload)
  return res.data
}

export async function deleteWecomRobot(id: number): Promise<ApiResponse<null>> {
  const res = await api.delete(`/api/wecom_robot/${id}`)
  return res.data
}

export async function testWecomRobot(id: number): Promise<ApiResponse<null>> {
  const res = await api.post(`/api/wecom_robot/${id}/test`)
  return res.data
}
