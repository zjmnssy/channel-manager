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
import { useMutation } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { testReminder } from '../api'
import { SUCCESS_MESSAGES } from '../constants'
import { describeChannelResults } from '../lib/reminder-display'
import type { ReceivableBillReminder } from '../types'

type ReminderTestButtonProps = {
  reminder: ReceivableBillReminder
  robotNames: ReadonlyMap<number, string>
}

export function ReminderTestButton(props: ReminderTestButtonProps) {
  const { t } = useTranslation()

  // The request answers only after every channel has been tried, which can take
  // minutes when WeCom limits the rate, so the button stays in the sending state.
  const mutation = useMutation({
    mutationFn: async (id: number) =>
      requireServerSuccess(await testReminder(id)).data ?? [],
    onSuccess: (results) => {
      // An answer without any channel result proves nothing was sent.
      if (results.length === 0) {
        toast.error(t('No notification channel is available'))
        return
      }
      const lines = describeChannelResults(t, results, props.robotNames)
      if (lines.every((line) => line.ok)) {
        toast.success(t(SUCCESS_MESSAGES.TEST_SENT))
        return
      }
      toast.error(t('The test notice failed on some channels'), {
        description: (
          <div className='flex flex-col gap-0.5'>
            {lines.map((line) => (
              <span key={line.key}>
                {line.ok
                  ? t('{{channel}}: sent', { channel: line.text })
                  : line.text}
              </span>
            ))}
          </div>
        ),
      })
    },
    onError: (error: Error) => handleServerError(error),
  })

  if (props.reminder.site_deleted) {
    return (
      <Tooltip>
        <TooltipTrigger render={<span className='inline-flex' />}>
          <Button variant='outline' size='sm' disabled>
            {t('Send test')}
          </Button>
        </TooltipTrigger>
        <TooltipContent>{t('The site has been deleted')}</TooltipContent>
      </Tooltip>
    )
  }

  return (
    <Button
      variant='outline'
      size='sm'
      disabled={mutation.isPending}
      onClick={() => mutation.mutate(props.reminder.id)}
    >
      {mutation.isPending ? t('Sending...') : t('Send test')}
    </Button>
  )
}
