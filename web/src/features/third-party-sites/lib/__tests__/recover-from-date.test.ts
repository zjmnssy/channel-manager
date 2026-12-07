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
import { describe, expect, test } from 'vitest'

import { defaultRecoverFromDate } from '../recover-from-date'

describe('defaultRecoverFromDate', () => {
  // 1795368600 = Beijing 2026-11-23 01:30 (UTC is still 11-22)
  test('uses the Beijing day the site was disabled on', () => {
    expect(
      defaultRecoverFromDate(
        { disabled_at: 1795368600, bill_start_date: 20261101 },
        20261126
      )
    ).toBe(20261123)
  })
  test('moves up to the bill start date when the site was disabled before it', () => {
    expect(
      defaultRecoverFromDate(
        { disabled_at: 1795368600, bill_start_date: 20261124 },
        20261126
      )
    ).toBe(20261124)
  })
  test('stays at today when the disable time is after today', () => {
    expect(
      defaultRecoverFromDate(
        { disabled_at: 1795368600, bill_start_date: 0 },
        20261120
      )
    ).toBe(20261120)
  })
})
