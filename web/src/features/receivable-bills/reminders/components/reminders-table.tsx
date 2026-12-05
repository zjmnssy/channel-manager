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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { BadgeCell } from '@/components/data-table/core/badge-cell'
import { StaticDataTable } from '@/components/data-table/static/static-data-table'
import { StaticRowActions } from '@/components/data-table/static/static-row-actions'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { TruncatedText } from '@/components/truncated-text'
import { Button } from '@/components/ui/button'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useWecomRobots } from '@/features/system-settings/integrations/wecom-robots/hooks/use-wecom-robots'
import { toIntlLocale } from '@/i18n/languages'
import { formatTimestampToDate } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { siteDisplayName } from '../../lib/site-name'
import {
  COMBINE_MODE_LABEL_KEYS,
  NOTIFY_KIND_LABEL_KEYS,
  NOTIFY_STATUS_DISPLAY,
} from '../constants'
import {
  useDeleteReminder,
  useReminders,
  useSetReminderEnabled,
} from '../hooks/use-reminders'
import {
  describeAmountProgress,
  describeChannelResults,
  describeChannels,
  describeCycle,
  EMPTY,
} from '../lib/reminder-display'
import type { ReceivableBillReminder, ReminderNotifyKind } from '../types'
import { ReminderTestButton } from './reminder-test-button'

type RemindersTableProps = {
  /** Without it the table has no create button. */
  onCreate?: () => void
  /** Without it the rows have no edit button. */
  onEdit?: (reminder: ReceivableBillReminder) => void
}

function LastNotice(props: {
  reminder: ReceivableBillReminder
  robotNames: ReadonlyMap<number, string>
}) {
  const { t } = useTranslation()
  const reminder = props.reminder
  if (reminder.last_notified_at === 0 || reminder.last_notify_status === '') {
    return EMPTY
  }

  // A value the console does not know is shown as it came.
  const display = NOTIFY_STATUS_DISPLAY[reminder.last_notify_status] ?? {
    labelKey: reminder.last_notify_status,
    variant: 'neutral',
  }
  const kindLabelKey: string | undefined =
    NOTIFY_KIND_LABEL_KEYS[reminder.last_notify_kind as ReminderNotifyKind]
  const badge = (
    <StatusBadge
      label={t(display.labelKey)}
      variant={display.variant}
      copyable={false}
    />
  )
  const reasons = describeChannelResults(
    t,
    reminder.last_notify_detail ?? [],
    props.robotNames
  ).filter((line) => !line.ok)
  const showReasons =
    reasons.length > 0 &&
    (reminder.last_notify_status === 'failed' ||
      reminder.last_notify_status === 'partial')

  return (
    <div className='flex flex-col items-start gap-1'>
      <span className='text-muted-foreground text-xs'>
        {formatTimestampToDate(reminder.last_notified_at)}
      </span>
      {reminder.last_notify_kind !== '' && (
        <span className='text-xs'>
          {t(kindLabelKey ?? reminder.last_notify_kind)}
        </span>
      )}
      {showReasons ? (
        <Tooltip>
          <TooltipTrigger render={<span className='inline-flex' />}>
            {badge}
          </TooltipTrigger>
          <TooltipContent className='max-w-xs break-all'>
            {reasons.map((line) => (
              <p key={line.key}>{line.text}</p>
            ))}
          </TooltipContent>
        </Tooltip>
      ) : (
        badge
      )}
    </div>
  )
}

export function RemindersTable(props: RemindersTableProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const remindersQuery = useReminders()
  const robotsQuery = useWecomRobots()
  const deleteReminder = useDeleteReminder()
  const setEnabled = useSetReminderEnabled()
  const [deleteTarget, setDeleteTarget] =
    useState<ReceivableBillReminder | null>(null)

  const robotNames = useMemo(
    () =>
      new Map((robotsQuery.data ?? []).map((robot) => [robot.id, robot.name])),
    [robotsQuery.data]
  )

  // Creating needs no list, so the button stays when the list fails to load.
  const createButton = props.onCreate && (
    <div className='flex items-center justify-end'>
      <Button size='sm' onClick={props.onCreate}>
        <Plus className='mr-1.5 h-4 w-4' />
        {t('New reminder')}
      </Button>
    </div>
  )

  if (remindersQuery.isError) {
    return (
      <div className='flex h-full min-h-0 flex-col gap-3 overflow-auto'>
        {createButton}
        <ErrorState
          description={getServerErrorMessage(remindersQuery.error)}
          onRetry={() => void remindersQuery.refetch()}
        />
      </div>
    )
  }
  if (remindersQuery.data === undefined) return <LoadingState />

  const handleDelete = () => {
    if (!deleteTarget) return
    deleteReminder.mutate(deleteTarget.id, {
      onSettled: () => setDeleteTarget(null),
    })
  }

  return (
    <div className='flex h-full min-h-0 flex-col gap-3 overflow-auto'>
      {createButton}

      <StaticDataTable
        data={remindersQuery.data}
        getRowKey={(reminder) => reminder.id}
        emptyClassName='text-sm'
        emptyContent={t('No bill reminders configured yet.')}
        columns={[
          {
            id: 'name',
            header: t('Name'),
            cellClassName: 'font-medium',
            cell: (reminder) => reminder.name,
          },
          {
            id: 'site',
            header: t('Site'),
            cell: (reminder) => (
              <TruncatedText
                text={siteDisplayName(t, reminder.site_name, {
                  deleted: reminder.site_deleted,
                  disabled: reminder.site_disabled,
                })}
                maxWidth='max-w-[200px]'
              />
            ),
          },
          {
            id: 'amount',
            header: t('Amount reminder'),
            cellClassName: 'whitespace-normal',
            cell: (reminder) => describeAmountProgress(t, reminder, locale),
          },
          {
            id: 'cycle',
            header: t('Cycle reminder'),
            cell: (reminder) =>
              reminder.cycle_enabled
                ? describeCycle(t, reminder.cycle_type, reminder.cycle_days)
                : EMPTY,
          },
          {
            id: 'combine',
            header: t('Both on'),
            cell: (reminder) =>
              reminder.amount_enabled && reminder.cycle_enabled
                ? t(COMBINE_MODE_LABEL_KEYS[reminder.combine_mode])
                : EMPTY,
          },
          {
            id: 'channels',
            header: t('Channels'),
            cellClassName: 'whitespace-normal',
            cell: (reminder) =>
              describeChannels(
                t,
                reminder.email_recipients,
                reminder.wecom_robot_ids.map(
                  (id) => robotNames.get(id) ?? t('Robot #{{id}}', { id })
                )
              ),
          },
          {
            id: 'status',
            header: t('Status'),
            cell: (reminder) => (
              <BadgeCell>
                <StatusBadge
                  label={reminder.enabled ? t('Enabled') : t('Disabled')}
                  variant={reminder.enabled ? 'success' : 'neutral'}
                  copyable={false}
                />
              </BadgeCell>
            ),
          },
          {
            id: 'last-notice',
            header: t('Last notice'),
            cell: (reminder) => (
              <LastNotice reminder={reminder} robotNames={robotNames} />
            ),
          },
          {
            id: 'actions',
            header: t('Actions'),
            className: 'text-right',
            cellClassName: 'text-right',
            cell: (reminder) => (
              <div className='flex items-center justify-end gap-1'>
                <ReminderTestButton
                  reminder={reminder}
                  robotNames={robotNames}
                />
                <StaticRowActions
                  editLabel={t('Edit')}
                  deleteLabel={t('Delete')}
                  menuLabel={t('Open menu')}
                  onEdit={
                    props.onEdit ? () => props.onEdit?.(reminder) : undefined
                  }
                  editDisabled={reminder.site_deleted}
                  onDelete={() => setDeleteTarget(reminder)}
                  menuItems={
                    <DropdownMenuItem
                      disabled={setEnabled.isPending}
                      onClick={() =>
                        setEnabled.mutate({
                          id: reminder.id,
                          enabled: !reminder.enabled,
                        })
                      }
                    >
                      {reminder.enabled ? t('Disable') : t('Enable')}
                    </DropdownMenuItem>
                  }
                />
              </div>
            ),
          },
        ]}
      />

      <ConfirmDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={t('Delete Reminder')}
        desc={t(
          'Delete reminder {{name}}? It will no longer send any notice.',
          {
            name: deleteTarget?.name ?? '',
          }
        )}
        confirmText={t('Delete')}
        destructive
        handleConfirm={handleDelete}
        isLoading={deleteReminder.isPending}
      />
    </div>
  )
}
