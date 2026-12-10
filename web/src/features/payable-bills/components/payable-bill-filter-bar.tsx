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
import { getRouteApi } from '@tanstack/react-router'
import type { Table } from '@tanstack/react-table'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  DataTableFacetedFilter,
  DataTableToolbar,
} from '@/components/data-table'
import { BillDateRangePicker } from '@/features/receivable-bills/components/bill-date-range-picker'
import { beijingYesterday } from '@/features/receivable-bills/lib/bill-date'
import {
  useIsChannelSupplier,
  useIsSupplierSubAccount,
} from '@/hooks/use-admin'

import { isSubAccountTab } from '../constants'
import { usePayableBillFilter } from '../hooks/use-payable-bill-filter'
import { usePayableBillOptions } from '../hooks/use-payable-bill-options'

const route = getRouteApi('/_authenticated/payable-bills/')

type PayableBillFilterBarProps<TData> = {
  table: Table<TData>
  /** Buttons before the toolbar's Reset, such as the export button. */
  actions?: ReactNode
}

/**
 * The date, site, provider and sub-account filters of the tabs. A channel
 * supplier sees its own and its sub-accounts' rows: it filters by date and,
 * except on the provider bills, by sub-account. A provider sub-account sees
 * only its own rows and filters by date alone.
 */
export function PayableBillFilterBar<TData>(
  props: PayableBillFilterBarProps<TData>
) {
  const { t } = useTranslation()
  const search = route.useSearch()
  const navigate = route.useNavigate()
  const supplier = useIsChannelSupplier()
  const subAccount = useIsSupplierSubAccount()
  const ownRowsOnly = supplier || subAccount
  // The provider bills are not split by sub-account.
  const filtersSubAccount = supplier && search.tab !== 'providers'
  const options = usePayableBillOptions({
    enabled: !ownRowsOnly,
    subAccounts: filtersSubAccount,
  })
  const filter = usePayableBillFilter()
  const siteValues = search.sites ?? []
  const providerValues = search.providers ?? []
  const subAccountValues = (filter.sub_account_ids ?? []).map(String)

  // A filter change starts again from the first page.
  const updateFilters = (patch: Record<string, unknown>) =>
    void navigate({
      search: (prev) => ({ ...prev, ...patch, page: undefined }),
    })

  const hasFilters =
    search.start !== undefined ||
    search.end !== undefined ||
    filter.site_ids.length > 0 ||
    filter.provider_ids.length > 0 ||
    (filtersSubAccount && (search.subAccounts ?? []).length > 0)

  return (
    <DataTableToolbar
      table={props.table}
      hideViewOptions
      hasAdditionalFilters={hasFilters}
      preActions={props.actions}
      onReset={() =>
        updateFilters({
          start: undefined,
          end: undefined,
          sites: undefined,
          providers: undefined,
          subAccounts: undefined,
        })
      }
      customSearch={
        <>
          <BillDateRangePicker
            start={filter.start_date}
            end={filter.end_date}
            max={beijingYesterday()}
            onChange={(start, end) => updateFilters({ start, end })}
          />
          {!ownRowsOnly && (
            <>
              <DataTableFacetedFilter
                title={t('Site Name')}
                options={options.siteOptions}
                value={siteValues}
                onValueChange={(sites) => updateFilters({ sites })}
              />
              <DataTableFacetedFilter
                title={t('Provider')}
                options={options.providerOptions}
                value={providerValues}
                onValueChange={(providers) => updateFilters({ providers })}
              />
            </>
          )}
          {filtersSubAccount && (
            <DataTableFacetedFilter
              title={t('Sub-account')}
              options={
                isSubAccountTab(search.tab)
                  ? options.subAccountOptions
                  : options.selfSubAccountOptions
              }
              value={subAccountValues}
              onValueChange={(subAccounts) => updateFilters({ subAccounts })}
            />
          )}
        </>
      }
    />
  )
}
