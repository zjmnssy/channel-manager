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
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { BadgeCell } from '@/components/data-table/core/badge-cell'
import { StaticDataTable } from '@/components/data-table/static/static-data-table'
import { StaticRowActions } from '@/components/data-table/static/static-row-actions'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useWecomRobotReminderCount } from '@/features/receivable-bills/reminders/hooks/use-reminders'
import { formatTimestampToDate } from '@/lib/format'

import { WECOM_ROBOT_LANGUAGE_OPTIONS } from '../constants'
import { useDeleteWecomRobot } from '../hooks/use-delete-wecom-robot'
import type { WecomRobot } from '../types'
import { WecomRobotTestButton } from './wecom-robot-test-button'

const EMPTY = '—'

type WecomRobotTableProps = {
  robots: WecomRobot[]
  onEdit: (robot: WecomRobot) => void
  onCreate: () => void
}

function LastSent(props: { robot: WecomRobot }) {
  const { t } = useTranslation()
  const robot = props.robot
  if (robot.last_sent_at === 0) return EMPTY

  const failed = robot.last_send_status === 'failed'
  const badge = (
    <StatusBadge
      label={failed ? t('Failed') : t('Success')}
      variant={failed ? 'danger' : 'success'}
      copyable={false}
    />
  )
  return (
    <div className='flex flex-col items-start gap-1'>
      <span className='text-muted-foreground text-xs'>
        {formatTimestampToDate(robot.last_sent_at)}
      </span>
      {failed && robot.last_error ? (
        <Tooltip>
          <TooltipTrigger render={<span className='inline-flex' />}>
            {badge}
          </TooltipTrigger>
          <TooltipContent className='max-w-xs break-all'>
            <p>{t(robot.last_error.key, robot.last_error.params)}</p>
          </TooltipContent>
        </Tooltip>
      ) : (
        badge
      )}
    </div>
  )
}

export function WecomRobotTable(props: WecomRobotTableProps) {
  const { t } = useTranslation()
  const deleteRobot = useDeleteWecomRobot()
  const [deleteTarget, setDeleteTarget] = useState<WecomRobot | null>(null)
  // Counted from the bill reminders while the confirmation is open.
  const reminderCount = useWecomRobotReminderCount(deleteTarget?.id ?? null)

  const handleDelete = () => {
    if (!deleteTarget) return
    deleteRobot.mutate(deleteTarget.id, {
      onSuccess: () => setDeleteTarget(null),
    })
  }

  return (
    <>
      <div className='flex items-center justify-end'>
        <Button size='sm' onClick={props.onCreate}>
          <Plus className='mr-1.5 h-4 w-4' />
          {t('Add robot')}
        </Button>
      </div>

      <StaticDataTable
        data={props.robots}
        getRowKey={(robot) => robot.id}
        emptyClassName='text-sm'
        emptyContent={t('No WeCom robots configured yet.')}
        columns={[
          {
            id: 'name',
            header: t('Name'),
            cellClassName: 'font-medium',
            cell: (robot) => robot.name,
          },
          {
            id: 'webhook-url',
            header: t('Webhook URL'),
            cellClassName: 'text-muted-foreground font-mono break-all',
            cell: (robot) => robot.webhook_url_masked,
          },
          {
            id: 'language',
            header: t('Message language'),
            cell: (robot) =>
              t(
                WECOM_ROBOT_LANGUAGE_OPTIONS.find(
                  (option) => option.value === robot.language
                )?.labelKey ?? robot.language
              ),
          },
          {
            id: 'status',
            header: t('Status'),
            cell: (robot) => (
              <BadgeCell>
                <StatusBadge
                  label={robot.enabled ? t('Enabled') : t('Disabled')}
                  variant={robot.enabled ? 'success' : 'neutral'}
                  copyable={false}
                />
              </BadgeCell>
            ),
          },
          {
            id: 'last-sent',
            header: t('Last sent'),
            cell: (robot) => <LastSent robot={robot} />,
          },
          {
            id: 'actions',
            header: t('Actions'),
            className: 'text-right',
            cellClassName: 'text-right',
            cell: (robot) => (
              <div className='flex items-center justify-end gap-1'>
                <WecomRobotTestButton robot={robot} />
                <StaticRowActions
                  editLabel={t('Edit')}
                  deleteLabel={t('Delete')}
                  menuLabel={t('Open menu')}
                  onEdit={() => props.onEdit(robot)}
                  onDelete={() => setDeleteTarget(robot)}
                />
              </div>
            ),
          },
        ]}
      />

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={t('Delete Robot')}
        desc={
          <>
            <span className='block'>
              {t(
                'Delete robot {{name}}? Its group will no longer receive notifications from this platform.',
                { name: deleteTarget?.name ?? '' }
              )}
            </span>
            {!!reminderCount.data && (
              <span className='mt-2 block font-medium'>
                {t(
                  'This robot is used by {{n}} bill reminders. Deleting it removes it from them, and a reminder left with no channel cannot send.',
                  { n: reminderCount.data }
                )}
              </span>
            )}
          </>
        }
        confirmText={t('Delete')}
        destructive
        handleConfirm={handleDelete}
        isLoading={deleteRobot.isPending}
      />
    </>
  )
}
