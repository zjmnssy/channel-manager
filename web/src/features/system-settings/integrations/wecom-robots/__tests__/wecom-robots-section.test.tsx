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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import type { WecomRobot } from '../types'
import { WecomRobotsSection } from '../wecom-robots-section'

const ADDRESS = 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc123'

const robots: WecomRobot[] = [
  {
    id: 1,
    name: 'Ops Group',
    webhook_url_masked:
      'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc1****wxyz',
    language: 'zh-CN',
    enabled: true,
    last_sent_at: 0,
    last_send_status: '',
    last_error: null,
    created_time: 1,
    updated_time: 1,
  },
  {
    id: 2,
    name: 'Backup Group',
    webhook_url_masked:
      'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=def2****uvwx',
    language: 'en',
    enabled: false,
    last_sent_at: 1788600600,
    last_send_status: 'failed',
    last_error: { key: 'The robot has been disabled in WeCom' },
    created_time: 2,
    updated_time: 2,
  },
]

let client: QueryClient

function renderSection() {
  return render(
    <QueryClientProvider client={client}>
      <WecomRobotsSection />
    </QueryClientProvider>
  )
}

function mockList(data: WecomRobot[]) {
  return vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data },
  })
}

function mockListWithReminders(reminders: { wecom_robot_ids: number[] }[]) {
  return vi.spyOn(api, 'get').mockImplementation((url: string) =>
    Promise.resolve({
      data: {
        success: true,
        data: url.includes('receivable_bill') ? reminders : robots,
      },
    })
  )
}

function rowOf(name: string) {
  const row = screen.getByText(name).closest('tr')
  if (!row) throw new Error(`row of ${name} not found`)
  return row
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('WecomRobotsSection list', () => {
  it('shows the empty message when no robot is configured', async () => {
    mockList([])
    renderSection()

    expect(
      await screen.findByText('No WeCom robots configured yet.')
    ).toBeInTheDocument()
  })

  it('shows each robot with its masked address, language, status and last sent result', async () => {
    mockList(robots)
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Ops Group')
    const first = within(rowOf('Ops Group'))
    expect(first.getByText(robots[0].webhook_url_masked)).toBeInTheDocument()
    expect(first.getByText('Simplified Chinese')).toBeInTheDocument()
    expect(first.getByText('Enabled')).toBeInTheDocument()
    expect(first.getByText('—')).toBeInTheDocument()

    const second = within(rowOf('Backup Group'))
    expect(second.getByText('English')).toBeInTheDocument()
    expect(second.getByText('Disabled')).toBeInTheDocument()
    expect(second.queryByText('—')).not.toBeInTheDocument()

    await user.hover(second.getByText('Failed'))
    expect(
      (await screen.findAllByText('The robot has been disabled in WeCom'))
        .length
    ).toBeGreaterThan(0)
  })
})

describe('WecomRobotsSection create and edit', () => {
  it('creates a robot with the default language and enabled state', async () => {
    mockList([])
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: robots[0] },
    })
    const success = vi.spyOn(toast, 'success')
    const user = userEvent.setup()
    renderSection()

    await user.click(await screen.findByRole('button', { name: 'Add robot' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add Robot' })
    await user.type(within(dialog).getByLabelText('Name'), ' Ops Group ')
    await user.type(within(dialog).getByLabelText('Webhook URL'), ADDRESS)
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(success).toHaveBeenCalledWith('Robot created successfully')
    )
    expect(post).toHaveBeenCalledWith('/api/wecom_robot/', {
      name: 'Ops Group',
      webhook_url: ADDRESS,
      language: 'zh-CN',
      enabled: true,
    })
  })

  it('edits with an empty address box showing the masked address, and keeps the stored address', async () => {
    mockList(robots)
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: robots[0] },
    })
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Ops Group')
    await user.click(
      within(rowOf('Ops Group')).getByRole('button', { name: 'Edit' })
    )
    const dialog = await screen.findByRole('dialog', { name: 'Edit Robot' })
    const address = within(dialog).getByLabelText('Webhook URL')
    expect(address).toHaveValue('')
    expect(address).toHaveAttribute('placeholder', robots[0].webhook_url_masked)
    expect(
      within(dialog).getByText('Leave blank to keep the existing address')
    ).toBeInTheDocument()

    const name = within(dialog).getByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'Ops Group 2')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(put).toHaveBeenCalled())
    expect(put.mock.calls[0][0]).toBe('/api/wecom_robot/1')
    expect(put.mock.calls[0][1]).toEqual({
      name: 'Ops Group 2',
      language: 'zh-CN',
      enabled: true,
    })
    expect(put.mock.calls[0][1]).not.toHaveProperty('webhook_url')
  })

  it('shows a server address error under the address field and keeps the dialog open', async () => {
    mockList([])
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message: 'Another robot already uses this webhook URL',
        message_key: 'Another robot already uses this webhook URL',
        field: 'webhook_url',
      },
    })
    const user = userEvent.setup()
    renderSection()

    await user.click(await screen.findByRole('button', { name: 'Add robot' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add Robot' })
    await user.type(within(dialog).getByLabelText('Name'), 'Ops Group')
    await user.type(within(dialog).getByLabelText('Webhook URL'), ADDRESS)
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))

    expect(
      await within(dialog).findByText(
        'Another robot already uses this webhook URL'
      )
    ).toBeInTheDocument()
    expect(within(dialog).getByLabelText('Webhook URL')).toHaveAttribute(
      'aria-invalid',
      'true'
    )
    expect(
      screen.getByRole('dialog', { name: 'Add Robot' })
    ).toBeInTheDocument()
  })
})

describe('WecomRobotsSection test message', () => {
  it('disables the button while sending, announces success and reloads the list', async () => {
    const get = mockList(robots)
    let finish: (value: unknown) => void = () => {}
    const post = vi.spyOn(api, 'post').mockReturnValue(
      new Promise((resolve) => {
        finish = resolve
      })
    )
    const success = vi.spyOn(toast, 'success')
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Ops Group')
    await user.click(
      within(rowOf('Ops Group')).getByRole('button', { name: 'Send test' })
    )

    const sending = await within(rowOf('Ops Group')).findByRole('button', {
      name: 'Sending...',
    })
    expect(sending).toBeDisabled()
    expect(post).toHaveBeenCalledWith('/api/wecom_robot/1/test')

    finish({ data: { success: true, message_key: 'Test message sent' } })

    await waitFor(() =>
      expect(success).toHaveBeenCalledWith('Test message sent')
    )
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    expect(
      await within(rowOf('Ops Group')).findByRole('button', {
        name: 'Send test',
      })
    ).toBeEnabled()
  })

  it('shows the translated failure reason and reloads the list when sending fails', async () => {
    const get = mockList(robots)
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message: 'The robot has been disabled in WeCom',
        message_key: 'The robot has been disabled in WeCom',
      },
    })
    const error = vi.spyOn(toast, 'error')
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Backup Group')
    await user.click(
      within(rowOf('Backup Group')).getByRole('button', { name: 'Send test' })
    )

    await waitFor(() =>
      expect(error).toHaveBeenCalledWith('The robot has been disabled in WeCom')
    )
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  })
})

describe('WecomRobotsSection delete', () => {
  it('confirms with the robot name and then deletes it', async () => {
    mockList(robots)
    const del = vi.spyOn(api, 'delete').mockResolvedValue({
      data: { success: true },
    })
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Backup Group')
    await user.click(
      within(rowOf('Backup Group')).getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /Delete/ }))

    const dialog = await screen.findByRole('alertdialog')
    expect(within(dialog).getByText('Delete Robot')).toBeInTheDocument()
    expect(within(dialog).getByText(/Backup Group/)).toBeInTheDocument()
    expect(del).not.toHaveBeenCalled()

    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() => expect(del).toHaveBeenCalledWith('/api/wecom_robot/2'))
  })

  it('does not fetch the bill reminders until a delete confirmation is open', async () => {
    const get = mockListWithReminders([{ wecom_robot_ids: [2] }])
    renderSection()

    await screen.findByText('Backup Group')

    expect(get).not.toHaveBeenCalledWith('/api/receivable_bill/reminders')
  })

  it('says how many bill reminders use the robot before it is deleted', async () => {
    mockListWithReminders([
      { wecom_robot_ids: [1, 2] },
      { wecom_robot_ids: [2] },
    ])
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Backup Group')
    await user.click(
      within(rowOf('Backup Group')).getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /Delete/ }))

    const dialog = await screen.findByRole('alertdialog')
    expect(
      await within(dialog).findByText(/This robot is used by 2 bill reminders/)
    ).toBeInTheDocument()
  })

  it('adds no warning for a robot no bill reminder uses', async () => {
    const get = mockListWithReminders([{ wecom_robot_ids: [2] }])
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Ops Group')
    await user.click(
      within(rowOf('Ops Group')).getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /Delete/ }))

    const dialog = await screen.findByRole('alertdialog')
    await waitFor(() =>
      expect(get).toHaveBeenCalledWith('/api/receivable_bill/reminders')
    )
    expect(within(dialog).queryByText(/is used by/)).not.toBeInTheDocument()
  })

  it('shows the server reason and keeps the dialog open when deleting fails', async () => {
    mockList(robots)
    vi.spyOn(api, 'delete').mockResolvedValue({
      data: {
        success: false,
        message: 'Robot does not exist',
        message_key: 'Robot does not exist',
      },
    })
    const error = vi.spyOn(toast, 'error')
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Backup Group')
    await user.click(
      within(rowOf('Backup Group')).getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /Delete/ }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() =>
      expect(error).toHaveBeenCalledWith('Robot does not exist')
    )
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
  })

  it('keeps the request body out of the mutation state when the delete request fails', async () => {
    mockList(robots)
    const failure = Object.assign(new Error('Request failed'), {
      config: { headers: { Authorization: 'Bearer secret-token' } },
    })
    vi.spyOn(api, 'delete').mockRejectedValue(failure)
    const user = userEvent.setup()
    renderSection()

    await screen.findByText('Backup Group')
    await user.click(
      within(rowOf('Backup Group')).getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: /Delete/ }))
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() =>
      expect(client.getMutationCache().getAll()[0]?.state.status).toBe('error')
    )
    expect(
      JSON.stringify(client.getMutationCache().getAll()[0].state)
    ).not.toContain('secret-token')
    expect(client.getMutationCache().getAll()[0].state.error).not.toBe(failure)
  })
})
