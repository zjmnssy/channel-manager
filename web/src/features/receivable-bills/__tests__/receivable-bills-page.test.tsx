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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { receivableBillsSearchSchema } from '@/routes/_authenticated/receivable-bills/index'
import { useAuthStore } from '@/stores/auth-store'

import { ReceivableBills } from '..'
import * as billApi from '../api'
import * as reminderApi from '../reminders/api'

vi.mock('../api')
vi.mock('../reminders/api')
// VChart cannot be loaded under node.
vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))

const clients: QueryClient[] = []

async function renderPage(initialUrl = '/receivable-bills/') {
  vi.mocked(billApi.listReceivableBills).mockResolvedValue({
    success: true,
    data: { items: [], total: 0, page: 1, page_size: 10 },
  })
  vi.mocked(billApi.listReceivableBillSites).mockResolvedValue({
    success: true,
    data: [],
  })
  vi.mocked(billApi.getReceivableBillTrend).mockResolvedValue({
    success: true,
    data: { view: 'day', labels: [], series: [], missing_count: 0 },
  })
  vi.mocked(reminderApi.listReminders).mockResolvedValue({
    success: true,
    data: [],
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
    path: 'receivable-bills/',
    validateSearch: receivableBillsSearchSchema,
    component: ReceivableBills,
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
  vi.mocked(billApi.listReceivableBills).mockReset()
  vi.mocked(billApi.listReceivableBillSites).mockReset()
  vi.mocked(billApi.getReceivableBillTrend).mockReset()
  vi.mocked(reminderApi.listReminders).mockReset()
})

describe('ReceivableBills page for a platform finance user', () => {
  beforeEach(() => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 3, username: 'fin', role: ROLE.PLATFORM_FINANCE })
  })

  it('shows a platform finance user only the Daily Bills tab', async () => {
    await renderPage()

    await waitFor(() => expect(billApi.listReceivableBills).toHaveBeenCalled())
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Daily Bills',
    ])
    expect(billApi.getReceivableBillTrend).not.toHaveBeenCalled()
  })

  it('shows a platform finance user the daily bills when the URL asks for the trend', async () => {
    await renderPage('/receivable-bills/?tab=trend')

    await waitFor(() => expect(billApi.listReceivableBills).toHaveBeenCalled())
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Daily Bills',
    ])
    expect(billApi.getReceivableBillTrend).not.toHaveBeenCalled()
  })

  it('shows a platform finance user the daily bills when the URL asks for the reminders', async () => {
    await renderPage('/receivable-bills/?tab=reminders')

    await waitFor(() => expect(billApi.listReceivableBills).toHaveBeenCalled())
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Daily Bills',
    ])
    expect(reminderApi.listReminders).not.toHaveBeenCalled()
  })
})

describe('ReceivableBills page for the super administrator', () => {
  it('keeps all three tabs for the super administrator', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
    await renderPage()

    await waitFor(() => expect(screen.getAllByRole('tab')).toHaveLength(3))
    expect(screen.getAllByRole('tab').map((tab) => tab.textContent)).toEqual([
      'Consumption Trend',
      'Daily Bills',
      'Bill Reminders',
    ])
  })

  it('lists the reminders on the Bill Reminders tab', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'root', role: ROLE.SUPER_ADMIN })
    await renderPage('/receivable-bills/?tab=reminders')

    expect(
      await screen.findByText('No bill reminders configured yet.')
    ).toBeInTheDocument()
    expect(reminderApi.listReminders).toHaveBeenCalled()
  })
})
