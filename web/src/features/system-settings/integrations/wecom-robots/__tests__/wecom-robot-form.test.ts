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
  getWecomRobotFormSchema,
  toWecomRobotPayload,
  type WecomRobotFormValues,
} from '../lib/wecom-robot-form'

const t = ((key: string) => key) as unknown as TFunction

const ADDRESS = 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc'
const ADDRESS_MESSAGE =
  'Webhook URL must be a WeCom group robot address: https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'

function values(
  overrides: Partial<WecomRobotFormValues> = {}
): WecomRobotFormValues {
  return {
    name: 'Ops Group',
    webhook_url: ADDRESS,
    language: 'zh-CN',
    enabled: true,
    ...overrides,
  }
}

function messages(
  mode: 'create' | 'update',
  overrides: Partial<WecomRobotFormValues>
) {
  const result = getWecomRobotFormSchema(t, mode).safeParse(values(overrides))
  return result.success ? [] : result.error.issues.map((i) => i.message)
}

describe('getWecomRobotFormSchema', () => {
  it('accepts a valid create form, ignoring spaces around the address', () => {
    expect(messages('create', { webhook_url: `  ${ADDRESS}  ` })).toEqual([])
  })

  it('rejects a blank name', () => {
    expect(messages('create', { name: '   ' })).toEqual([
      'Robot name is required',
    ])
  })

  it('rejects a name of 65 characters', () => {
    expect(messages('create', { name: 'a'.repeat(65) })).toEqual([
      'Robot name must not exceed 64 characters',
    ])
  })

  it('accepts a name of 64 characters', () => {
    expect(messages('create', { name: 'a'.repeat(64) })).toEqual([])
  })

  it('requires the address when creating', () => {
    expect(messages('create', { webhook_url: '  ' })).toEqual([
      'Webhook URL is required',
    ])
  })

  it('accepts an empty address when updating, to keep the stored one', () => {
    expect(messages('update', { webhook_url: '' })).toEqual([])
  })

  it.each([
    ['http scheme', 'http://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc'],
    ['other host', 'https://example.com/cgi-bin/webhook/send?key=abc'],
    ['no key', 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send'],
    ['empty key', 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key='],
    ['other path', 'https://qyapi.weixin.qq.com/cgi-bin/other?key=abc'],
    [
      'custom port',
      'https://qyapi.weixin.qq.com:8443/cgi-bin/webhook/send?key=a',
    ],
    [
      'credentials',
      'https://user:pw@qyapi.weixin.qq.com/cgi-bin/webhook/send?key=a',
    ],
    [
      'key with illegal characters',
      'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=a%20b',
    ],
    ['not a URL', 'qyapi.weixin.qq.com'],
  ])('rejects an address with %s', (_name, address) => {
    expect(messages('create', { webhook_url: address })).toEqual([
      ADDRESS_MESSAGE,
    ])
  })

  it('also validates a typed address when updating', () => {
    expect(
      messages('update', { webhook_url: 'https://example.com/x' })
    ).toEqual([ADDRESS_MESSAGE])
  })
})

describe('toWecomRobotPayload', () => {
  it('omits the address when updating with an empty one', () => {
    const payload = toWecomRobotPayload(values({ webhook_url: '  ' }), 'update')
    expect(payload).toEqual({
      name: 'Ops Group',
      language: 'zh-CN',
      enabled: true,
    })
    expect(payload).not.toHaveProperty('webhook_url')
  })

  it('sends the trimmed address and name when creating', () => {
    expect(
      toWecomRobotPayload(
        values({ name: '  Ops Group  ', webhook_url: `  ${ADDRESS}  ` }),
        'create'
      )
    ).toEqual({
      name: 'Ops Group',
      webhook_url: ADDRESS,
      language: 'zh-CN',
      enabled: true,
    })
  })

  it('sends a typed address when updating', () => {
    expect(
      toWecomRobotPayload(values({ webhook_url: ` ${ADDRESS} ` }), 'update')
    ).toHaveProperty('webhook_url', ADDRESS)
  })
})
