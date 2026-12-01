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
export type WecomRobotLanguage = 'zh-CN' | 'zh-TW' | 'en'

export type WecomRobotSendStatus = '' | 'success' | 'failed'

export interface WecomRobotError {
  key: string
  params?: Record<string, unknown>
}

export interface WecomRobot {
  id: number
  name: string
  webhook_url_masked: string
  language: WecomRobotLanguage
  enabled: boolean
  /** Unix seconds; 0 when nothing has been sent yet */
  last_sent_at: number
  last_send_status: WecomRobotSendStatus
  last_error: WecomRobotError | null
  created_time: number
  updated_time: number
}

export interface WecomRobotPayload {
  name: string
  /** Left out when editing to keep the stored address */
  webhook_url?: string
  language: WecomRobotLanguage
  enabled: boolean
}

export interface ApiResponse<T> {
  success: boolean
  message?: string
  message_key?: string
  field?: string
  data?: T
}
