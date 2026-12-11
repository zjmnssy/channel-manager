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
import {
  KeyRound,
  Power,
  PowerOff,
  Snowflake,
  Sun,
  type LucideIcon,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'

import { manageSubAccount } from '../api'
import { USER_STATUS_ENABLED } from '../constants'
import type {
  RequestVerification,
  SubAccount,
  SubAccountManageAction,
} from '../types'
import { SubAccountConfirmDialog } from './sub-account-confirm-dialog'
import { SubAccountPasswordDialog } from './sub-account-password-dialog'

type RowActionButtonProps = {
  label: string
  icon: LucideIcon
  onClick: () => void
  disabled?: boolean
  /** Why the button is disabled; shown on hover and focus. */
  disabledReason?: string
}

function RowActionButton(props: RowActionButtonProps) {
  const Icon = props.icon
  const disabled = Boolean(props.disabled)
  // A disabled button gets no pointer or focus events, so the tooltip hangs on
  // a focusable wrapper around it.
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            className='inline-flex'
            tabIndex={disabled && props.disabledReason ? 0 : undefined}
          />
        }
      >
        <Button
          variant='ghost'
          size='icon-sm'
          aria-label={props.label}
          disabled={disabled}
          onClick={props.onClick}
        >
          <Icon aria-hidden='true' />
        </Button>
      </TooltipTrigger>
      <TooltipContent>
        {disabled && props.disabledReason ? props.disabledReason : props.label}
      </TooltipContent>
    </Tooltip>
  )
}

const MANAGE_ACTION_VERIFY_TITLES = {
  disable: 'Verify to disable sub-account',
  enable: 'Verify to enable sub-account',
} as const

const MANAGE_ACTION_SUCCESS_MESSAGES: Record<SubAccountManageAction, string> = {
  disable: 'Sub-account disabled',
  enable: 'Sub-account enabled',
  freeze: 'Channels frozen',
  unfreeze: 'Channels unfrozen',
}

type DataTableRowActionsProps = {
  subAccount: SubAccount
  requestVerification: RequestVerification
  verificationActive: boolean
  onChanged: () => void
}

export function DataTableRowActions(props: DataTableRowActionsProps) {
  const { t } = useTranslation()
  const subAccount = props.subAccount
  const [passwordOpen, setPasswordOpen] = useState(false)
  const [confirmAction, setConfirmAction] =
    useState<SubAccountManageAction | null>(null)
  const [pending, setPending] = useState(false)

  const enabled = subAccount.status === USER_STATUS_ENABLED
  const frozen = subAccount.channels_frozen_at > 0
  const toggleAction = enabled ? 'disable' : 'enable'
  const freezeAction = frozen ? 'unfreeze' : 'freeze'

  // Disabling and enabling need a step-up proof; freezing and unfreezing only
  // the confirmation.
  const handleManage = async (action: SubAccountManageAction) => {
    setPending(true)
    try {
      if (action === 'freeze' || action === 'unfreeze') {
        const result = await manageSubAccount(subAccount.id, action)
        if (!result.success) {
          handleServerError(result, t('Failed to update sub-account'))
          return
        }
      } else {
        const proof = await props.requestVerification({
          scope: 'supplier.sub_account.manage',
          context: { user_id: subAccount.id, action },
          title: t(MANAGE_ACTION_VERIFY_TITLES[action]),
          description: t(
            'Confirm your identity before changing the account {{username}}.',
            { username: subAccount.username }
          ),
        })
        if (!proof) return
        const result = await manageSubAccount(
          subAccount.id,
          action,
          proof.proof_token
        )
        if (!result.success) {
          handleServerError(result, t('Failed to update sub-account'))
          return
        }
      }
      toast.success(t(MANAGE_ACTION_SUCCESS_MESSAGES[action]))
      setConfirmAction(null)
      props.onChanged()
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error),
        t('Failed to update sub-account')
      )
    } finally {
      setPending(false)
    }
  }

  return (
    <div className='-ml-1.5 flex items-center gap-1'>
      <RowActionButton
        label={t('Change Password')}
        icon={KeyRound}
        onClick={() => setPasswordOpen(true)}
      />
      <RowActionButton
        label={enabled ? t('Disable') : t('Enable')}
        icon={enabled ? PowerOff : Power}
        onClick={() => setConfirmAction(toggleAction)}
        disabled={!enabled && subAccount.platform_disabled}
        disabledReason={t(
          'Disabled by the platform administrator. Contact the platform administrator to enable it'
        )}
      />
      <RowActionButton
        label={frozen ? t('Unfreeze Channels') : t('Freeze Channels')}
        icon={frozen ? Sun : Snowflake}
        onClick={() => setConfirmAction(freezeAction)}
      />

      <SubAccountPasswordDialog
        subAccount={subAccount}
        open={passwordOpen}
        onOpenChange={setPasswordOpen}
        requestVerification={props.requestVerification}
        verificationActive={props.verificationActive}
      />
      <SubAccountConfirmDialog
        action={props.verificationActive ? null : confirmAction}
        subAccount={subAccount}
        isLoading={pending}
        onCancel={() => setConfirmAction(null)}
        onConfirm={() => confirmAction && void handleManage(confirmAction)}
      />
    </div>
  )
}
