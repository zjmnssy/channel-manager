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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { HEADER_NAV_DEFAULT, serializeHeaderNavModules } from '../config'
import { HeaderNavigationSection } from '../header-navigation-section'

const savedConfig = {
  ...HEADER_NAV_DEFAULT,
  home: false,
  about: true,
  pricing: { enabled: false, requireAuth: true },
  rankings: { enabled: true, requireAuth: true },
  customModule: true,
}

function NavigationSettingsFixture() {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <HeaderNavigationSection
        config={savedConfig}
        initialSerialized={serializeHeaderNavModules(savedConfig)}
      />
    </SettingsPageProvider>
  )
}

function renderNavigationSettings() {
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <NavigationSettingsFixture />
    </QueryClientProvider>
  )
}

afterEach(() => vi.restoreAllMocks())

it('omits the home and about switches while retaining page access controls', () => {
  renderNavigationSettings()

  expect(screen.queryByRole('switch', { name: 'Home' })).not.toBeInTheDocument()
  expect(
    screen.queryByRole('switch', { name: 'About' })
  ).not.toBeInTheDocument()
  expect(screen.getByRole('switch', { name: 'Model Square' })).not.toBeChecked()
  expect(screen.getByRole('switch', { name: 'Rankings' })).toBeChecked()
})

it('preserves the hidden settings when resetting and saving navigation', async () => {
  const request = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const user = userEvent.setup()
  renderNavigationSettings()

  await user.click(screen.getByRole('button', { name: 'Reset to default' }))
  await user.click(screen.getByRole('button', { name: 'Save navigation' }))

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith('/api/option/', {
      key: 'HeaderNavModules',
      value: serializeHeaderNavModules({
        ...savedConfig,
        pricing: HEADER_NAV_DEFAULT.pricing,
        rankings: HEADER_NAV_DEFAULT.rankings,
      }),
    })
  )
})
