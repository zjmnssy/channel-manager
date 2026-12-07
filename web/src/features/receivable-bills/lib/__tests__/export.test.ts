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
import type { TFunction } from 'i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { ReceivableBillSite } from '../../types'
import {
  downloadBlob,
  exportSiteNames,
  receivableBillFileName,
} from '../export'

const t = ((key: string) => key) as unknown as TFunction

describe('receivableBillFileName', () => {
  it('uses the site name and replaces characters invalid in file names', () => {
    expect(receivableBillFileName(['A/B:C'], 20261101, 20261123, t)).toBe(
      'A_B_C-Receivable Bills-20261101-20261123.xlsx'
    )
  })

  it('replaces backslashes, quotes and wildcards in the site name', () => {
    expect(
      receivableBillFileName(['A\\B*"C?<D>|E'], 20261101, 20261123, t)
    ).toBe('A_B__C__D__E-Receivable Bills-20261101-20261123.xlsx')
  })

  it('uses "All Sites" when no site is selected', () => {
    expect(receivableBillFileName([], 20261101, 20261123, t)).toBe(
      'All Sites-Receivable Bills-20261101-20261123.xlsx'
    )
  })

  it('uses "Multiple Sites" when several sites are selected', () => {
    expect(receivableBillFileName(['A', 'B'], 20261101, 20261123, t)).toBe(
      'Multiple Sites-Receivable Bills-20261101-20261123.xlsx'
    )
  })
})

describe('exportSiteNames', () => {
  const sites: ReceivableBillSite[] = [
    { id: 1, name: 'Site A', group: '华东', deleted: false, disabled: false },
    { id: 2, name: 'Site B', group: '华南', deleted: true, disabled: false },
    { id: 3, name: 'Site C', group: '华东', deleted: false, disabled: true },
    { id: 4, name: 'Site D', group: '', deleted: false, disabled: false },
  ]

  it('names the picked sites when there is no group filter', () => {
    expect(exportSiteNames(['2'], [], sites)).toEqual(['Site B'])
    expect(exportSiteNames([], [], sites)).toEqual([])
  })

  it('names the sites of the picked groups, deleted and disabled ones too', () => {
    expect(exportSiteNames([], ['华南'], sites)).toEqual(['Site B'])
    expect(exportSiteNames([], ['华东'], sites)).toEqual(['Site A', 'Site C'])
  })

  it('keeps only the picked sites that are in the picked groups', () => {
    expect(exportSiteNames(['1', '4'], ['华东'], sites)).toEqual(['Site A'])
  })

  it('falls back to the picked sites when none of them is in the picked groups', () => {
    expect(exportSiteNames(['2'], ['华东'], sites)).toEqual(['Site B'])
  })

  it('names a picked site by its ID while the sites are not loaded', () => {
    expect(exportSiteNames(['9'], [], [])).toEqual(['9'])
    expect(exportSiteNames(['9'], ['华东'], [])).toEqual(['9'])
  })
})

describe('downloadBlob', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('clicks an attached anchor and revokes the URL only after a delay', () => {
    vi.useFakeTimers()
    const createObjectURL = vi.fn(() => 'blob:bills')
    const revokeObjectURL = vi.fn()
    Object.assign(URL, { createObjectURL, revokeObjectURL })
    const attachedOnClick: boolean[] = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
      this: HTMLAnchorElement
    ) {
      attachedOnClick.push(document.body.contains(this))
    })

    downloadBlob(new Blob(['x']), 'a.xlsx')

    expect(attachedOnClick).toEqual([true])
    expect(document.body.querySelector('a[download]')).toBeNull()
    expect(revokeObjectURL).not.toHaveBeenCalled()
    vi.runAllTimers()
    expect(revokeObjectURL).toHaveBeenCalledWith('blob:bills')
  })
})
