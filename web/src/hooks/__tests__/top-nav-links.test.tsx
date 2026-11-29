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
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it } from 'vitest'

import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { type AuthUser, useAuthStore } from '@/stores/auth-store'

import { useTopNavLinks } from '../use-top-nav-links'

// Every header module is enabled and open to visitors, so only the role
// decides which links appear.
const ALL_HEADER_NAV_MODULES = {
  home: true,
  console: true,
  pricing: { enabled: true, requireAuth: false },
  rankings: { enabled: true, requireAuth: false },
  docs: true,
  about: true,
}

afterEach(() => {
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

function topNavHrefsFor(
  user: AuthUser,
  headerNavModules = ALL_HEADER_NAV_MODULES
) {
  useAuthStore.getState().auth.setUser(user)
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, {
    HeaderNavModules: JSON.stringify(headerNavModules),
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const { result } = renderHook(() => useTopNavLinks(), { wrapper: Wrapper })
  return result.current.map((link) => link.href)
}

describe('top navigation links by role', () => {
  it('offers a platform finance user only the console', () => {
    expect(
      topNavHrefsFor({
        id: 7,
        username: 'finance',
        role: ROLE.PLATFORM_FINANCE,
      })
    ).toEqual(['/dashboard'])
  })

  it('offers a platform finance user no links when the console module is off', () => {
    expect(
      topNavHrefsFor(
        { id: 7, username: 'finance', role: ROLE.PLATFORM_FINANCE },
        { ...ALL_HEADER_NAV_MODULES, console: false }
      )
    ).toEqual([])
  })

  it('offers a common user every enabled header module', () => {
    expect(
      topNavHrefsFor({ id: 1, username: 'alice', role: ROLE.USER })
    ).toEqual(['/', '/dashboard', '/pricing', '/rankings', '/docs', '/about'])
  })
})
