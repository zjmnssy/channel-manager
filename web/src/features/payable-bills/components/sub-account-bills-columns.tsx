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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { TruncatedText } from '@/components/truncated-text'
import { formatBillDate } from '@/features/receivable-bills/lib/bill-date'

import type { PayableSubAccountBill } from '../types'
import { BillDiscountCell, IncompleteAmountBadge } from './bill-cells'

const EMPTY = '—'

export function useSubAccountBillsColumns(): ColumnDef<PayableSubAccountBill>[] {
  const { t } = useTranslation()

  return useMemo<ColumnDef<PayableSubAccountBill>[]>(
    () => [
      {
        accessorKey: 'bill_date',
        header: t('Bill Date'),
        cell: ({ row }) => formatBillDate(row.original.bill_date),
      },
      {
        accessorKey: 'sub_account_username',
        header: t('Sub-account'),
        meta: { mobileTitle: true },
        cell: ({ row }) => (
          <TruncatedText
            text={row.original.sub_account_username}
            maxWidth='max-w-[200px]'
          />
        ),
      },
      {
        accessorKey: 'amount',
        header: t('Amount Before Discount ($)'),
        cell: ({ row }) => (
          <span className='tabular-nums'>{row.original.amount}</span>
        ),
      },
      {
        accessorKey: 'discount',
        header: t('Discount (Payable)'),
        cell: ({ row }) => <BillDiscountCell bill={row.original} />,
      },
      {
        accessorKey: 'payable_amount',
        header: t('Payable Amount ($)'),
        cell: ({ row }) => (
          <span className='tabular-nums'>
            {row.original.payable_amount ?? EMPTY}
          </span>
        ),
      },
      {
        id: 'note',
        header: t('Note'),
        cell: ({ row }) => {
          // Rows without a discount add nothing to the payable amount.
          if (!row.original.discount_missing) return EMPTY
          return <IncompleteAmountBadge />
        },
      },
    ],
    [t]
  )
}
