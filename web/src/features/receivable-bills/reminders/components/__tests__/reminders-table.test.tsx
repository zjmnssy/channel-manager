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
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import type { ReceivableBillReminder } from '../../types'
import { RemindersTable } from '../reminders-table'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), warning: vi.fn(), error: vi.fn() },
}))

const robots = [
  { id: 7, name: 'Finance group' },
  { id: 8, name: 'Ops group' },
]

const monthly: ReceivableBillReminder = {
  id: 1,
  site_id: 2,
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
  wecom_robot_ids: [7],
  enabled: true,
  last_notified_at: 1788600600,
  last_notify_kind: 'cycle',
  last_notify_status: 'success',
  last_notify_detail: null,
  amount_progress: {
    quota: 175060000,
    amount: '350.120000',
    from_hour: 1788500000,
    checked_end: 1788600000,
    complete: true,
  },
  created_time: 1,
  updated_time: 1,
}

const idle: ReceivableBillReminder = {
  ...monthly,
  id: 2,
  name: 'Overspend',
  site_name: 'Site B',
  cycle_enabled: false,
  cycle_type: '',
  cycle_days: [],
  email_recipients: [],
  wecom_robot_ids: [7, 8],
  enabled: false,
  last_notified_at: 0,
  last_notify_kind: '',
  last_notify_status: '',
}

const failed: ReceivableBillReminder = {
  ...idle,
  id: 3,
  name: 'Broken',
  enabled: true,
  last_notified_at: 1788600600,
  last_notify_kind: 'amount',
  last_notify_status: 'failed',
  last_notify_detail: [
    {
      channel: 'wecom',
      robot_id: 7,
      status: 'failed',
      error: { key: 'The robot is disabled' },
    },
  ],
}

const deletedSite: ReceivableBillReminder = {
  ...monthly,
  id: 4,
  name: 'Orphan',
  site_name: 'Site C',
  site_deleted: true,
  amount_progress: null,
}

let client: QueryClient

function mockApi(reminders: ReceivableBillReminder[]) {
  return vi.spyOn(api, 'get').mockImplementation((url: string) => {
    const data = url.includes('wecom_robot') ? robots : reminders
    return Promise.resolve({ data: { success: true, data } })
  })
}

function renderTable(props: Parameters<typeof RemindersTable>[0] = {}) {
  return render(
    <QueryClientProvider client={client}>
      <RemindersTable {...props} />
    </QueryClientProvider>
  )
}

function rowOf(name: string) {
  const row = screen.getByText(name).closest('tr')
  if (!row) throw new Error(`row of ${name} not found`)
  return within(row)
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

describe('RemindersTable list', () => {
  it('shows the empty message when there is no reminder', async () => {
    mockApi([])
    renderTable()

    expect(
      await screen.findByText('No bill reminders configured yet.')
    ).toBeInTheDocument()
  })

  it('shows a reminder with its amount progress, cycle, mode, channels, status and last notice', async () => {
    mockApi([monthly])
    renderTable()

    await screen.findByText('Monthly check')
    const row = rowOf('Monthly check')
    expect(row.getByText('Site A')).toBeInTheDocument()
    expect(row.getByText(/\$1,000\.00/)).toBeInTheDocument()
    expect(row.getByText(/\$350\.120000/)).toBeInTheDocument()
    expect(row.getByText('Every month on day 1、15')).toBeInTheDocument()
    expect(row.getByText('Exclusive')).toBeInTheDocument()
    expect(row.getByText('Email (2)、Finance group')).toBeInTheDocument()
    expect(row.getByText('Enabled')).toBeInTheDocument()
    expect(row.getByText('Cycle reminder')).toBeInTheDocument()
    expect(row.getByText('Success')).toBeInTheDocument()
  })

  it('shows dashes for the cycle and the mode when only one kind is on, and for a reminder never sent', async () => {
    mockApi([idle])
    renderTable()

    await screen.findByText('Overspend')
    const row = rowOf('Overspend')
    expect(row.getByText('Finance group、Ops group')).toBeInTheDocument()
    expect(row.getByText('Disabled')).toBeInTheDocument()
    // cycle, mode and last notice
    expect(row.getAllByText('—')).toHaveLength(3)
  })

  it('shows why the last notice failed when hovering its result', async () => {
    mockApi([failed])
    const user = userEvent.setup()
    renderTable()

    await screen.findByText('Broken')
    await user.hover(rowOf('Broken').getByText('Failed'))

    expect(
      (await screen.findAllByText(/Finance group: The robot is disabled/))
        .length
    ).toBeGreaterThan(0)
  })

  it('marks a deleted site and disables editing and testing for it', async () => {
    mockApi([deletedSite])
    renderTable({ onEdit: vi.fn() })

    await screen.findByText('Orphan')
    const row = rowOf('Orphan')
    expect(row.getByText('Site C (deleted)')).toBeInTheDocument()
    expect(row.getByRole('button', { name: 'Edit' })).toBeDisabled()
    expect(row.getByRole('button', { name: 'Send test' })).toBeDisabled()
  })

  it('marks a reminder of a disabled site', async () => {
    mockApi([{ ...monthly, id: 5, site_disabled: true }])
    renderTable()

    await screen.findByText('Monthly check')
    expect(
      rowOf('Monthly check').getByText('Site A (disabled)')
    ).toBeInTheDocument()
  })
})

describe('RemindersTable loading and failure', () => {
  it('shows the loading state until the reminders arrive', async () => {
    vi.spyOn(api, 'get').mockReturnValue(new Promise(() => {}))
    renderTable()

    expect(await screen.findByText('Loading...')).toBeInTheDocument()
  })

  it('shows the reason and fetches again when retrying after a failed load', async () => {
    const get = vi
      .spyOn(api, 'get')
      .mockImplementation((url: string) =>
        url.includes('wecom_robot')
          ? Promise.resolve({ data: { success: true, data: robots } })
          : Promise.reject(new Error('Network down'))
      )
    const user = userEvent.setup()
    renderTable()

    expect(await screen.findByText('Network down')).toBeInTheDocument()
    const before = get.mock.calls.length
    get.mockImplementation((url: string) =>
      Promise.resolve({
        data: {
          success: true,
          data: url.includes('wecom_robot') ? robots : [monthly],
        },
      })
    )
    await user.click(screen.getByRole('button', { name: 'Retry' }))

    expect(await screen.findByText('Monthly check')).toBeInTheDocument()
    expect(get.mock.calls.length).toBeGreaterThan(before)
  })

  it('keeps the create button when the list fails to load', async () => {
    vi.spyOn(api, 'get').mockImplementation((url: string) =>
      url.includes('wecom_robot')
        ? Promise.resolve({ data: { success: true, data: robots } })
        : Promise.reject(new Error('Network down'))
    )
    const onCreate = vi.fn()
    const user = userEvent.setup()
    renderTable({ onCreate })

    expect(await screen.findByText('Network down')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'New reminder' }))

    expect(onCreate).toHaveBeenCalledTimes(1)
  })

  it('shows an unknown last notice status as it came instead of failing', async () => {
    mockApi([
      {
        ...monthly,
        last_notify_status: 'paused' as never,
        last_notify_kind: 'x' as never,
      },
    ])
    renderTable()

    await screen.findByText('Monthly check')
    expect(rowOf('Monthly check').getByText('paused')).toBeInTheDocument()
  })
})

describe('RemindersTable actions', () => {
  it('deletes a reminder only after the confirmation and closes the dialog', async () => {
    mockApi([monthly])
    const del = vi
      .spyOn(api, 'delete')
      .mockResolvedValue({ data: { success: true, data: null } })
    const user = userEvent.setup()
    renderTable()

    await screen.findByText('Monthly check')
    await user.click(
      rowOf('Monthly check').getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(
      within(dialog).getByText(/Delete reminder Monthly check\?/)
    ).toBeInTheDocument()
    expect(del).not.toHaveBeenCalled()

    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))

    await waitFor(() =>
      expect(del).toHaveBeenCalledWith('/api/receivable_bill/reminders/1')
    )
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
  })

  it('reports a test answered without any channel result as a failure', async () => {
    mockApi([monthly])
    vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: [] },
    })
    const user = userEvent.setup()
    renderTable()

    await screen.findByText('Monthly check')
    await user.click(
      rowOf('Monthly check').getByRole('button', { name: 'Send test' })
    )

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'No notification channel is available'
      )
    )
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('shows neither the create button nor the edit button without handlers', async () => {
    mockApi([monthly])
    renderTable()

    await screen.findByText('Monthly check')
    expect(
      screen.queryByRole('button', { name: 'New reminder' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
  })

  it('hands the reminder to the edit handler and calls the create handler', async () => {
    mockApi([monthly])
    const onEdit = vi.fn()
    const onCreate = vi.fn()
    const user = userEvent.setup()
    renderTable({ onEdit, onCreate })

    await screen.findByText('Monthly check')
    await user.click(screen.getByRole('button', { name: 'New reminder' }))
    await user.click(
      rowOf('Monthly check').getByRole('button', { name: 'Edit' })
    )

    expect(onCreate).toHaveBeenCalledTimes(1)
    expect(onEdit).toHaveBeenCalledWith(monthly)
  })

  it('switches a reminder off from the row menu', async () => {
    mockApi([monthly])
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { ...monthly, enabled: false } },
    })
    const user = userEvent.setup()
    renderTable()

    await screen.findByText('Monthly check')
    await user.click(
      rowOf('Monthly check').getByRole('button', { name: 'Open menu' })
    )
    await user.click(await screen.findByRole('menuitem', { name: 'Disable' }))

    await waitFor(() => expect(post).toHaveBeenCalled())
    expect(post.mock.calls[0][0]).toBe(
      '/api/receivable_bill/reminders/1/enabled'
    )
    expect(post.mock.calls[0][1]).toEqual({ enabled: false })
  })

  it('stays in the sending state while a test is under way and uses a long timeout', async () => {
    mockApi([monthly])
    let finish: (value: unknown) => void = () => {}
    const post = vi.spyOn(api, 'post').mockReturnValue(
      new Promise((resolve) => {
        finish = resolve
      })
    )
    const user = userEvent.setup()
    renderTable()

    await screen.findByText('Monthly check')
    await user.click(
      rowOf('Monthly check').getByRole('button', { name: 'Send test' })
    )

    const sending = await rowOf('Monthly check').findByRole('button', {
      name: 'Sending...',
    })
    expect(sending).toBeDisabled()
    expect(post.mock.calls[0][0]).toBe('/api/receivable_bill/reminders/1/test')
    expect(post.mock.calls[0][2]).toMatchObject({ timeout: 300000 })

    finish({ data: { success: true, data: [] } })
    await rowOf('Monthly check').findByRole('button', { name: 'Send test' })
  })
})
