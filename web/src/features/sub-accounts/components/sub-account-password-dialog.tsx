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
import { zodResolver } from '@hookform/resolvers/zod'
import { Loader2 } from 'lucide-react'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'
import { AuthOperationError } from '@/lib/secure-verification'

import { updateSubAccountPassword } from '../api'
import type { RequestVerification, SubAccount } from '../types'

const passwordSchema = z
  .object({
    password: accountPasswordSchema,
    confirmPassword: z.string(),
  })
  .refine((data) => data.password === data.confirmPassword, {
    message: 'Passwords do not match',
    path: ['confirmPassword'],
  })
type PasswordValues = z.infer<typeof passwordSchema>
const emptyValues: PasswordValues = { password: '', confirmPassword: '' }

type SubAccountPasswordDialogProps = {
  subAccount: SubAccount
  open: boolean
  onOpenChange: (open: boolean) => void
  requestVerification: RequestVerification
  /** The step-up dialog is showing; this one yields to it. */
  verificationActive: boolean
}

export function SubAccountPasswordDialog(props: SubAccountPasswordDialogProps) {
  const { t } = useTranslation()
  const [pending, setPending] = useState(false)
  const form = useForm<PasswordValues>({
    resolver: zodResolver(passwordSchema),
    defaultValues: emptyValues,
  })

  const handleOpenChange = (open: boolean) => {
    if (!open) form.reset(emptyValues)
    props.onOpenChange(open)
  }

  const submit = async (values: PasswordValues) => {
    setPending(true)
    try {
      const proof = await props.requestVerification({
        scope: 'supplier.sub_account.update',
        context: { user_id: props.subAccount.id },
        title: t('Verify to change sub-account password'),
        description: t(
          'Confirm your identity before changing the account {{username}}.',
          { username: props.subAccount.username }
        ),
      })
      if (!proof) return
      const result = await updateSubAccountPassword(
        props.subAccount.id,
        values.password,
        proof.proof_token
      )
      if (!result.success) {
        handleServerError(result, t('Failed to change password'))
        return
      }
      toast.success(t('Password changed successfully'))
      handleOpenChange(false)
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error),
        t('Failed to change password')
      )
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={props.open && !props.verificationActive}
      onOpenChange={handleOpenChange}
      title={t('Change Password')}
      description={
        <>
          <span className='block font-semibold'>
            {props.subAccount.username}
          </span>
          <span className='block'>
            {t(
              "After the change, the sub-account's signed-in sessions end immediately"
            )}
          </span>
        </>
      }
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => handleOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='sub-account-password-form'
            disabled={pending}
          >
            {pending && <Loader2 className='size-4 animate-spin' />}
            {t('Change Password')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id='sub-account-password-form'
          onSubmit={form.handleSubmit(submit)}
          className='space-y-4'
        >
          <FormField
            control={form.control}
            name='password'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('New Password')}</FormLabel>
                <FormControl>
                  <PasswordInput
                    {...field}
                    autoComplete='new-password'
                    disabled={pending}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='confirmPassword'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Confirm New Password')}</FormLabel>
                <FormControl>
                  <PasswordInput
                    {...field}
                    autoComplete='new-password'
                    disabled={pending}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
