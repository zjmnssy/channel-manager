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
import type { SubAccountSyncState } from './types'

export const SUB_ACCOUNT_QUERY_KEYS = {
  // The list and the options of the filters reload together.
  all: ['sub-accounts'],
  list: (p: number, size: number, keyword: string) => [
    'sub-accounts',
    'list',
    p,
    size,
    keyword,
  ],
  options: ['sub-accounts', 'options'],
} as const

export const USER_STATUS_ENABLED = 1

export const SUB_ACCOUNT_SYNC_STATE_LABEL_KEYS: Record<
  SubAccountSyncState,
  string
> = {
  synced: 'Synced',
  syncing: 'Syncing',
  failed: 'Sync failed, retrying automatically',
}
