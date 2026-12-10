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
import {
  useIsChannelSupplier,
  useIsSuperAdmin,
  useIsSupplierSubAccount,
} from '@/hooks/use-admin'

import { SETTLEMENT_METHOD_LABEL_KEYS } from '../constants'
import type { PayableProviderBill } from '../types'
import { BillDiscountCell, IncompleteAmountBadge } from './bill-cells'
import { ResettleProviderBillButton } from './resettle-provider-bill-button'

const EMPTY = '—'

export function useProviderBillsColumns(): ColumnDef<PayableProviderBill>[] {
  const { t } = useTranslation()
  // A channel supplier's bills are not split by settlement method.
  const supplier = useIsChannelSupplier()
  // Only the super administrator re-settles bills; platform finance and
  // channel suppliers only read them.
  const superAdmin = useIsSuperAdmin()
  // A provider sub-account's bills have only the date and the amount before
  // discount.
  const subAccount = useIsSupplierSubAccount()

  const columns = useMemo<ColumnDef<PayableProviderBill>[]>(
    () => [
      {
        accessorKey: 'bill_date',
        header: t('Bill Date'),
        cell: ({ row }) => formatBillDate(row.original.bill_date),
      },
      {
        accessorKey: 'provider_name',
        header: t('Provider'),
        meta: { mobileTitle: true },
        cell: ({ row }) => {
          // Rows without a provider are billed together so none is missed.
          if (row.original.provider_id === 0) {
            return (
              <span className='text-muted-foreground'>
                {t('Unknown provider')}
              </span>
            )
          }
          return (
            <TruncatedText
              text={row.original.provider_name}
              maxWidth='max-w-[200px]'
            />
          )
        },
      },
      ...(supplier
        ? []
        : [
            {
              accessorKey: 'settlement_method',
              header: t('Settlement Method'),
              cell: ({ row }) => {
                const method = row.original.settlement_method
                return method ? t(SETTLEMENT_METHOD_LABEL_KEYS[method]) : EMPTY
              },
            } satisfies ColumnDef<PayableProviderBill>,
          ]),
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
        cell: ({ row }) => {
          const bill = row.original
          if (bill.payable_amount === null) return EMPTY
          return (
            <div className='flex flex-wrap items-center gap-1.5'>
              <span className='tabular-nums'>{bill.payable_amount}</span>
              {/* Rows without a discount add nothing to the payable amount. */}
              {bill.discount_missing && <IncompleteAmountBadge />}
            </div>
          )
        },
      },
      ...(superAdmin
        ? [
            {
              id: 'actions',
              header: t('Actions'),
              cell: ({ row }) => (
                <ResettleProviderBillButton bill={row.original} />
              ),
            } satisfies ColumnDef<PayableProviderBill>,
          ]
        : []),
    ],
    [t, supplier, superAdmin]
  )

  return useMemo(() => {
    if (!subAccount) return columns
    return columns.filter(
      (column) =>
        'accessorKey' in column &&
        (column.accessorKey === 'bill_date' || column.accessorKey === 'amount')
    )
  }, [columns, subAccount])
}
