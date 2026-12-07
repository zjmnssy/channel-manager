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
export const THIRD_PARTY_SITES_QUERY_KEY = ['third-party-sites'] as const

// Under the site list key, so saving or deleting a site refreshes the groups too.
export const THIRD_PARTY_SITE_GROUPS_QUERY_KEY = [
  ...THIRD_PARTY_SITES_QUERY_KEY,
  'groups',
] as const

export const THIRD_PARTY_SITE_TYPE_OPTIONS = [
  { value: 'newapi', labelKey: 'Native NewAPI' },
] as const

export const THIRD_PARTY_SITE_ROLE_OPTIONS = [
  { value: 'admin', labelKey: 'Admin' },
  { value: 'common', labelKey: 'Common User' },
] as const

export const SUCCESS_MESSAGES = {
  SITE_CREATED: 'Site created successfully',
  SITE_UPDATED: 'Site updated successfully',
  SITE_DELETED: 'Site deleted successfully',
  SITE_DISABLED: 'Site disabled successfully',
  SITE_ENABLED: 'Site enabled successfully',
} as const
