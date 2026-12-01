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

import type {
  WecomRobot,
  WecomRobotLanguage,
  WecomRobotPayload,
} from '../types'

export type WecomRobotFormMode = 'create' | 'update'

export interface WecomRobotFormValues {
  name: string
  webhook_url: string
  language: WecomRobotLanguage
  enabled: boolean
}

export const WECOM_ROBOT_FORM_DEFAULTS: WecomRobotFormValues = {
  name: '',
  webhook_url: '',
  language: 'zh-CN',
  enabled: true,
}

const NAME_MAX_LENGTH = 64

// Counted in code points, matching the backend's per-character limit.
const charCount = (value: string) => [...value].length

/** Same rules as the backend's ParseWecomWebhookKey. */
function isWecomWebhookUrl(value: string): boolean {
  let url: URL
  try {
    url = new URL(value)
  } catch {
    return false
  }
  return (
    url.protocol === 'https:' &&
    url.hostname.toLowerCase() === 'qyapi.weixin.qq.com' &&
    url.port === '' &&
    url.username === '' &&
    url.password === '' &&
    url.pathname === '/cgi-bin/webhook/send' &&
    /^[A-Za-z0-9_-]{1,128}$/.test(url.searchParams.get('key') ?? '')
  )
}

export function getWecomRobotFormSchema(
  t: TFunction,
  mode: WecomRobotFormMode
) {
  return z.object({
    name: z.string().superRefine((raw, ctx) => {
      const value = raw.trim()
      if (value === '') {
        ctx.addIssue({ code: 'custom', message: t('Robot name is required') })
      } else if (charCount(value) > NAME_MAX_LENGTH) {
        ctx.addIssue({
          code: 'custom',
          message: t('Robot name must not exceed 64 characters'),
        })
      }
    }),
    webhook_url: z.string().superRefine((raw, ctx) => {
      const value = raw.trim()
      if (value === '' && mode === 'update') return
      if (value === '') {
        ctx.addIssue({ code: 'custom', message: t('Webhook URL is required') })
      } else if (!isWecomWebhookUrl(value)) {
        ctx.addIssue({
          code: 'custom',
          message: t(
            'Webhook URL must be a WeCom group robot address: https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'
          ),
        })
      }
    }),
    language: z.enum(['zh-CN', 'zh-TW', 'en'], {
      message: t('Unsupported message language'),
    }),
    enabled: z.boolean(),
  })
}

/** The address is never returned in full, so the box starts empty. */
export function toWecomRobotFormValues(
  robot: WecomRobot
): WecomRobotFormValues {
  return {
    name: robot.name,
    webhook_url: '',
    language: robot.language,
    enabled: robot.enabled,
  }
}

export function toWecomRobotPayload(
  values: WecomRobotFormValues,
  mode: WecomRobotFormMode
): WecomRobotPayload {
  const payload: WecomRobotPayload = {
    name: values.name.trim(),
    language: values.language,
    enabled: values.enabled,
  }
  const address = values.webhook_url.trim()
  if (mode === 'create' || address !== '') payload.webhook_url = address
  return payload
}
