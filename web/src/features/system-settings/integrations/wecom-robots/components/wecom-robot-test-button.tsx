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
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { testWecomRobot } from '../api'
import { SUCCESS_MESSAGES, WECOM_ROBOTS_QUERY_KEY } from '../constants'
import type { WecomRobot } from '../types'

type WecomRobotTestButtonProps = {
  robot: WecomRobot
}

export function WecomRobotTestButton(props: WecomRobotTestButtonProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  // The request can take over twenty seconds (3 s send interval, 10 s timeout);
  // the button just stays in the sending state meanwhile.
  const mutation = useMutation({
    mutationFn: async (id: number) => {
      const res = await testWecomRobot(id)
      if (!res.success) throw createServerError(res)
      return res
    },
    onSuccess: () => toast.success(t(SUCCESS_MESSAGES.TEST_SENT)),
    onError: (error: Error) => handleServerError(error),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: WECOM_ROBOTS_QUERY_KEY }),
  })

  return (
    <Button
      variant='outline'
      size='sm'
      disabled={mutation.isPending}
      onClick={() => mutation.mutate(props.robot.id)}
    >
      {mutation.isPending ? t('Sending...') : t('Send test')}
    </Button>
  )
}
