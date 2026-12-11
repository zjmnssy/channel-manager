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
import type { ColumnDef } from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { LongText } from '@/components/long-text'
import { StatusBadge } from '@/components/status-badge'
import { TableId } from '@/components/table-id'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  SUB_ACCOUNT_SYNC_STATE_LABEL_KEYS,
  USER_STATUS_ENABLED,
} from '../constants'
import type { RequestVerification, SubAccount } from '../types'
import { DataTableRowActions } from './data-table-row-actions'

type SubAccountsColumnsParams = {
  requestVerification: RequestVerification
  verificationActive: boolean
  onChanged: () => void
}

export function useSubAccountsColumns(
  params: SubAccountsColumnsParams
): ColumnDef<SubAccount>[] {
  const { t } = useTranslation()
  const { requestVerification, verificationActive, onChanged } = params
  return useMemo<ColumnDef<SubAccount>[]>(
    () => [
      {
        accessorKey: 'id',
        header: t('ID'),
        cell: ({ row }) => (
          <TableId
            value={row.original.id}
            className='w-[60px] [font-family:inherit] text-sm'
          />
        ),
        size: 80,
        meta: { mobileOrder: 10 },
      },
      {
        accessorKey: 'username',
        header: t('Username'),
        cell: ({ row }) => (
          <LongText className='max-w-[180px] text-sm font-normal'>
            {row.original.username}
          </LongText>
        ),
        size: 200,
        meta: { mobileTitle: true },
      },
      {
        accessorKey: 'display_name',
        header: t('Display Name'),
        cell: ({ row }) => (
          <LongText className='max-w-[180px] text-sm font-normal'>
            {row.original.display_name || '-'}
          </LongText>
        ),
        size: 200,
        meta: { mobileOrder: 20 },
      },
      {
        id: 'status',
        header: t('Status'),
        cell: ({ row }) => {
          const account = row.original
          if (account.platform_disabled) {
            return (
              <StatusBadge
                label={t('Disabled by the platform')}
                variant='danger'
                copyable={false}
                className='font-normal'
              />
            )
          }
          if (account.status === USER_STATUS_ENABLED) {
            return (
              <StatusBadge
                label={t('Enabled')}
                variant='success'
                copyable={false}
                className='font-normal'
              />
            )
          }
          return (
            <StatusBadge
              label={t('Disabled')}
              variant='neutral'
              copyable={false}
              className='font-normal'
            />
          )
        },
        size: 160,
        meta: { mobileBadge: true },
      },
      {
        id: 'channels_frozen',
        header: t('Channel Freeze'),
        cell: ({ row }) => {
          const account = row.original
          const frozen = account.channels_frozen_at > 0
          return (
            <div className='flex flex-col items-start gap-1'>
              <StatusBadge
                label={frozen ? t('Frozen') : t('Not frozen')}
                variant={frozen ? 'warning' : 'neutral'}
                copyable={false}
                className='font-normal'
              />
              <span
                data-table-text='secondary'
                className={cn(
                  'text-xs',
                  account.sync_state === 'failed'
                    ? 'text-destructive'
                    : 'text-muted-foreground'
                )}
              >
                {t(SUB_ACCOUNT_SYNC_STATE_LABEL_KEYS[account.sync_state])}
              </span>
            </div>
          )
        },
        size: 220,
        meta: { mobileOrder: 30 },
      },
      {
        accessorKey: 'channel_count',
        header: t('Channel Count'),
        cell: ({ row }) => (
          <span className='tabular-nums'>{row.original.channel_count}</span>
        ),
        size: 100,
        meta: { mobileOrder: 40 },
      },
      {
        accessorKey: 'created_at',
        header: t('Created At'),
        cell: ({ row }) => (
          <span className='tabular-nums'>
            {formatTimestampToDate(row.original.created_at)}
          </span>
        ),
        size: 180,
        meta: { mobileOrder: 50 },
      },
      {
        accessorKey: 'last_login_at',
        header: t('Last Login'),
        cell: ({ row }) => (
          <span className='tabular-nums'>
            {formatTimestampToDate(row.original.last_login_at)}
          </span>
        ),
        size: 180,
        meta: { mobileOrder: 60 },
      },
      {
        id: 'actions',
        header: () => t('Actions'),
        cell: ({ row }) => (
          <DataTableRowActions
            subAccount={row.original}
            requestVerification={requestVerification}
            verificationActive={verificationActive}
            onChanged={onChanged}
          />
        ),
        meta: { pinned: 'right' as const },
      },
    ],
    [t, requestVerification, verificationActive, onChanged]
  )
}
