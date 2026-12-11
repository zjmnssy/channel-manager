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
import { useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'

import { SubAccountCreateDialog } from './components/sub-account-create-dialog'
import { SubAccountsTable } from './components/sub-accounts-table'
import { SUB_ACCOUNT_QUERY_KEYS } from './constants'

export function SubAccounts() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [createOpen, setCreateOpen] = useState(false)
  // The step-up dialog mounts once here; every risky action asks it.
  const verification = useSecureVerification()

  return (
    <>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('Sub-accounts')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <Button size='sm' onClick={() => setCreateOpen(true)}>
            <Plus className='h-4 w-4' aria-hidden='true' />
            {t('Create Sub-account')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <SubAccountsTable
            requestVerification={verification.requestVerification}
            verificationActive={verification.isActive}
          />
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <SubAccountCreateDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        requestVerification={verification.requestVerification}
        verificationActive={verification.isActive}
        onCreated={() =>
          void queryClient.invalidateQueries({
            queryKey: SUB_ACCOUNT_QUERY_KEYS.all,
          })
        }
      />
      <SecureVerificationDialog {...verification.dialogProps} />
    </>
  )
}
