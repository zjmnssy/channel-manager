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

import { REMINDERS_QUERY_KEY } from '@/features/receivable-bills/reminders/constants'
import { handleServerError } from '@/lib/handle-server-error'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'

import { deleteWecomRobot } from '../api'
import { SUCCESS_MESSAGES, WECOM_ROBOTS_QUERY_KEY } from '../constants'

export function useDeleteWecomRobot() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (id: number) => {
      let res
      try {
        res = await deleteWecomRobot(id)
      } catch (error) {
        // The original Axios error carries the request headers (with the
        // bearer token) and the MutationCache keeps the thrown error.
        throw createServerError(
          isAxiosError(error) ? error.response?.data : undefined,
          getServerErrorMessage(error)
        )
      }
      if (!res.success) throw createServerError(res)
      return res
    },
    onSuccess: () => {
      toast.success(t(SUCCESS_MESSAGES.ROBOT_DELETED))
      void queryClient.invalidateQueries({ queryKey: WECOM_ROBOTS_QUERY_KEY })
      // The server also took the robot out of the reminders that listed it.
      void queryClient.invalidateQueries({ queryKey: REMINDERS_QUERY_KEY })
    },
    onError: (error: Error) => handleServerError(error),
  })
}
