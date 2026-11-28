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

// The console entry, which forwards platform finance to the daily receivable
// bills, and the two bill pages it reads.
const PLATFORM_FINANCE_PAGES = new Set([
  '/dashboard',
  '/receivable-bills',
  '/payable-bills',
])

/**
 * Whether a platform finance user may open this console path: one of
 * {@link PLATFORM_FINANCE_PAGES}, with or without a trailing slash, or an
 * error page. The authenticated layout sends every other path to the 403 page.
 */
export function isPlatformFinancePath(pathname: string): boolean {
  const path = pathname.replace(/\/+$/, '')
  return PLATFORM_FINANCE_PAGES.has(path) || path.startsWith('/errors/')
}
