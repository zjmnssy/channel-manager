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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatBillDate } from '@/features/receivable-bills/lib/bill-date'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { resettlePayableProviderBill } from '../api'
import { PAYABLE_BILL_QUERY_KEYS } from '../constants'
import type { PayableProviderBill } from '../types'

type ResettleProviderBillButtonProps = {
  bill: PayableProviderBill
}

export function ResettleProviderBillButton(
  props: ResettleProviderBillButtonProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [confirming, setConfirming] = useState(false)

  const mutation = useMutation({
    mutationFn: async () =>
      requireServerSuccess(
        await resettlePayableProviderBill(
          props.bill.provider_id,
          props.bill.bill_date
        )
      ),
    onSuccess: async (response) => {
      // Re-settling moves site-days between the two settlement methods, which
      // also changes which channel usage rows are billed.
      await queryClient.invalidateQueries({
        queryKey: PAYABLE_BILL_QUERY_KEYS.all,
      })
      const result = response.data
      if (!result) return
      if (result.settlement_method === 'usage') {
        toast.success(
          t(
            'Re-settled by usage details; {{count}} sites are settled by daily bills',
            { count: result.usage_sites }
          )
        )
      } else {
        toast.success(t('Re-settled by channel details'))
      }
      if (result.unsynced_sites > 0) {
        toast.warning(
          t(
            '{{count}} sites have daily bills for this day that have not synced successfully; they are settled by channel details for now',
            { count: result.unsynced_sites }
          )
        )
      }
      // A site whose "all site channels" rule now points to another provider
      // moves its record there, so that provider's bill changes too.
      if (result.moved_sites > 0) {
        toast.warning(
          t(
            '{{count}} sites now belong to other providers; their records for this day were moved to those providers, whose bills change as well',
            { count: result.moved_sites }
          )
        )
      }
      if (result.deleted_sites > 0) {
        toast.warning(
          t('{{count}} deleted sites keep their previous settlement', {
            count: result.deleted_sites,
          })
        )
      }
    },
    onError: (error) => handleServerError(error),
    onSettled: () => setConfirming(false),
  })

  // Rows without a provider have no settlement method to apply.
  if (props.bill.provider_id === 0) {
    return (
      <Tooltip>
        <TooltipTrigger render={<span className='inline-flex' tabIndex={0} />}>
          <Button variant='link' size='sm' className='h-auto p-0' disabled>
            {t('Re-settle')}
          </Button>
        </TooltipTrigger>
        <TooltipContent className='max-w-xs'>
          {t('Bills of the unknown provider cannot be re-settled')}
        </TooltipContent>
      </Tooltip>
    )
  }

  return (
    <>
      <Button
        variant='link'
        size='sm'
        className='h-auto p-0'
        disabled={mutation.isPending}
        onClick={() => setConfirming(true)}
      >
        {t('Re-settle')}
      </Button>
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('Re-settle the bill of {{provider}} on {{date}}?', {
          provider: props.bill.provider_name,
          date: formatBillDate(props.bill.bill_date),
        })}
        desc={t(
          "It is re-settled with the provider's current settlement method: sites settled by usage details use their synced daily bill amounts and the current payable discount, without requesting the sites again; channel details, discounts included, stay unchanged."
        )}
        confirmText={t('Re-settle')}
        isLoading={mutation.isPending}
        handleConfirm={() => mutation.mutate()}
      />
    </>
  )
}
