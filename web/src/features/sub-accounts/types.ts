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
import type { useSecureVerification } from '@/features/auth/secure-verification'
import type { ApiResponse, Page } from '@/features/receivable-bills/types'

export type { ApiResponse, Page }

/** The step-up ceremony the page shares with every risky action. */
export type RequestVerification = ReturnType<
  typeof useSecureVerification
>['requestVerification']

export type SubAccountSyncState = 'synced' | 'syncing' | 'failed'

/** One row of the provider's sub-account list. */
export type SubAccount = {
  id: number
  username: string
  display_name: string
  status: number // 1 enabled, 2 disabled
  /** Disabled by the platform administrator; the provider cannot enable it. */
  platform_disabled: boolean
  /** Unix seconds of the freeze; 0 = not frozen. */
  channels_frozen_at: number
  sync_state: SubAccountSyncState
  channel_count: number
  created_at: number
  last_login_at: number
}

/** Filter choice of the channel and payable pages; includes deleted ones. */
export type SubAccountOption = {
  id: number
  username: string
  display_name: string
  deleted: boolean
}

export type SubAccountListParams = {
  p: number
  page_size: number
  keyword?: string
}

export type SubAccountCreateBody = {
  username: string
  display_name: string
  password: string
}

export type SubAccountManageAction =
  | 'disable'
  | 'enable'
  | 'freeze'
  | 'unfreeze'
