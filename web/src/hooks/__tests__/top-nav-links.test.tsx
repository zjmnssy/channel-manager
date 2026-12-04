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
import { render, renderHook, screen, within } from '@testing-library/react'
import { createInstance } from 'i18next'
import type { ReactNode } from 'react'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { PublicNavigation } from '@/components/layout/components/public-navigation'
import { SystemBrand } from '@/components/layout/components/system-brand'
import zhCN from '@/i18n/locales/zh.json'
import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { type AuthUser, useAuthStore } from '@/stores/auth-store'

import { useTopNavLinks } from '../use-top-nav-links'

// Saved settings can still enable every header module.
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
  user: AuthUser | null,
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

describe('top navigation links', () => {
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

  it.each([
    ['ordinary user', ROLE.USER],
    ['channel supplier', ROLE.CHANNEL_SUPPLIER],
    ['administrator', ROLE.ADMIN],
    ['super administrator', ROLE.SUPER_ADMIN],
  ])(
    'only offers console and docs to a %s when all modules are enabled',
    (_, role) => {
      expect(topNavHrefsFor({ id: 1, username: 'alice', role })).toEqual([
        '/dashboard',
        '/docs',
      ])
    }
  )

  it('only offers console and docs to guests when all modules are enabled', () => {
    expect(topNavHrefsFor(null)).toEqual(['/dashboard', '/docs'])
  })

  it('renders the console link and hides the four entries in Simplified Chinese', async () => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const i18n = createInstance()
    await i18n.init({ lng: 'zhCN', resources: { zhCN } })
    const client = new QueryClient()
    client.setQueryData(STATUS_QUERY_KEY, {
      system_name: 'Test Gateway',
      HeaderNavModules: JSON.stringify(ALL_HEADER_NAV_MODULES),
    })
    const router = createRouter({
      routeTree: createRootRoute({
        component: () => (
          <>
            <header>
              <SystemBrand variant='inline' />
            </header>
            <PublicNavigation />
          </>
        ),
      }),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })

    await router.load()
    render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={client}>
          <RouterProvider router={router} />
        </QueryClientProvider>
      </I18nextProvider>
    )

    const brand = within(await screen.findByRole('banner'))
    expect(brand.getByRole('link', { name: '控制台' })).toHaveAttribute(
      'href',
      '/dashboard'
    )
    const nav = within(screen.getByRole('navigation'))
    expect(nav.getByRole('link', { name: '控制台' })).toHaveAttribute(
      'href',
      '/dashboard'
    )
    expect(nav.getAllByRole('link').map((link) => link.textContent)).toEqual([
      '控制台',
      '文档',
    ])
  })
})
