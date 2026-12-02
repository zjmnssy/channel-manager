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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { deleteReminder, listReminders, setReminderEnabled } from '../api'
import { REMINDERS_QUERY_KEY, SUCCESS_MESSAGES } from '../constants'

/** The reminders are fetched once and again only on request: the page does not poll. */
export function useReminders() {
  return useQuery({
    queryKey: REMINDERS_QUERY_KEY,
    queryFn: fetchReminders,
    // The error state of the table already shows the reason.
    meta: { errorToast: false },
  })
}

async function fetchReminders() {
  return requireServerSuccess(await listReminders()).data ?? []
}

/**
 * How many reminders send to the WeCom robot, counted from the reminder list
 * so the system settings can warn before the robot is deleted. It stays off
 * while robotId is null and is fetched again on every use: the list may have
 * changed since the bill reminders page loaded it.
 */
export function useWecomRobotReminderCount(robotId: number | null) {
  return useQuery({
    queryKey: REMINDERS_QUERY_KEY,
    queryFn: fetchReminders,
    enabled: robotId !== null,
    staleTime: 0,
    select: (reminders) =>
      reminders.filter((reminder) =>
        robotId === null ? false : reminder.wecom_robot_ids.includes(robotId)
      ).length,
    // The warning is only a hint: deleting does not depend on it.
    meta: { errorToast: false },
  })
}

export function useDeleteReminder() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (id: number) =>
      requireServerSuccess(await deleteReminder(id)),
    onSuccess: () => {
      toast.success(t(SUCCESS_MESSAGES.REMINDER_DELETED))
      void queryClient.invalidateQueries({ queryKey: REMINDERS_QUERY_KEY })
    },
    onError: (error: Error) => handleServerError(error),
  })
}

export function useSetReminderEnabled() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  return useMutation({
    mutationFn: async (input: { id: number; enabled: boolean }) =>
      requireServerSuccess(await setReminderEnabled(input.id, input.enabled)),
    onSuccess: (_, input) => {
      toast.success(
        t(
          input.enabled
            ? SUCCESS_MESSAGES.REMINDER_ENABLED
            : SUCCESS_MESSAGES.REMINDER_DISABLED
        )
      )
      void queryClient.invalidateQueries({ queryKey: REMINDERS_QUERY_KEY })
    },
    onError: (error: Error) => handleServerError(error),
  })
}
