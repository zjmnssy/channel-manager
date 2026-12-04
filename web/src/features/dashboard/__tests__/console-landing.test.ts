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
import { QueryClient } from '@tanstack/react-query'
import { createMemoryHistory, createRouter } from '@tanstack/react-router'
import { waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { getAffiliateCode } from '@/features/auth/lib/storage'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as ConsoleEntryRoute } from '@/routes/_authenticated/dashboard/index'
import { Route as SiteEntryRoute } from '@/routes/index'
import { routeTree } from '@/routeTree.gen'
import { type AuthUser, useAuthStore } from '@/stores/auth-store'

describe('site entry route', () => {
  const beforeLoad = SiteEntryRoute.options.beforeLoad as (context: {
    location: { searchStr: string }
    preload: boolean
  }) => void

  afterEach(() => {
    localStorage.removeItem('aff')
    useAuthStore.setState(useAuthStore.getInitialState(), true)
  })

  function createSiteRouter(initialEntry: string) {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: { status: true } },
    })
    return createRouter({
      routeTree,
      context: { queryClient: new QueryClient() },
      history: createMemoryHistory({ initialEntries: [initialEntry] }),
    })
  }

  it('asks a guest to sign in for the console and preserves an old invite link', async () => {
    useAuthStore.getState().auth.reset('complete')
    const router = createSiteRouter(
      '/?aff=invite-42&redirect=https://example.org'
    )

    await router.load()

    await waitFor(() => expect(router.state.location.pathname).toBe('/sign-in'))
    expect(router.state.location.search).toMatchObject({
      redirect: '/dashboard',
    })
    expect(getAffiliateCode()).toBe('invite-42')
  })

  it('takes a signed-in ordinary user from the root path to usage logs', async () => {
    const now = Math.floor(Date.now() / 1000)
    useAuthStore.getState().auth.setBundle({
      access_token: 'test-token',
      token_type: 'Bearer',
      access_expires_at: now + 600,
      user: { id: 1, username: 'user', role: ROLE.USER },
      session: {
        sid: 'test-session',
        current: true,
        login_method: 'password',
        ip: '',
        user_agent: '',
        created_at: now,
        last_active_at: now,
        expires_at: now + 3600,
      },
    })
    const router = createSiteRouter('/')

    await router.load()

    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/usage-logs/common')
    )
  })

  it('does not save the affiliate code when the link is only preloaded', () => {
    expect(() =>
      beforeLoad({
        location: { searchStr: '?aff=invite-42' },
        preload: true,
      })
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/dashboard', replace: true }),
      })
    )
    expect(getAffiliateCode()).toBe('')
  })
})

// Every sign-in and every "Console" link opens /dashboard; Overview and
// Dashboard are hidden from the menus, so the route picks the landing page.
describe('console entry route', () => {
  afterEach(() => {
    useAuthStore.setState(useAuthStore.getInitialState(), true)
  })

  // The session's admin_permissions is the effective matrix, so an
  // administrator carries the channel read grant from the role baseline.
  const channelUsers: Array<[string, AuthUser]> = [
    [
      'an administrator',
      {
        id: 1,
        username: 'admin',
        role: ROLE.ADMIN,
        permissions: { admin_permissions: { channel: { read: true } } },
      },
    ],
    [
      'the super administrator',
      { id: 2, username: 'root', role: ROLE.SUPER_ADMIN },
    ],
    [
      'a channel supplier with channel read access',
      {
        id: 3,
        username: 'supplier',
        role: ROLE.CHANNEL_SUPPLIER,
        permissions: { admin_permissions: { channel: { read: true } } },
      },
    ],
  ]

  it.each(channelUsers)('sends %s to Channels', (_, user) => {
    useAuthStore.getState().auth.setUser(user)
    const beforeLoad = ConsoleEntryRoute.options.beforeLoad as () => void

    expect(() => beforeLoad()).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/channels' }),
      })
    )
  })

  const otherUsers: Array<[string, AuthUser]> = [
    ['a common user', { id: 4, username: 'user', role: ROLE.USER }],
    [
      'a channel supplier without channel read access',
      { id: 5, username: 'supplier', role: ROLE.CHANNEL_SUPPLIER },
    ],
    [
      'an administrator whose channel read access was revoked',
      {
        id: 6,
        username: 'admin2',
        role: ROLE.ADMIN,
        permissions: { admin_permissions: { channel: { read: false } } },
      },
    ],
  ]

  it.each(otherUsers)('sends %s to Usage Logs', (_, user) => {
    useAuthStore.getState().auth.setUser(user)
    const beforeLoad = ConsoleEntryRoute.options.beforeLoad as () => void

    expect(() => beforeLoad()).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({
          to: '/usage-logs/$section',
          params: { section: 'common' },
        }),
      })
    )
  })

  it('sends a platform finance user to the daily receivable bills', () => {
    // A channel read grant must not send platform finance to Channels.
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'finance',
      role: ROLE.PLATFORM_FINANCE,
      permissions: { admin_permissions: { channel: { read: true } } },
    })
    const beforeLoad = ConsoleEntryRoute.options.beforeLoad as () => void

    expect(() => beforeLoad()).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({
          to: '/receivable-bills',
          search: { tab: 'daily' },
        }),
      })
    )
  })
})
