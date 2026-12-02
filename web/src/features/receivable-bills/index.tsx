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
import { getRouteApi } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useIsPlatformFinance } from '@/hooks/use-admin'

import { DailyBillsTable } from './components/daily-bills-table'
import { TrendPanel } from './components/trend-panel'
import { RemindersPanel } from './reminders/components/reminders-panel'

const route = getRouteApi('/_authenticated/receivable-bills/')

export function ReceivableBills() {
  const { t } = useTranslation()
  const navigate = route.useNavigate()
  const platformFinance = useIsPlatformFinance()
  let tab = route.useSearch().tab ?? 'trend'
  // Platform finance has only the daily bills; a URL asking for the trend or
  // the reminders shows them too.
  if (platformFinance) {
    tab = 'daily'
  }

  return (
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>{t('Receivable Bills')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='flex h-full min-h-0 flex-col gap-4'>
          <Tabs
            value={tab}
            onValueChange={(value) => {
              if (
                value === 'trend' ||
                value === 'daily' ||
                value === 'reminders'
              ) {
                void navigate({ search: (prev) => ({ ...prev, tab: value }) })
              }
            }}
          >
            <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
              {!platformFinance && (
                <TabsTrigger value='trend'>
                  {t('Consumption Trend')}
                </TabsTrigger>
              )}
              <TabsTrigger value='daily'>{t('Daily Bills')}</TabsTrigger>
              {!platformFinance && (
                <TabsTrigger value='reminders'>
                  {t('Bill Reminders')}
                </TabsTrigger>
              )}
            </TabsList>
          </Tabs>
          <div className='min-h-0 flex-1'>
            {tab === 'daily' && <DailyBillsTable />}
            {tab === 'trend' && <TrendPanel />}
            {tab === 'reminders' && <RemindersPanel />}
          </div>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
