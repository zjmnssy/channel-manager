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
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import {
  exportPayableProviderBills,
  exportPayableSubAccountBills,
  exportPayableSubAccountUsages,
  exportPayableUsages,
  listPayableSettlementMethods,
  listPayableSubAccountBills,
  listPayableSubAccountUsages,
  listPayableUsages,
  resettlePayableProviderBill,
  setPayableSettlementMethod,
} from '../api'

vi.mock('@/lib/api', () => ({
  api: { get: vi.fn(), put: vi.fn(), post: vi.fn() },
}))

const file = new Blob(['xlsx'], {
  type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
})

describe('payable bill exports', () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset()
    vi.mocked(api.get).mockResolvedValue({ data: file })
  })

  it('exports usages with the filter lists joined by commas', async () => {
    await expect(
      exportPayableUsages({
        start_date: 20261101,
        end_date: 20261123,
        site_ids: [1, 2],
        provider_ids: [0, 7],
      })
    ).resolves.toBe(file)

    expect(api.get).toHaveBeenCalledWith(
      '/api/payable_bill/usages/export',
      expect.objectContaining({
        params: {
          start_date: 20261101,
          end_date: 20261123,
          site_ids: '1,2',
          provider_ids: '0,7',
        },
        responseType: 'blob',
      })
    )
  })

  it('exports provider bills without the empty filter lists', async () => {
    await expect(
      exportPayableProviderBills({
        start_date: 20261101,
        end_date: 20261123,
        site_ids: [],
      })
    ).resolves.toBe(file)

    expect(api.get).toHaveBeenCalledWith(
      '/api/payable_bill/providers/export',
      expect.objectContaining({
        params: {
          start_date: 20261101,
          end_date: 20261123,
          site_ids: undefined,
          provider_ids: undefined,
        },
        responseType: 'blob',
      })
    )
  })
})

describe('payable sub-account requests', () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset()
    vi.mocked(api.get).mockResolvedValue({ data: file })
  })

  it('exports usages with the sub-account filter, myself as 0', async () => {
    await exportPayableUsages({
      start_date: 20261101,
      end_date: 20261123,
      sub_account_ids: [0, 9],
    })

    expect(api.get).toHaveBeenCalledWith(
      '/api/payable_bill/usages/export',
      expect.objectContaining({
        params: {
          start_date: 20261101,
          end_date: 20261123,
          site_ids: undefined,
          provider_ids: undefined,
          sub_account_ids: '0,9',
        },
      })
    )
  })

  it('never sends the sub-account filter with the provider bills', async () => {
    await exportPayableProviderBills({
      start_date: 20261101,
      end_date: 20261123,
      sub_account_ids: [9],
    })

    const params = vi.mocked(api.get).mock.calls[0][1]?.params
    expect(params).not.toHaveProperty('sub_account_ids')
  })

  it.each([
    {
      name: 'details',
      run: exportPayableSubAccountUsages,
      url: '/api/payable_bill/sub_account_usages/export',
    },
    {
      name: 'bills',
      run: exportPayableSubAccountBills,
      url: '/api/payable_bill/sub_account_bills/export',
    },
  ])(
    'exports the sub-account $name with dates and sub-accounts only',
    async ({ run, url }) => {
      await expect(
        run({
          start_date: 20261101,
          end_date: 20261123,
          site_ids: [3],
          sub_account_ids: [9, 10],
        })
      ).resolves.toBe(file)

      expect(api.get).toHaveBeenCalledWith(
        url,
        expect.objectContaining({
          params: {
            start_date: 20261101,
            end_date: 20261123,
            sub_account_ids: '9,10',
          },
          responseType: 'blob',
        })
      )
    }
  )

  it.each([
    {
      name: 'details',
      run: listPayableSubAccountUsages,
      url: '/api/payable_bill/sub_account_usages',
    },
    {
      name: 'bills',
      run: listPayableSubAccountBills,
      url: '/api/payable_bill/sub_account_bills',
    },
  ])('lists the sub-account $name with paging', async ({ run, url }) => {
    const page = {
      success: true,
      data: { page: 2, page_size: 20, total: 0, items: [] },
    }
    vi.mocked(api.get).mockResolvedValue({ data: page })

    await expect(
      run({
        p: 2,
        page_size: 20,
        start_date: 20261101,
        end_date: 20261123,
        sub_account_ids: [9],
      })
    ).resolves.toBe(page)

    expect(api.get).toHaveBeenCalledWith(url, {
      params: {
        p: 2,
        page_size: 20,
        start_date: 20261101,
        end_date: 20261123,
        sub_account_ids: '9',
      },
    })
  })

  it('lists usages with the sub-account filter joined by commas', async () => {
    vi.mocked(api.get).mockResolvedValue({ data: { success: true } })

    await listPayableUsages({
      p: 1,
      page_size: 10,
      start_date: 20261101,
      end_date: 20261123,
      sub_account_ids: [0],
    })

    expect(api.get).toHaveBeenCalledWith('/api/payable_bill/usages', {
      params: expect.objectContaining({ sub_account_ids: '0' }),
    })
  })
})

describe('payable settlement methods', () => {
  beforeEach(() => {
    vi.mocked(api.get).mockReset()
    vi.mocked(api.put).mockReset()
  })

  it('lists settlement methods with the filter lists joined by commas', async () => {
    const page = {
      success: true,
      data: { page: 2, page_size: 20, total: 0, items: [] },
    }
    vi.mocked(api.get).mockResolvedValue({ data: page })

    await expect(
      listPayableSettlementMethods({
        p: 2,
        page_size: 20,
        provider_ids: [5, 6],
        methods: ['usage'],
      })
    ).resolves.toBe(page)

    expect(api.get).toHaveBeenCalledWith(
      '/api/payable_bill/settlement_methods',
      {
        params: { p: 2, page_size: 20, provider_ids: '5,6', methods: 'usage' },
      }
    )
  })

  it('sends the settlement method in the request body', async () => {
    const response = {
      success: true,
      data: { provider_id: 6, method: 'usage', updated_time: 1764145211 },
    }
    vi.mocked(api.put).mockResolvedValue({ data: response })

    await expect(setPayableSettlementMethod(6, 'usage')).resolves.toBe(response)

    expect(api.put).toHaveBeenCalledWith(
      '/api/payable_bill/settlement_methods/6',
      { method: 'usage' }
    )
  })
})

describe('payable provider bill re-settlement', () => {
  beforeEach(() => {
    vi.mocked(api.post).mockReset()
  })

  it('sends the provider and bill date in the request body', async () => {
    const response = {
      success: true,
      data: {
        provider_id: 5,
        bill_date: 20261123,
        settlement_method: 'usage',
        usage_sites: 2,
        unsynced_sites: 0,
        deleted_sites: 0,
      },
    }
    vi.mocked(api.post).mockResolvedValue({ data: response })

    await expect(resettlePayableProviderBill(5, 20261123)).resolves.toBe(
      response
    )

    expect(api.post).toHaveBeenCalledWith(
      '/api/payable_bill/providers/resettle',
      { provider_id: 5, bill_date: 20261123 }
    )
  })
})
