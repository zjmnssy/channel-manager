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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getRouteApi } from '@tanstack/react-router'
import type { ColumnFiltersState } from '@tanstack/react-table'
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { useMediaQuery } from '@/hooks'
import { useTableUrlState } from '@/hooks/use-table-url-state'
import { createServerError } from '@/lib/server-error-message'

import { getSubAccounts } from '../api'
import { SUB_ACCOUNT_QUERY_KEYS } from '../constants'
import type { RequestVerification } from '../types'
import { useSubAccountsColumns } from './sub-accounts-columns'

const route = getRouteApi('/_authenticated/sub-accounts/')
// The toolbar reads column filters; this list only filters by keyword.
const NO_COLUMN_FILTERS: ColumnFiltersState = []

type SubAccountsTableProps = {
  requestVerification: RequestVerification
  verificationActive: boolean
}

export function SubAccountsTable(props: SubAccountsTableProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isMobile = useMediaQuery('(max-width: 640px)')
  const onChanged = useCallback(
    () =>
      void queryClient.invalidateQueries({
        queryKey: SUB_ACCOUNT_QUERY_KEYS.all,
      }),
    [queryClient]
  )
  const columns = useSubAccountsColumns({
    requestVerification: props.requestVerification,
    verificationActive: props.verificationActive,
    onChanged,
  })

  const {
    globalFilter,
    onGlobalFilterChange,
    pagination,
    onPaginationChange,
    ensurePageInRange,
  } = useTableUrlState({
    search: route.useSearch(),
    navigate: route.useNavigate(),
    pagination: { defaultPage: 1, defaultPageSize: isMobile ? 10 : 20 },
    globalFilter: { enabled: true, key: 'filter' },
  })
  const keyword = globalFilter?.trim() ?? ''

  const { data, isLoading, isFetching } = useQuery({
    queryKey: SUB_ACCOUNT_QUERY_KEYS.list(
      pagination.pageIndex + 1,
      pagination.pageSize,
      keyword
    ),
    queryFn: async () => {
      const result = await getSubAccounts({
        p: pagination.pageIndex + 1,
        page_size: pagination.pageSize,
        ...(keyword ? { keyword } : {}),
      })
      if (!result.success) {
        throw createServerError(result, t('Failed to load sub-accounts'))
      }
      return {
        items: result.data?.items ?? [],
        total: result.data?.total ?? 0,
      }
    },
    placeholderData: (previousData) => previousData,
  })

  const { table } = useDataTable({
    data: data?.items ?? [],
    columns,
    getRowId: (row) => String(row.id),
    columnFilters: NO_COLUMN_FILTERS,
    globalFilter,
    pagination,
    onPaginationChange,
    onGlobalFilterChange,
    manualPagination: true,
    manualFiltering: true,
    totalCount: data?.total ?? 0,
    ensurePageInRange,
  })

  return (
    <DataTablePage
      table={table}
      columns={columns}
      isLoading={isLoading}
      isFetching={isFetching}
      emptyTitle={t('No sub-accounts')}
      skeletonKeyPrefix='sub-accounts-skeleton'
      applyHeaderSize
      toolbarProps={{
        searchPlaceholder: t('Search by username or display name'),
        searchDebounceMs: 500,
      }}
    />
  )
}
