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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { type AuthUser, useAuthStore } from '@/stores/auth-store'

import { ProfileDropdown } from '../profile-dropdown'

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
})

afterEach(() => {
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

// The wallet and personal modules are enabled; Security & Access is visible
// by default.
async function openAccountMenuAs(user: AuthUser) {
  useAuthStore.getState().auth.setUser(user)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, {
    SidebarModulesAdmin: JSON.stringify({
      personal: { enabled: true, topup: true, personal: true },
    }),
  })
  const router = createRouter({
    routeTree: createRootRoute({ component: ProfileDropdown }),
    history: createMemoryHistory({ initialEntries: ['/profile'] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )

  await userEvent.click(await screen.findByRole('button'))
}

const financeUser: AuthUser = {
  id: 7,
  username: 'finance',
  role: ROLE.PLATFORM_FINANCE,
}

test('the account menu offers no Wallet entry even when the wallet module is enabled', async () => {
  await openAccountMenuAs({ id: 1, username: 'alice', role: ROLE.USER })
  const entries = (await screen.findAllByRole('menuitem')).map(
    (item) => item.textContent
  )

  expect(entries).toContain('Profile')
  expect(entries).not.toContain('Wallet')
  expect(entries).not.toContain('Change Password')
})

test('a platform finance user is offered only Change Password and Sign out', async () => {
  await openAccountMenuAs(financeUser)
  const entries = (await screen.findAllByRole('menuitem')).map(
    (item) => item.textContent
  )

  expect(entries).toEqual(['Change Password', 'Sign out'])
})

test('Change Password opens the change password dialog', async () => {
  await openAccountMenuAs(financeUser)

  await userEvent.click(
    await screen.findByRole('menuitem', { name: 'Change Password' })
  )

  expect(
    await screen.findByRole('dialog', { name: 'Change Password' })
  ).toBeInTheDocument()
})
