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
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'

import type { SubAccount, SubAccountManageAction } from '../types'

type SubAccountConfirmDialogProps = {
  /** The action to confirm; null keeps the dialog closed. */
  action: SubAccountManageAction | null
  subAccount: SubAccount
  isLoading: boolean
  onCancel: () => void
  onConfirm: () => void
}

export function SubAccountConfirmDialog(props: SubAccountConfirmDialogProps) {
  const { t } = useTranslation()
  const texts: Record<SubAccountManageAction, { title: string; desc: string }> =
    {
      disable: {
        title: t('Disable'),
        desc: t(
          'The sub-account will not be able to sign in, and its signed-in sessions end immediately; its channels keep being pushed. To stop its channels, freeze them instead.'
        ),
      },
      enable: {
        title: t('Enable'),
        desc: t('The sub-account will be able to sign in again.'),
      },
      freeze: {
        title: t('Freeze Channels'),
        desc: t(
          'All channels of this sub-account will be disabled on every downstream site, and channels created while frozen will not be synced to sites; channel statuses on the platform do not change.'
        ),
      },
      unfreeze: {
        title: t('Unfreeze Channels'),
        desc: t(
          'Channels on downstream sites will be restored to their status on the platform (channels the site disabled automatically are left alone).'
        ),
      },
    }
  const text = props.action ? texts[props.action] : null

  return (
    <ConfirmDialog
      open={props.action !== null}
      onOpenChange={(open) => !open && props.onCancel()}
      title={text?.title}
      desc={
        <div className='flex flex-col gap-2'>
          <p>
            {t('Sub-account')}{' '}
            <span className='font-semibold'>{props.subAccount.username}</span>
          </p>
          <p>{text?.desc}</p>
        </div>
      }
      confirmText={text?.title}
      destructive={props.action === 'disable' || props.action === 'freeze'}
      isLoading={props.isLoading}
      handleConfirm={props.onConfirm}
    />
  )
}
