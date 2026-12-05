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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DatePicker } from '@/components/date-picker'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import {
  beijingToday,
  billDateToLocalDate,
  localDateToBillDate,
} from '@/features/receivable-bills/lib/bill-date'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { enableThirdPartySite } from '../api'
import { SUCCESS_MESSAGES, THIRD_PARTY_SITES_QUERY_KEY } from '../constants'
import {
  defaultRecoverFromDate,
  recoverFromDateSchema,
  type RecoverFromDateValues,
} from '../lib/recover-from-date'
import type { ThirdPartySite } from '../types'

type ThirdPartySiteEnableDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  site: ThirdPartySite
}

const FORM_ID = 'third-party-site-enable-form'

export function ThirdPartySiteEnableDialog(
  props: ThirdPartySiteEnableDialogProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const today = beijingToday()

  const form = useForm<RecoverFromDateValues>({
    resolver: zodResolver(recoverFromDateSchema),
    defaultValues: {
      recover_from_date: defaultRecoverFromDate(props.site, today),
    },
  })

  useEffect(() => {
    form.clearErrors()
    form.reset({
      recover_from_date: defaultRecoverFromDate(props.site, beijingToday()),
    })
  }, [props.open, props.site, form])

  const mutation = useMutation({
    mutationFn: async (values: RecoverFromDateValues) => {
      const res = await enableThirdPartySite(
        props.site.id,
        values.recover_from_date
      )
      if (!res.success) throw createServerError(res)
      return res
    },
    onSuccess: () => {
      toast.success(t(SUCCESS_MESSAGES.SITE_ENABLED))
      void queryClient.invalidateQueries({
        queryKey: THIRD_PARTY_SITES_QUERY_KEY,
      })
      props.onOpenChange(false)
    },
    onError: (error: Error) => {
      const field = (error.cause as { field?: unknown } | undefined)?.field
      if (field === 'recover_from_date') {
        form.setError('recover_from_date', { message: error.message })
        return
      }
      handleServerError(error)
    },
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Enable Site')}
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={FORM_ID} disabled={mutation.isPending}>
            {mutation.isPending ? t('Enabling...') : t('Enable')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={FORM_ID}
          onSubmit={form.handleSubmit((values) => mutation.mutate(values))}
          className='space-y-4'
        >
          <p className='text-muted-foreground text-sm'>
            {t('Disabled at')}: {formatTimestamp(props.site.disabled_at)}
          </p>
          <FormField
            control={form.control}
            name='recover_from_date'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Recovery start date')}</FormLabel>
                <FormControl>
                  <DatePicker
                    selected={
                      field.value > 0
                        ? billDateToLocalDate(field.value)
                        : undefined
                    }
                    onSelect={(date) =>
                      date && field.onChange(localDateToBillDate(date))
                    }
                    minDate={
                      props.site.bill_start_date > 0
                        ? billDateToLocalDate(props.site.bill_start_date)
                        : undefined
                    }
                    maxDate={billDateToLocalDate(today)}
                  />
                </FormControl>
                <FormDescription>
                  <span className='block'>
                    {t(
                      'After enabling, the hours and days missed while the site was disabled are filled in automatically, and data that failed to sync is pulled again from the selected date.'
                    )}
                  </span>
                  <span className='block'>
                    {t(
                      'Channel usage settled by channel details cannot be traced back by day: the usage while the site was disabled is counted in the first pull after enabling.'
                    )}
                  </span>
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
