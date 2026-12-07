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
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from 'vitest'

import { api } from '@/lib/api'

import type { ThirdPartySite } from '../../types'
import { ThirdPartySiteEnableDialog } from '../third-party-site-enable-dialog'

const site: ThirdPartySite = {
  id: 1,
  name: 'Site A',
  group: '',
  type: 'newapi',
  base_url: 'https://site-a.example.com',
  remote_user_role: 'admin',
  remote_user_id: 7,
  receivable_discount: 1,
  bill_start_date: 20261110,
  disabled_at: 1795368600,
  created_time: 1,
  updated_time: 1,
}

let client: QueryClient
let onOpenChange: Mock<(open: boolean) => void>

function wrap(open: boolean, currentSite: ThirdPartySite = site) {
  return (
    <QueryClientProvider client={client}>
      <ThirdPartySiteEnableDialog
        open={open}
        onOpenChange={onOpenChange}
        site={currentSite}
      />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  // Beijing 2026-11-26 12:00; the assertions below use Beijing dates.
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-11-26T04:00:00Z'))
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  onOpenChange = vi.fn()
})

afterEach(() => {
  vi.useRealTimers()
})

describe('ThirdPartySiteEnableDialog', () => {
  it('defaults to the day the site was disabled on', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: site },
    })
    const user = userEvent.setup()
    render(wrap(true))

    expect(screen.getByLabelText('Recovery start date')).toHaveTextContent(
      '2026-11-23'
    )
    await user.click(screen.getByRole('button', { name: 'Enable' }))

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/third_party_site/1/enable', {
        recover_from_date: 20261123,
      })
    )
  })

  it('uses the disable time when the site is disabled after the dialog mounted', () => {
    const view = render(wrap(false, { ...site, disabled_at: 0 }))
    view.rerender(wrap(true, { ...site }))

    expect(screen.getByLabelText('Recovery start date')).toHaveTextContent(
      '2026-11-23'
    )
  })

  it('submits the picked day', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: site },
    })
    const user = userEvent.setup()
    render(wrap(true))

    await user.click(screen.getByLabelText('Recovery start date'))
    await user.click(
      await screen.findByRole('button', { name: /November 20th, 2026/ })
    )
    await user.click(screen.getByRole('button', { name: 'Enable' }))

    await waitFor(() =>
      expect(post).toHaveBeenCalledWith('/api/third_party_site/1/enable', {
        recover_from_date: 20261120,
      })
    )
  })

  it('does not offer days before the bill start date or after today', async () => {
    const user = userEvent.setup()
    render(wrap(true))

    await user.click(screen.getByLabelText('Recovery start date'))

    expect(
      await screen.findByRole('button', { name: /November 9th, 2026/ })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: /November 27th, 2026/ })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: /November 10th, 2026/ })
    ).toBeEnabled()
  })

  it('shows a recovery date error from the server under the date field', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        success: false,
        message:
          'Recovery start date cannot be earlier than the bill start date',
        message_key:
          'Recovery start date cannot be earlier than the bill start date',
        field: 'recover_from_date',
      },
    })
    const user = userEvent.setup()
    render(wrap(true))

    await user.click(screen.getByRole('button', { name: 'Enable' }))

    expect(
      await screen.findByText(
        'Recovery start date cannot be earlier than the bill start date'
      )
    ).toBeInTheDocument()
    expect(screen.getByLabelText('Recovery start date')).toHaveAttribute(
      'aria-invalid',
      'true'
    )
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })
})
