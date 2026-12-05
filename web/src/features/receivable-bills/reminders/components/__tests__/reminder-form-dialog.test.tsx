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
import { ReminderFormDialog } from '../reminder-form-dialog'

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), warning: vi.fn(), error: vi.fn() },
}))

const sites = [
  { id: 2, name: 'Site A', deleted: false, disabled: false },
  { id: 3, name: 'Site B', deleted: false, disabled: true },
  { id: 9, name: 'Old site', deleted: true, disabled: false },
]

const robots = [
  { id: 7, name: 'Finance group', enabled: true },
  { id: 8, name: 'Ops group', enabled: true },
]

const stored: ReceivableBillReminder = {
  id: 5,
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
  last_notified_at: 0,
  last_notify_kind: '',
  last_notify_status: '',
  last_notify_detail: null,
  amount_progress: null,
  created_time: 1,
  updated_time: 1,
}

const amountNotice = 'After saving, the amount total restarts from now.'
const cycleTurnedOnNotice =
  'After saving, the cycle reminder counts from the latest reminder day.'
const cycleRescheduledNotice =
  'The next cycle notice starts right after the last one, with no day repeated or left out. If a new reminder day has already passed, it goes out soon after saving.'
const emailServiceHint =
  'Configure the email service (SMTP or Resend) in System Settings first, or the email channel fails to send.'

let client: QueryClient
const onOpenChange = vi.fn()

function mockLists() {
  return vi.spyOn(api, 'get').mockImplementation((url: string) => {
    const data = url.includes('wecom_robot') ? robots : sites
    return Promise.resolve({ data: { success: true, data } })
  })
}

function renderDialog(reminder: ReceivableBillReminder | null = null) {
  return render(
    <QueryClientProvider client={client}>
      <ReminderFormDialog
        open
        onOpenChange={onOpenChange}
        reminder={reminder}
      />
    </QueryClientProvider>
  )
}

async function openDialog(reminder: ReceivableBillReminder | null = null) {
  mockLists()
  renderDialog(reminder)
  return screen.findByRole('dialog', {
    name: reminder ? 'Edit reminder' : 'New reminder',
  })
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

describe('ReminderFormDialog create', () => {
  it('offers the sites that are not deleted', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog()

    await user.click(within(dialog).getByRole('combobox', { name: 'Site' }))

    expect(await screen.findByRole('option', { name: 'Site A' })).toBeVisible()
    expect(
      screen.getByRole('option', { name: 'Site B (disabled)' })
    ).toBeVisible()
    expect(
      screen.queryByRole('option', { name: /Old site/ })
    ).not.toBeInTheDocument()
  })

  it('labels a disabled site and still offers it', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog()

    await user.click(within(dialog).getByRole('combobox', { name: 'Site' }))
    await user.click(
      await screen.findByRole('option', { name: 'Site B (disabled)' })
    )

    expect(
      within(dialog).getByRole('combobox', { name: 'Site' })
    ).toHaveTextContent('Site B (disabled)')
  })

  it('creates an amount reminder for the chosen site and emails', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: stored },
    })
    const success = vi.spyOn(toast, 'success')
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    await user.type(form.getByLabelText('Name'), ' Monthly check ')
    await user.click(form.getByRole('combobox', { name: 'Site' }))
    await user.click(
      await screen.findByRole('option', { name: 'Site B (disabled)' })
    )
    await user.click(form.getByRole('checkbox', { name: 'Amount reminder' }))
    await user.type(
      form.getByLabelText('Total consumption exceeds (USD)'),
      '1000.00'
    )
    await user.type(
      form.getByLabelText('Email recipients'),
      'a@example.com{Enter}'
    )
    await user.click(form.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(success).toHaveBeenCalledWith('Reminder created successfully')
    )
    expect(post).toHaveBeenCalledWith('/api/receivable_bill/reminders', {
      name: 'Monthly check',
      site_id: 3,
      amount_enabled: true,
      amount_threshold: '1000.00',
      cycle_enabled: false,
      cycle_type: '',
      cycle_days: [],
      combine_mode: 'concurrent',
      email_recipients: ['a@example.com'],
      wecom_robot_ids: [],
      enabled: true,
    })
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('shows what is missing on the fields and sends nothing when the form is empty', async () => {
    const post = vi.spyOn(api, 'post')
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    await user.click(form.getByRole('button', { name: 'Save' }))

    expect(await form.findByText('Reminder name is required')).toBeVisible()
    // The placeholder of the site box has the same words as its error.
    expect(form.getByText('Select a site', { selector: 'p' })).toBeVisible()
    expect(
      form.getByText(
        'Enable at least one of the amount reminder and the cycle reminder'
      )
    ).toBeVisible()
    expect(
      form.getByText('Select at least one notification channel')
    ).toBeVisible()
    expect(post).not.toHaveBeenCalled()
  })

  it('asks for the combine mode only when both reminder kinds are on', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    expect(form.queryByText('When both are on')).not.toBeInTheDocument()
    await user.click(form.getByRole('checkbox', { name: 'Amount reminder' }))
    expect(form.queryByText('When both are on')).not.toBeInTheDocument()
    await user.click(form.getByRole('checkbox', { name: 'Cycle reminder' }))

    expect(form.getByText('When both are on')).toBeVisible()
    expect(form.getByRole('radio', { name: 'Concurrent' })).toBeChecked()
    expect(form.getByRole('radio', { name: 'Exclusive' })).not.toBeChecked()
  })

  it('offers weekdays for a weekly cycle and days 1 to 31 for a monthly one', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    await user.click(form.getByRole('checkbox', { name: 'Cycle reminder' }))
    expect(form.getByRole('radio', { name: 'Weekly' })).toBeChecked()
    expect(form.getByRole('button', { name: 'Mon' })).toBeVisible()
    expect(form.getByRole('button', { name: 'Sun' })).toBeVisible()

    await user.click(form.getByRole('radio', { name: 'Monthly' }))
    expect(form.queryByRole('button', { name: 'Mon' })).not.toBeInTheDocument()
    expect(form.getByRole('button', { name: '1' })).toBeVisible()
    expect(form.getByRole('button', { name: '31' })).toBeVisible()
  })

  it('fills a chosen weekday or day of the month with the primary color, so it stands out on the dialog', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    await user.click(form.getByRole('checkbox', { name: 'Cycle reminder' }))
    const monday = form.getByRole('button', { name: 'Mon' })
    await user.click(monday)
    expect(monday).toHaveAttribute('aria-pressed', 'true')
    expect(monday).toHaveClass(
      'aria-pressed:bg-primary',
      'aria-pressed:text-primary-foreground'
    )

    await user.click(form.getByRole('radio', { name: 'Monthly' }))
    const fifteenth = form.getByRole('button', { name: '15' })
    await user.click(fifteenth)
    expect(fifteenth).toHaveAttribute('aria-pressed', 'true')
    expect(fifteenth).toHaveClass(
      'aria-pressed:bg-primary',
      'aria-pressed:text-primary-foreground'
    )
  })

  it('has an enabled switch that is on, and sends enabled false once it is turned off', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: stored },
    })
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    const enabled = form.getByRole('switch', { name: 'Enabled' })
    expect(enabled).toBeChecked()
    await user.click(enabled)
    await user.type(form.getByLabelText('Name'), 'Paused')
    await user.click(form.getByRole('combobox', { name: 'Site' }))
    await user.click(await screen.findByRole('option', { name: 'Site A' }))
    await user.click(form.getByRole('checkbox', { name: 'Amount reminder' }))
    await user.type(form.getByLabelText('Total consumption exceeds (USD)'), '5')
    await user.type(
      form.getByLabelText('Email recipients'),
      'a@example.com{Enter}'
    )
    await user.click(form.getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(post).toHaveBeenCalled())
    expect(post.mock.calls[0][1]).toMatchObject({ enabled: false })
  })

  it('shows no restart notice when creating', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog()
    const form = within(dialog)

    await user.click(form.getByRole('checkbox', { name: 'Amount reminder' }))
    await user.type(
      form.getByLabelText('Total consumption exceeds (USD)'),
      '500'
    )
    await user.click(form.getByRole('checkbox', { name: 'Cycle reminder' }))
    await user.click(form.getByRole('button', { name: 'Mon' }))

    expect(form.queryByText(/restarts from now/)).not.toBeInTheDocument()
    expect(form.queryByText(cycleTurnedOnNotice)).not.toBeInTheDocument()
    expect(form.queryByText(cycleRescheduledNotice)).not.toBeInTheDocument()
  })

  it('tells that the email channel needs the email service, on the recipients field', async () => {
    const dialog = await openDialog()

    expect(
      within(dialog).getByLabelText('Email recipients')
    ).toHaveAccessibleDescription(emailServiceHint)
  })
})

describe('ReminderFormDialog edit', () => {
  it('fills the stored values, with the site read-only and the emails and robots filled in', async () => {
    const dialog = await openDialog(stored)
    const form = within(dialog)

    expect(form.getByLabelText('Name')).toHaveValue('Monthly check')
    expect(form.getByLabelText('Site')).toHaveValue('Site A')
    expect(form.getByLabelText('Site')).toHaveAttribute('readonly')
    expect(
      form.queryByRole('combobox', { name: 'Site' })
    ).not.toBeInTheDocument()
    expect(form.getByLabelText('Total consumption exceeds (USD)')).toHaveValue(
      '1000'
    )
    expect(form.getByText('a@example.com')).toBeVisible()
    expect(form.getByText('b@example.com')).toBeVisible()
    expect(await form.findByText('Finance group')).toBeVisible()
    expect(form.getByRole('radio', { name: 'Monthly' })).toBeChecked()
    expect(form.getByRole('radio', { name: 'Exclusive' })).toBeChecked()
    expect(form.getByRole('button', { name: '15' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(form.getByRole('button', { name: '2' })).toHaveAttribute(
      'aria-pressed',
      'false'
    )
  })

  it('has no enabled switch, because the list switch is what changes it', async () => {
    const dialog = await openDialog(stored)

    expect(within(dialog).queryByRole('switch')).not.toBeInTheDocument()
  })

  it('saves the changes with the stored site and without the enabled flag', async () => {
    const put = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: stored },
    })
    const success = vi.spyOn(toast, 'success')
    const user = userEvent.setup()
    const dialog = await openDialog(stored)
    const form = within(dialog)

    await form.findByText('Finance group')
    await user.clear(form.getByLabelText('Name'))
    await user.type(form.getByLabelText('Name'), 'Renamed')
    await user.click(form.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(success).toHaveBeenCalledWith('Reminder updated successfully')
    )
    expect(put).toHaveBeenCalledWith('/api/receivable_bill/reminders/5', {
      name: 'Renamed',
      site_id: 2,
      amount_enabled: true,
      amount_threshold: '1000',
      cycle_enabled: true,
      cycle_type: 'month',
      cycle_days: [1, 15],
      combine_mode: 'exclusive',
      email_recipients: ['a@example.com', 'b@example.com'],
      wecom_robot_ids: [7],
    })
  })

  it('warns that the amount total restarts once the threshold changes, and not before', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog(stored)
    const form = within(dialog)

    expect(form.queryByText(amountNotice)).not.toBeInTheDocument()
    await user.type(form.getByLabelText('Total consumption exceeds (USD)'), '5')

    expect(form.getByText(amountNotice)).toBeVisible()
    expect(form.queryByText(cycleTurnedOnNotice)).not.toBeInTheDocument()
    expect(form.queryByText(cycleRescheduledNotice)).not.toBeInTheDocument()
  })

  it('tells that new days carry on from the last notice once the days of a cycle that stays on change', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog(stored)
    const form = within(dialog)

    expect(form.queryByText(cycleRescheduledNotice)).not.toBeInTheDocument()
    await user.click(form.getByRole('button', { name: '2' }))

    expect(form.getByText(cycleRescheduledNotice)).toBeVisible()
    expect(form.queryByText(cycleTurnedOnNotice)).not.toBeInTheDocument()
    expect(form.queryByText(amountNotice)).not.toBeInTheDocument()
  })

  it('tells that a cycle turned on counts from the latest reminder day', async () => {
    const user = userEvent.setup()
    const dialog = await openDialog({
      ...stored,
      cycle_enabled: false,
      cycle_type: '',
      cycle_days: [],
    })
    const form = within(dialog)

    expect(form.queryByText(cycleTurnedOnNotice)).not.toBeInTheDocument()
    await user.click(form.getByRole('checkbox', { name: 'Cycle reminder' }))

    expect(form.getByText(cycleTurnedOnNotice)).toBeVisible()
    expect(form.queryByText(cycleRescheduledNotice)).not.toBeInTheDocument()
  })

  it('shows a server error on the field it names and keeps the dialog open', async () => {
    vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: false,
        message: 'Email address is invalid',
        field: 'email_recipients',
      },
    })
    const user = userEvent.setup()
    const dialog = await openDialog(stored)
    const form = within(dialog)

    await form.findByText('Finance group')
    await user.click(form.getByRole('button', { name: 'Save' }))

    const message = await form.findByText('Email address is invalid')
    expect(form.getByLabelText('Email recipients')).toHaveAccessibleDescription(
      `${emailServiceHint} Email address is invalid`
    )
    expect(message).toBeVisible()
    expect(onOpenChange).not.toHaveBeenCalledWith(false)
  })
})
