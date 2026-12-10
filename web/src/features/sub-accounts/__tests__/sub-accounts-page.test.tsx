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
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { subAccountsSearchSchema } from '@/routes/_authenticated/sub-accounts/index'

import { SubAccounts } from '..'
import * as subAccountApi from '../api'
import type { SubAccount } from '../types'

vi.mock('../api')

const requestVerification = vi.fn()

vi.mock('@/features/auth/secure-verification', () => ({
  useSecureVerification: () => ({
    requestVerification,
    isActive: false,
    dialogProps: {},
  }),
  SecureVerificationDialog: () => null,
}))

vi.mock('sonner', () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))

const base: SubAccount = {
  id: 11,
  username: 'sub-synced',
  display_name: 'Synced Sub',
  status: 1,
  platform_disabled: false,
  channels_frozen_at: 0,
  sync_state: 'synced',
  channel_count: 3,
  created_at: 1765238400,
  last_login_at: 0,
}
const syncing: SubAccount = {
  ...base,
  id: 12,
  username: 'sub-syncing',
  display_name: 'Syncing Sub',
  channels_frozen_at: 1765242000,
  sync_state: 'syncing',
}
const failed: SubAccount = {
  ...base,
  id: 13,
  username: 'sub-failed',
  display_name: 'Failed Sub',
  channels_frozen_at: 1765242000,
  sync_state: 'failed',
}
const platformDisabled: SubAccount = {
  ...base,
  id: 14,
  username: 'sub-platform',
  display_name: 'Platform Sub',
  status: 2,
  platform_disabled: true,
}
const providerDisabled: SubAccount = {
  ...base,
  id: 15,
  username: 'sub-off',
  display_name: 'Off Sub',
  status: 2,
}

const clients: QueryClient[] = []

async function renderPage(items: SubAccount[]) {
  vi.mocked(subAccountApi.getSubAccounts).mockResolvedValue({
    success: true,
    data: { items, total: items.length, page: 1, page_size: 10 },
  })
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: {}, initAsync: false })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const pageRoute = createRoute({
    getParentRoute: () => auth,
    path: 'sub-accounts/',
    validateSearch: subAccountsSearchSchema,
    component: SubAccounts,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([pageRoute])]),
    history: createMemoryHistory({ initialEntries: ['/sub-accounts/'] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
}

function accountRow(username: string) {
  return screen.getByRole('row', { name: new RegExp(username) })
}

async function fillCreateForm(password: string, confirmation: string) {
  const user = userEvent.setup()
  await user.click(
    await screen.findByRole('button', { name: 'Create Sub-account' })
  )
  const dialog = await screen.findByRole('dialog')
  await user.type(within(dialog).getByLabelText('Username'), 'new-sub')
  await user.type(within(dialog).getByLabelText('Display Name'), 'New Sub')
  await user.type(within(dialog).getByLabelText('Password'), password)
  await user.type(
    within(dialog).getByLabelText('Confirm password'),
    confirmation
  )
  return { user, dialog }
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
  requestVerification.mockReset()
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
  vi.mocked(subAccountApi.getSubAccounts).mockReset()
  vi.mocked(subAccountApi.createSubAccount).mockReset()
  vi.mocked(subAccountApi.updateSubAccountPassword).mockReset()
  vi.mocked(subAccountApi.manageSubAccount).mockReset()
})

describe('SubAccounts page', () => {
  it('lists the columns with the status, freeze and sync state of each account', async () => {
    await renderPage([
      base,
      syncing,
      failed,
      platformDisabled,
      providerDisabled,
    ])
    await screen.findByText('sub-synced')

    for (const header of [
      'ID',
      'Username',
      'Display Name',
      'Status',
      'Channel Freeze',
      'Channel Count',
      'Created At',
      'Last Login',
      'Actions',
    ]) {
      expect(
        screen.getByRole('columnheader', { name: header })
      ).toBeInTheDocument()
    }
    const synced = within(accountRow('sub-synced'))
    expect(synced.getByText('Enabled')).toBeInTheDocument()
    expect(synced.getByText('Not frozen')).toBeInTheDocument()
    expect(synced.getByText('Synced')).toBeInTheDocument()
    expect(synced.getByText('3')).toBeInTheDocument()
    const syncingRow = within(accountRow('sub-syncing'))
    expect(syncingRow.getByText('Frozen')).toBeInTheDocument()
    expect(syncingRow.getByText('Syncing')).toBeInTheDocument()
    expect(
      within(accountRow('sub-failed')).getByText(
        'Sync failed, retrying automatically'
      )
    ).toBeInTheDocument()
    expect(
      within(accountRow('sub-platform')).getByText('Disabled by the platform')
    ).toBeInTheDocument()
    expect(
      within(accountRow('sub-off')).getByText('Disabled')
    ).toBeInTheDocument()
  })

  it('shows the empty state when the provider has no sub-accounts', async () => {
    await renderPage([])

    expect(await screen.findByText('No sub-accounts')).toBeInTheDocument()
  })

  it('disables Enable on an account the platform disabled but not on one the provider disabled', async () => {
    await renderPage([platformDisabled, providerDisabled])
    await screen.findByText('sub-platform')

    expect(
      within(accountRow('sub-platform')).getByRole('button', { name: 'Enable' })
    ).toBeDisabled()
    expect(
      within(accountRow('sub-off')).getByRole('button', { name: 'Enable' })
    ).toBeEnabled()
  })

  it('freezes after the confirmation without asking for step-up verification', async () => {
    vi.mocked(subAccountApi.manageSubAccount).mockResolvedValue({
      success: true,
      data: { ...base, channels_frozen_at: 1765242000, sync_state: 'syncing' },
    })
    await renderPage([base])
    await screen.findByText('sub-synced')
    const user = userEvent.setup()

    await user.click(
      within(accountRow('sub-synced')).getByRole('button', {
        name: 'Freeze Channels',
      })
    )
    const dialog = await screen.findByRole('alertdialog')
    expect(subAccountApi.manageSubAccount).not.toHaveBeenCalled()
    await user.click(
      within(dialog).getByRole('button', { name: 'Freeze Channels' })
    )

    await waitFor(() =>
      expect(subAccountApi.manageSubAccount).toHaveBeenCalledWith(11, 'freeze')
    )
    expect(requestVerification).not.toHaveBeenCalled()
  })

  it('asks for step-up verification with the account and action before disabling', async () => {
    requestVerification.mockResolvedValue({ proof_token: 'manage-proof' })
    vi.mocked(subAccountApi.manageSubAccount).mockResolvedValue({
      success: true,
      data: { ...base, status: 2 },
    })
    await renderPage([base])
    await screen.findByText('sub-synced')
    const user = userEvent.setup()

    await user.click(
      within(accountRow('sub-synced')).getByRole('button', { name: 'Disable' })
    )
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Disable' }))

    await waitFor(() =>
      expect(subAccountApi.manageSubAccount).toHaveBeenCalledWith(
        11,
        'disable',
        'manage-proof'
      )
    )
    expect(requestVerification).toHaveBeenCalledWith(
      expect.objectContaining({
        scope: 'supplier.sub_account.manage',
        context: { user_id: 11, action: 'disable' },
      })
    )
  })

  it('does not change the account when the verification is cancelled', async () => {
    requestVerification.mockResolvedValue(null)
    await renderPage([providerDisabled])
    await screen.findByText('sub-off')
    const user = userEvent.setup()

    await user.click(
      within(accountRow('sub-off')).getByRole('button', { name: 'Enable' })
    )
    const dialog = await screen.findByRole('alertdialog')
    await user.click(within(dialog).getByRole('button', { name: 'Enable' }))

    await waitFor(() => expect(requestVerification).toHaveBeenCalled())
    expect(subAccountApi.manageSubAccount).not.toHaveBeenCalled()
  })

  it('verifies first and then creates the sub-account', async () => {
    requestVerification.mockResolvedValue({ proof_token: 'create-proof' })
    vi.mocked(subAccountApi.createSubAccount).mockResolvedValue({
      success: true,
      data: { ...base, id: 21, username: 'new-sub' },
    })
    await renderPage([])
    const { user, dialog } = await fillCreateForm('password-1', 'password-1')

    await user.click(within(dialog).getByRole('button', { name: 'Create' }))

    await waitFor(() =>
      expect(subAccountApi.createSubAccount).toHaveBeenCalledWith(
        {
          username: 'new-sub',
          display_name: 'New Sub',
          password: 'password-1',
        },
        'create-proof'
      )
    )
    expect(requestVerification).toHaveBeenCalledWith(
      expect.objectContaining({ scope: 'supplier.sub_account.create' })
    )
    expect(requestVerification.mock.invocationCallOrder[0]).toBeLessThan(
      vi.mocked(subAccountApi.createSubAccount).mock.invocationCallOrder[0]
    )
  })

  it('does not submit when the two passwords differ', async () => {
    await renderPage([])
    const { user, dialog } = await fillCreateForm('password-1', 'password-2')

    await user.click(within(dialog).getByRole('button', { name: 'Create' }))

    expect(
      await within(dialog).findByText('Passwords do not match')
    ).toBeInTheDocument()
    expect(requestVerification).not.toHaveBeenCalled()
    expect(subAccountApi.createSubAccount).not.toHaveBeenCalled()
  })

  it('does not submit a password shorter than 8 characters', async () => {
    await renderPage([])
    const { user, dialog } = await fillCreateForm('short', 'short')

    await user.click(within(dialog).getByRole('button', { name: 'Create' }))

    expect(
      await within(dialog).findByText(
        'Password must contain between 8 and 128 characters.'
      )
    ).toBeInTheDocument()
    expect(requestVerification).not.toHaveBeenCalled()
    expect(subAccountApi.createSubAccount).not.toHaveBeenCalled()
  })

  it('verifies for that account before changing its password', async () => {
    requestVerification.mockResolvedValue({ proof_token: 'update-proof' })
    vi.mocked(subAccountApi.updateSubAccountPassword).mockResolvedValue({
      success: true,
    })
    await renderPage([base])
    await screen.findByText('sub-synced')
    const user = userEvent.setup()

    await user.click(
      within(accountRow('sub-synced')).getByRole('button', {
        name: 'Change Password',
      })
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText('New Password'), 'password-9')
    await user.type(
      within(dialog).getByLabelText('Confirm New Password'),
      'password-9'
    )
    await user.click(
      within(dialog).getByRole('button', { name: 'Change Password' })
    )

    await waitFor(() =>
      expect(subAccountApi.updateSubAccountPassword).toHaveBeenCalledWith(
        11,
        'password-9',
        'update-proof'
      )
    )
    expect(requestVerification).toHaveBeenCalledWith(
      expect.objectContaining({
        scope: 'supplier.sub_account.update',
        context: { user_id: 11 },
      })
    )
  })
})
