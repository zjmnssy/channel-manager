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
import { z } from 'zod'

import { beijingToday } from '@/features/receivable-bills/lib/bill-date'

import type { ThirdPartySite } from '../types'

export const recoverFromDateSchema = z.object({
  recover_from_date: z.number().int().positive(),
})

export type RecoverFromDateValues = z.infer<typeof recoverFromDateSchema>

/** The Beijing day the site was disabled on, kept between the bill start date and today. */
export function defaultRecoverFromDate(
  site: Pick<ThirdPartySite, 'disabled_at' | 'bill_start_date'>,
  today: number
): number {
  const disabledDay = beijingToday(new Date(site.disabled_at * 1000))
  const earliest = site.bill_start_date > 0 ? site.bill_start_date : disabledDay
  return Math.min(Math.max(disabledDay, earliest), today)
}
