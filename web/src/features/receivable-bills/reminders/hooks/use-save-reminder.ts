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
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'

import { createReminder, updateReminder } from '../api'
import { REMINDERS_QUERY_KEY, SUCCESS_MESSAGES } from '../constants'
import type { ReminderPayload } from '../types'

type SaveReminderInput = {
  /** Set to edit that reminder; left out to create one. */
  id?: number
  payload: ReminderPayload
}

type SaveReminderOptions = {
  onSaved: () => void
  /** Return true when the error was shown on a form field. */
  onFieldError: (field: unknown, message: string) => boolean
}

export function useSaveReminder(options: SaveReminderOptions) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (input: SaveReminderInput) => {
      let res
      try {
        res =
          input.id === undefined
            ? await createReminder(input.payload)
            : await updateReminder(input.id, input.payload)
      } catch (error) {
        // The original Axios error carries the request (recipients) in its
        // config, and the MutationCache keeps the thrown error.
        throw createServerError(
          isAxiosError(error) ? error.response?.data : undefined,
          getServerErrorMessage(error)
        )
      }
      if (!res.success) throw createServerError(res)
      return res
    },
    onSuccess: (_, input) => {
      toast.success(
        t(
          input.id === undefined
            ? SUCCESS_MESSAGES.REMINDER_CREATED
            : SUCCESS_MESSAGES.REMINDER_UPDATED
        )
      )
      void queryClient.invalidateQueries({ queryKey: REMINDERS_QUERY_KEY })
      options.onSaved()
    },
    onError: (error: Error) => {
      const field = (error.cause as { field?: unknown } | undefined)?.field
      if (!options.onFieldError(field, error.message)) {
        handleServerError(error)
      }
    },
  })
}
