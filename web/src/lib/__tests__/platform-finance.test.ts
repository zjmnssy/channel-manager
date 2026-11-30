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
import { afterEach, describe, expect, it, vi } from 'vitest'

import { isPlatformFinancePath } from '@/lib/platform-finance'
import { ROLE } from '@/lib/roles'
import { Route as AuthenticatedRoute } from '@/routes/_authenticated/route'
import { type AuthUser, useAuthStore } from '@/stores/auth-store'

// The layout guard asks the server only when memory holds no session; each
// test puts the signed-in user in memory itself.
vi.mock('@/lib/auth-session', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/auth-session')>()),
  resolveAuthentication: vi.fn().mockResolvedValue(undefined),
}))

describe('platform finance paths', () => {
  it.each([
    '/dashboard',
    '/receivable-bills',
    '/receivable-bills/',
    '/payable-bills/',
    '/errors/forbidden',
  ])('lets a platform finance user open %s', (pathname) => {
    expect(isPlatformFinancePath(pathname)).toBe(true)
  })

  it.each([
    '/usage-logs/common',
    '/profile',
    '/security',
    '/channels',
    '/dashboard/overview',
    '/receivable-bills-old',
  ])('keeps a platform finance user out of %s', (pathname) => {
    expect(isPlatformFinancePath(pathname)).toBe(false)
  })
})

describe('authenticated layout guard', () => {
  type LayoutBeforeLoad = (context: {
    location: { pathname: string; href: string }
  }) => Promise<void>

  const financeUser: AuthUser = {
    id: 7,
    username: 'finance',
    role: ROLE.PLATFORM_FINANCE,
  }

  afterEach(() => {
    useAuthStore.setState(useAuthStore.getInitialState(), true)
  })

  function enterConsoleAs(user: AuthUser, pathname: string) {
    useAuthStore.setState((state) => ({
      auth: { ...state.auth, user, accessToken: 'token' },
    }))
    const beforeLoad = AuthenticatedRoute.options.beforeLoad as LayoutBeforeLoad
    return beforeLoad({ location: { pathname, href: pathname } })
  }

  it('sends a platform finance user following a stale sign-in redirect to the 403 page', async () => {
    await expect(
      enterConsoleAs(financeUser, '/usage-logs/common')
    ).rejects.toEqual(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })

  it('lets a platform finance user open the receivable bills', async () => {
    await expect(
      enterConsoleAs(financeUser, '/receivable-bills/')
    ).resolves.toBeUndefined()
  })

  it('lets a common user open the usage logs', async () => {
    await expect(
      enterConsoleAs(
        { id: 1, username: 'alice', role: ROLE.USER },
        '/usage-logs/common'
      )
    ).resolves.toBeUndefined()
  })
})
