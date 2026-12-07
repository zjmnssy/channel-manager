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
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { requireServerSuccess } from '@/lib/server-error-message'

import { listReceivableBillSites } from '../api'
import { RECEIVABLE_BILL_QUERY_KEYS } from '../constants'
import { siteDisplayName } from '../lib/site-name'

/**
 * Sites for the filters: `sites` keeps plain names, `options` marks a deleted
 * or disabled site, and `groupOptions` lists each group of those sites once.
 * Pass `excludeDisabled` where a disabled site has nothing to show, such as
 * the trend chart.
 */
export function useReceivableBillSiteOptions(
  params: { excludeDisabled?: boolean } = {}
) {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: RECEIVABLE_BILL_QUERY_KEYS.sites,
    queryFn: async () =>
      requireServerSuccess(await listReceivableBillSites()).data ?? [],
  })
  const sites = (query.data ?? []).filter(
    (site) => !params.excludeDisabled || !site.disabled
  )
  const options = sites.map((site) => ({
    value: String(site.id),
    label: siteDisplayName(t, site.name, site),
  }))
  const groupOptions = [
    ...new Set(sites.map((site) => site.group).filter((group) => group !== '')),
  ]
    .sort()
    .map((group) => ({ value: group, label: group }))
  return { sites, options, groupOptions }
}
