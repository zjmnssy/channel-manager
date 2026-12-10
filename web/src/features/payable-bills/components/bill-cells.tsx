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
import { useTranslation } from 'react-i18next'

import { DiscountValue } from '@/components/discount-value'
import { StatusBadge } from '@/components/status-badge'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import type { PayableProviderBill } from '../types'

const EMPTY = '—'

type BillDiscountState = Pick<
  PayableProviderBill,
  'discount' | 'discount_mixed' | 'discount_missing'
>

/** The discount of a daily bill; provider and sub-account bills show it alike. */
export function BillDiscountCell(props: { bill: BillDiscountState }) {
  const { t } = useTranslation()
  const bill = props.bill
  if (bill.discount_mixed) {
    return (
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              className='underline decoration-dotted underline-offset-4'
              tabIndex={0}
            />
          }
        >
          {t('Multiple')}
        </TooltipTrigger>
        <TooltipContent className='max-w-xs'>
          {t('The rows of this day have different discounts')}
        </TooltipContent>
      </Tooltip>
    )
  }
  if (bill.discount_missing) {
    return <span className='text-muted-foreground'>{t('Not set')}</span>
  }
  // No row of the day has consumption, so there is no discount to show.
  if (bill.discount === null) return EMPTY
  return (
    <span className='tabular-nums'>
      <DiscountValue value={bill.discount} />
    </span>
  )
}

/** Marks a payable amount that leaves out the rows without a discount. */
export function IncompleteAmountBadge() {
  const { t } = useTranslation()
  return (
    <Tooltip>
      <TooltipTrigger render={<span className='inline-flex' tabIndex={0} />}>
        <StatusBadge
          label={t('Incomplete amount')}
          variant='warning'
          copyable={false}
        />
      </TooltipTrigger>
      <TooltipContent className='max-w-xs'>
        {t(
          'Some rows have no discount and are not included in the payable amount'
        )}
      </TooltipContent>
    </Tooltip>
  )
}
