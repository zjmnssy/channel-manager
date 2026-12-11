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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  ApiResponse,
  Page,
  SubAccount,
  SubAccountCreateBody,
  SubAccountListParams,
  SubAccountManageAction,
  SubAccountOption,
} from './types'

const BASE = '/api/sub_account'

// A step-up proof is single-use, so the request carrying it must never be
// replayed by the auth-refresh interceptor; it refreshes first instead.
function proofConfig(proofToken: string) {
  return {
    headers: { 'X-Security-Proof': proofToken },
    singleUseAuthorization: true,
  }
}

export async function getSubAccounts(
  params: SubAccountListParams
): Promise<ApiResponse<Page<SubAccount>>> {
  const res = await api.get(`${BASE}/`, { params })
  return res.data
}

/** Every sub-account of the provider, deleted ones included. */
export async function getSubAccountOptions(): Promise<SubAccountOption[]> {
  const res = await api.get(`${BASE}/options`)
  return (
    requireServerSuccess<ApiResponse<SubAccountOption[]>>(res.data).data ?? []
  )
}

/** Needs a `supplier.sub_account.create` proof. */
export async function createSubAccount(
  body: SubAccountCreateBody,
  proofToken: string
): Promise<ApiResponse<SubAccount>> {
  const res = await api.post(`${BASE}/`, body, proofConfig(proofToken))
  return res.data
}

/** Needs a `supplier.sub_account.update` proof for this account. */
export async function updateSubAccountPassword(
  id: number,
  password: string,
  proofToken: string
): Promise<ApiResponse<unknown>> {
  const res = await api.put(
    `${BASE}/${id}/password`,
    { password },
    proofConfig(proofToken)
  )
  return res.data
}

/**
 * Disabling and enabling need a `supplier.sub_account.manage` proof; freezing
 * and unfreezing need none.
 */
export async function manageSubAccount(
  id: number,
  action: SubAccountManageAction,
  proofToken?: string
): Promise<ApiResponse<SubAccount>> {
  const res = await api.post(
    `${BASE}/${id}/manage`,
    { action },
    proofToken ? proofConfig(proofToken) : undefined
  )
  return res.data
}
