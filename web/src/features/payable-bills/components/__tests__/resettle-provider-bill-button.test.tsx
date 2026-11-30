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
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, describe, expect, it, vi } from 'vitest'

import * as billApi from '../../api'
import type { PayableProviderBill, PayableResettleResult } from '../../types'
import { ResettleProviderBillButton } from '../resettle-provider-bill-button'

vi.mock('../../api')
vi.mock('sonner', () => ({
  toast: { success: vi.fn(), warning: vi.fn(), error: vi.fn() },
}))

const bill: PayableProviderBill = {
  bill_date: 20261123,
  provider_id: 5,
  provider_name: 'alice',
  settlement_method: 'channel',
  amount: '12.345678',
  discount: 0.8,
  discount_mixed: false,
  discount_missing: false,
  payable_amount: '9.876542',
}

const usageResult: PayableResettleResult = {
  provider_id: 5,
  bill_date: 20261123,
  settlement_method: 'usage',
  usage_sites: 2,
  unsynced_sites: 0,
  deleted_sites: 0,
  moved_sites: 0,
}

const USAGE_DONE =
  'Re-settled by usage details; {{count}} sites are settled by daily bills'
const UNSYNCED_WARNING =
  '{{count}} sites have daily bills for this day that have not synced successfully; they are settled by channel details for now'
const DELETED_WARNING = '{{count}} deleted sites keep their previous settlement'
const MOVED_WARNING =
  '{{count}} sites now belong to other providers; their records for this day were moved to those providers, whose bills change as well'

async function renderButton(target: PayableProviderBill = bill) {
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: {}, initAsync: false })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <ResettleProviderBillButton bill={target} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  return userEvent.setup()
}

async function confirmResettle(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Re-settle' }))
  await user.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Re-settle',
    })
  )
}

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

describe('ResettleProviderBillButton', () => {
  it('asks for confirmation naming the provider and date before re-settling', async () => {
    vi.mocked(billApi.resettlePayableProviderBill).mockResolvedValue({
      success: true,
      data: usageResult,
    })
    const user = await renderButton()

    await user.click(screen.getByRole('button', { name: 'Re-settle' }))

    const dialog = await screen.findByRole('alertdialog')
    expect(
      within(dialog).getByText('Re-settle the bill of alice on 2026-11-23?')
    ).toBeInTheDocument()
    expect(billApi.resettlePayableProviderBill).not.toHaveBeenCalled()

    await user.click(within(dialog).getByRole('button', { name: 'Re-settle' }))

    await waitFor(() =>
      expect(billApi.resettlePayableProviderBill).toHaveBeenCalledWith(
        5,
        20261123
      )
    )
    expect(billApi.resettlePayableProviderBill).toHaveBeenCalledTimes(1)
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
  })

  it('reports how many sites are settled by daily bills after re-settling by usage details', async () => {
    vi.mocked(billApi.resettlePayableProviderBill).mockResolvedValue({
      success: true,
      data: usageResult,
    })
    const user = await renderButton()

    await confirmResettle(user)

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        USAGE_DONE.replace('{{count}}', '2')
      )
    )
    expect(toast.warning).not.toHaveBeenCalled()
  })

  it('reports re-settling by channel details', async () => {
    vi.mocked(billApi.resettlePayableProviderBill).mockResolvedValue({
      success: true,
      data: { ...usageResult, settlement_method: 'channel', usage_sites: 0 },
    })
    const user = await renderButton()

    await confirmResettle(user)

    await waitFor(() =>
      expect(toast.success).toHaveBeenCalledWith(
        'Re-settled by channel details'
      )
    )
  })

  it('warns about sites with unsynced daily bills and deleted sites', async () => {
    vi.mocked(billApi.resettlePayableProviderBill).mockResolvedValue({
      success: true,
      data: { ...usageResult, unsynced_sites: 1, deleted_sites: 2 },
    })
    const user = await renderButton()

    await confirmResettle(user)

    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        UNSYNCED_WARNING.replace('{{count}}', '1')
      )
    )
    expect(toast.warning).toHaveBeenCalledWith(
      DELETED_WARNING.replace('{{count}}', '2')
    )
    expect(toast.success).toHaveBeenCalledWith(
      USAGE_DONE.replace('{{count}}', '2')
    )
  })

  it('warns that records moved to other providers change their bills too', async () => {
    vi.mocked(billApi.resettlePayableProviderBill).mockResolvedValue({
      success: true,
      data: { ...usageResult, usage_sites: 1, moved_sites: 1 },
    })
    const user = await renderButton()

    await confirmResettle(user)

    await waitFor(() =>
      expect(toast.warning).toHaveBeenCalledWith(
        MOVED_WARNING.replace('{{count}}', '1')
      )
    )
    expect(toast.warning).toHaveBeenCalledTimes(1)
    expect(toast.success).toHaveBeenCalledWith(
      USAGE_DONE.replace('{{count}}', '1')
    )
  })

  it('shows the server reason once when re-settling is refused', async () => {
    vi.mocked(billApi.resettlePayableProviderBill).mockResolvedValue({
      success: false,
      message: 'The selected user is not a channel supplier',
    })
    const user = await renderButton()

    await confirmResettle(user)

    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith(
        'The selected user is not a channel supplier'
      )
    )
    expect(toast.error).toHaveBeenCalledTimes(1)
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('disables re-settling the unknown provider and explains why on keyboard focus', async () => {
    const user = await renderButton({
      ...bill,
      provider_id: 0,
      provider_name: '',
    })

    expect(screen.getByRole('button', { name: 'Re-settle' })).toBeDisabled()

    await user.tab()

    expect(
      await screen.findByText(
        'Bills of the unknown provider cannot be re-settled'
      )
    ).toBeInTheDocument()
  })
})
