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
  defaultStringifySearch,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import * as subAccountApi from '@/features/sub-accounts/api'
import { ROLE } from '@/lib/roles'
import {
  payableBillsSearchSchema,
  Route as PayableBillsRoute,
} from '@/routes/_authenticated/payable-bills/index'
import { useAuthStore } from '@/stores/auth-store'

import { PayableBills } from '..'
import * as billApi from '../api'

vi.mock('../api')
vi.mock('@/features/sub-accounts/api')

const clients: QueryClient[] = []

async function renderPage(initialUrl = '/payable-bills/') {
  vi.mocked(billApi.listPayablePullTasks).mockResolvedValue({
    success: true,
    data: { items: [], total: 0, page: 1, page_size: 10 },
  })
  vi.mocked(billApi.listPayableUsages).mockResolvedValue({
    success: true,
    data: { items: [], total: 0, page: 1, page_size: 10 },
  })
  vi.mocked(billApi.listPayableProviderBills).mockResolvedValue({
    success: true,
    data: {
      items: [],
      total: 0,
      page: 1,
      page_size: 10,
      incomplete_site_count: 0,
      mismatch_site_count: 0,
      unsynced_usage_site_count: 0,
    },
  })
  vi.mocked(billApi.listPayableSettlementMethods).mockResolvedValue({
    success: true,
    data: { items: [], total: 0, page: 1, page_size: 10 },
  })
  vi.mocked(billApi.getPayableBillOptions).mockResolvedValue({
    success: true,
    data: { sites: [], providers: [] },
  })
  vi.mocked(billApi.listPayableSubAccountUsages).mockResolvedValue({
    success: true,
    data: { items: [], total: 0, page: 1, page_size: 10 },
  })
  vi.mocked(billApi.listPayableSubAccountBills).mockResolvedValue({
    success: true,
    data: { items: [], total: 0, page: 1, page_size: 10 },
  })
  vi.mocked(subAccountApi.getSubAccountOptions).mockResolvedValue([
    { id: 9, username: 'sub-a', display_name: '', deleted: false },
    { id: 10, username: 'sub-b', display_name: '', deleted: true },
  ])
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
    path: 'payable-bills/',
    validateSearch: payableBillsSearchSchema,
    component: PayableBills,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([pageRoute])]),
    history: createMemoryHistory({ initialEntries: [initialUrl] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  return router
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
  vi.mocked(billApi.listPayablePullTasks).mockReset()
  vi.mocked(billApi.listPayableUsages).mockReset()
  vi.mocked(billApi.listPayableProviderBills).mockReset()
  vi.mocked(billApi.listPayableSettlementMethods).mockReset()
  vi.mocked(billApi.getPayableBillOptions).mockReset()
  vi.mocked(billApi.listPayableSubAccountUsages).mockReset()
  vi.mocked(billApi.listPayableSubAccountBills).mockReset()
  vi.mocked(subAccountApi.getSubAccountOptions).mockReset()
})

function tabNames() {
  return screen.getAllByRole('tab').map((tab) => tab.textContent)
}

describe('PayableBills page tabs by role', () => {
  it.each([ROLE.ADMIN, ROLE.SUPER_ADMIN])(
    'offers the four platform tabs to role %s and never loads sub-accounts',
    async (role) => {
      useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
      await renderPage()

      await waitFor(() =>
        expect(billApi.listPayablePullTasks).toHaveBeenCalledTimes(1)
      )
      expect(tabNames()).toEqual([
        'Channel Usage Pulls',
        'Channel Usage Details',
        'Provider Bills',
        'Settlement Methods',
      ])
      expect(subAccountApi.getSubAccountOptions).not.toHaveBeenCalled()
    }
  )

  it('offers the provider its two sub-account tabs after the provider bills', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 5, username: 'alice', role: ROLE.CHANNEL_SUPPLIER })
    await renderPage()

    await waitFor(() =>
      expect(billApi.listPayableUsages).toHaveBeenCalledTimes(1)
    )
    expect(tabNames()).toEqual([
      'Channel Usage Details',
      'Provider Bills',
      'Sub-account Details',
      'Sub-account Bills',
    ])
  })

  it('offers a sub-account only the usage details and the provider bills', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 4, username: 'sub', role: ROLE.SUPPLIER_SUB_ACCOUNT })
    await renderPage()

    await waitFor(() =>
      expect(billApi.listPayableUsages).toHaveBeenCalledTimes(1)
    )
    expect(tabNames()).toEqual(['Channel Usage Details', 'Provider Bills'])
    expect(billApi.getPayableBillOptions).not.toHaveBeenCalled()
    expect(subAccountApi.getSubAccountOptions).not.toHaveBeenCalled()
  })

  it('offers platform finance only the provider bills', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 3, username: 'fin', role: ROLE.PLATFORM_FINANCE })
    await renderPage()

    await waitFor(() =>
      expect(billApi.listPayableProviderBills).toHaveBeenCalledTimes(1)
    )
    expect(tabNames()).toEqual(['Provider Bills'])
  })

  it.each(['subAccountUsages', 'subAccountBills'])(
    'shows a sub-account the usage details when the URL asks for the %s tab',
    async (tab) => {
      useAuthStore.getState().auth.setUser({
        id: 4,
        username: 'sub',
        role: ROLE.SUPPLIER_SUB_ACCOUNT,
      })
      await renderPage(`/payable-bills/?tab=${tab}`)

      await waitFor(() =>
        expect(billApi.listPayableUsages).toHaveBeenCalledTimes(1)
      )
      expect(billApi.listPayableSubAccountUsages).not.toHaveBeenCalled()
      expect(billApi.listPayableSubAccountBills).not.toHaveBeenCalled()
    }
  )

  it('shows the pulls when an administrator asks for a sub-account tab', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
    await renderPage('/payable-bills/?tab=subAccountBills')

    await waitFor(() =>
      expect(billApi.listPayablePullTasks).toHaveBeenCalledTimes(1)
    )
    expect(billApi.listPayableSubAccountBills).not.toHaveBeenCalled()
  })
})

describe('PayableBills page for a provider', () => {
  beforeEach(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 5, username: 'alice', role: ROLE.CHANNEL_SUPPLIER })
  })

  it('loads the sub-account details with only the sub-account filter, without myself', async () => {
    await renderPage(
      `/payable-bills/${defaultStringifySearch({
        tab: 'subAccountUsages',
        subAccounts: ['0', '9'],
      })}`
    )

    await waitFor(() =>
      expect(billApi.listPayableSubAccountUsages).toHaveBeenCalledWith(
        expect.objectContaining({ sub_account_ids: [9] })
      )
    )
    expect(billApi.listPayableUsages).not.toHaveBeenCalled()
  })

  it('loads the sub-account bills when their tab is clicked', async () => {
    await renderPage()
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('tab', { name: 'Sub-account Bills' })
    )

    await waitFor(() =>
      expect(billApi.listPayableSubAccountBills).toHaveBeenCalledTimes(1)
    )
  })

  it('sends the sub-account filter of the URL, myself included, with the usage details', async () => {
    await renderPage(
      `/payable-bills/${defaultStringifySearch({
        tab: 'usages',
        subAccounts: ['0', '9'],
      })}`
    )

    await waitFor(() =>
      expect(billApi.listPayableUsages).toHaveBeenCalledWith(
        expect.objectContaining({ sub_account_ids: [0, 9], site_ids: [] })
      )
    )
  })

  it('does not send the sub-account filter with the provider bills', async () => {
    await renderPage(
      `/payable-bills/${defaultStringifySearch({
        tab: 'providers',
        subAccounts: ['9'],
      })}`
    )

    await waitFor(() =>
      expect(billApi.listPayableProviderBills).toHaveBeenCalledTimes(1)
    )
    expect(
      vi.mocked(billApi.listPayableProviderBills).mock.calls[0][0]
    ).not.toHaveProperty('sub_account_ids')
    expect(
      screen.queryByRole('button', { name: /Sub-account/ })
    ).not.toBeInTheDocument()
  })

  it('offers myself and every sub-account on the usage details, deleted ones marked', async () => {
    await renderPage()
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: /Sub-account/ }))

    expect(
      await screen.findByRole('option', { name: /Myself/ })
    ).toBeInTheDocument()
    expect(screen.getByRole('option', { name: /sub-a/ })).toBeInTheDocument()
    expect(
      screen.getByRole('option', { name: /sub-b \(deleted\)/ })
    ).toBeInTheDocument()
  })

  it('has no Myself option on the sub-account details', async () => {
    await renderPage('/payable-bills/?tab=subAccountUsages')
    const user = userEvent.setup()

    await user.click(await screen.findByRole('button', { name: /Sub-account/ }))

    expect(await screen.findByRole('option', { name: /sub-a/ })).toBeVisible()
    expect(
      screen.queryByRole('option', { name: /Myself/ })
    ).not.toBeInTheDocument()
  })
})

describe('PayableBills page', () => {
  it('reloads the pull tasks when Refresh is clicked', async () => {
    await renderPage()
    const user = userEvent.setup()
    await waitFor(() =>
      expect(billApi.listPayablePullTasks).toHaveBeenCalledTimes(1)
    )
    const refresh = screen.getByRole('button', { name: 'Refresh' })
    await waitFor(() => expect(refresh).toBeEnabled())

    await user.click(refresh)

    await waitFor(() =>
      expect(billApi.listPayablePullTasks).toHaveBeenCalledTimes(2)
    )
  })

  it('loads the channel usage details on the usages tab', async () => {
    await renderPage('/payable-bills/?tab=usages')

    await waitFor(() =>
      expect(billApi.listPayableUsages).toHaveBeenCalledTimes(1)
    )
    expect(billApi.listPayablePullTasks).not.toHaveBeenCalled()
  })

  it('loads the provider bills on the providers tab', async () => {
    await renderPage('/payable-bills/?tab=providers')

    await waitFor(() =>
      expect(billApi.listPayableProviderBills).toHaveBeenCalledTimes(1)
    )
    expect(billApi.listPayableUsages).not.toHaveBeenCalled()
  })

  it('loads the settlement methods on the settlements tab', async () => {
    await renderPage('/payable-bills/?tab=settlements')

    await waitFor(() =>
      expect(billApi.listPayableSettlementMethods).toHaveBeenCalledTimes(1)
    )
    expect(billApi.listPayablePullTasks).not.toHaveBeenCalled()
    expect(billApi.listPayableUsages).not.toHaveBeenCalled()
    expect(billApi.listPayableProviderBills).not.toHaveBeenCalled()
  })

  it('opens the settlements tab from its first page when its tab is clicked', async () => {
    const router = await renderPage(
      `/payable-bills/${defaultStringifySearch({
        tab: 'providers',
        page: 3,
        providers: ['5'],
      })}`
    )
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('tab', { name: 'Settlement Methods' })
    )

    await waitFor(() =>
      expect(router.state.location.search).toEqual({
        tab: 'settlements',
        providers: ['5'],
      })
    )
    await waitFor(() =>
      expect(billApi.listPayableSettlementMethods).toHaveBeenCalledTimes(1)
    )
  })

  it('starts the next tab from its first page and keeps the shared filters', async () => {
    const router = await renderPage(
      `/payable-bills/${defaultStringifySearch({
        tab: 'pulls',
        page: 3,
        start: 20261101,
        sites: ['2'],
      })}`
    )
    const user = userEvent.setup()

    await user.click(
      await screen.findByRole('tab', { name: 'Channel Usage Details' })
    )

    await waitFor(() =>
      expect(router.state.location.search).toEqual({
        tab: 'usages',
        start: 20261101,
        sites: ['2'],
      })
    )
  })
})

describe('PayableBills page for a channel supplier', () => {
  beforeEach(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 5, username: 'alice', role: ROLE.CHANNEL_SUPPLIER })
  })

  it('offers no platform tabs and starts on the channel usage details', async () => {
    await renderPage()

    await waitFor(() =>
      expect(billApi.listPayableUsages).toHaveBeenCalledTimes(1)
    )
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Channel Usage Details',
      'Provider Bills',
      'Sub-account Details',
      'Sub-account Bills',
    ])
    expect(
      screen.getByRole('tab', { name: 'Channel Usage Details' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(billApi.listPayablePullTasks).not.toHaveBeenCalled()
  })

  it.each(['pulls', 'settlements'])(
    'shows the channel usage details when the URL asks for the %s tab',
    async (tab) => {
      await renderPage(`/payable-bills/?tab=${tab}`)

      await waitFor(() =>
        expect(billApi.listPayableUsages).toHaveBeenCalledTimes(1)
      )
      expect(billApi.listPayablePullTasks).not.toHaveBeenCalled()
      expect(billApi.listPayableSettlementMethods).not.toHaveBeenCalled()
    }
  )

  it('loads the provider bills when the Provider Bills tab is clicked', async () => {
    await renderPage()
    const user = userEvent.setup()

    await user.click(await screen.findByRole('tab', { name: 'Provider Bills' }))

    await waitFor(() =>
      expect(billApi.listPayableProviderBills).toHaveBeenCalledTimes(1)
    )
  })
})

describe('PayableBills page for a platform finance user', () => {
  beforeEach(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 3, username: 'fin', role: ROLE.PLATFORM_FINANCE })
  })

  it('offers only the Provider Bills tab and loads the site and provider options', async () => {
    await renderPage()

    await waitFor(() =>
      expect(billApi.listPayableProviderBills).toHaveBeenCalledTimes(1)
    )
    await waitFor(() =>
      expect(billApi.getPayableBillOptions).toHaveBeenCalledTimes(1)
    )
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Provider Bills',
    ])
  })

  it.each(['pulls', 'usages', 'settlements'])(
    'shows the provider bills when the URL asks for the %s tab',
    async (tab) => {
      await renderPage(`/payable-bills/?tab=${tab}`)

      await waitFor(() =>
        expect(billApi.listPayableProviderBills).toHaveBeenCalledTimes(1)
      )
      expect(billApi.listPayablePullTasks).not.toHaveBeenCalled()
      expect(billApi.listPayableUsages).not.toHaveBeenCalled()
      expect(billApi.listPayableSettlementMethods).not.toHaveBeenCalled()
    }
  )
})

describe('payable bills route', () => {
  it('lets platform finance users in', () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 3, username: 'fin', role: ROLE.PLATFORM_FINANCE })
    const beforeLoad = PayableBillsRoute.options.beforeLoad as () => void

    expect(() => beforeLoad()).not.toThrow()
  })

  it('lets provider sub-accounts in', () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 4, username: 'sub', role: ROLE.SUPPLIER_SUB_ACCOUNT })
    const beforeLoad = PayableBillsRoute.options.beforeLoad as () => void

    expect(() => beforeLoad()).not.toThrow()
  })

  it('redirects ordinary users', () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 2, username: 'u', role: ROLE.USER })
    const beforeLoad = PayableBillsRoute.options.beforeLoad as () => void

    expect(() => beforeLoad()).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })
})
