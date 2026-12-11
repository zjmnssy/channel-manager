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
import { Input } from '@/components/ui/input'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'
import { AuthOperationError } from '@/lib/secure-verification'

import { createSubAccount } from '../api'
import type { RequestVerification } from '../types'

const NAME_MAX_LENGTH = 20

const createSchema = z
  .object({
    username: z
      .string()
      .trim()
      .min(1, 'Username is required')
      .max(NAME_MAX_LENGTH, 'Must be at most 20 characters'),
    display_name: z
      .string()
      .trim()
      .max(NAME_MAX_LENGTH, 'Must be at most 20 characters'),
    password: accountPasswordSchema,
    confirmPassword: z.string(),
  })
  .refine((data) => data.password === data.confirmPassword, {
    message: 'Passwords do not match',
    path: ['confirmPassword'],
  })
type CreateValues = z.infer<typeof createSchema>
const emptyValues: CreateValues = {
  username: '',
  display_name: '',
  password: '',
  confirmPassword: '',
}

type SubAccountCreateDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  requestVerification: RequestVerification
  /** The step-up dialog is showing; this one yields to it. */
  verificationActive: boolean
  onCreated: () => void
}

export function SubAccountCreateDialog(props: SubAccountCreateDialogProps) {
  const { t } = useTranslation()
  const [pending, setPending] = useState(false)
  const form = useForm<CreateValues>({
    resolver: zodResolver(createSchema),
    defaultValues: emptyValues,
  })

  const handleOpenChange = (open: boolean) => {
    if (!open) form.reset(emptyValues)
    props.onOpenChange(open)
  }

  // The values are checked before the proof is asked for, so a typo costs
  // no single-use proof.
  const submit = async (values: CreateValues) => {
    setPending(true)
    try {
      const proof = await props.requestVerification({
        scope: 'supplier.sub_account.create',
        title: t('Verify to create sub-account'),
        description: t('Confirm your identity before creating a sub-account.'),
      })
      if (!proof) return
      const result = await createSubAccount(
        {
          username: values.username,
          display_name: values.display_name,
          password: values.password,
        },
        proof.proof_token
      )
      if (!result.success) {
        handleServerError(result, t('Failed to create sub-account'))
        return
      }
      toast.success(t('Sub-account created'))
      handleOpenChange(false)
      props.onCreated()
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error),
        t('Failed to create sub-account')
      )
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open={props.open && !props.verificationActive}
      onOpenChange={handleOpenChange}
      title={t('Create Sub-account')}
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
            form='sub-account-create-form'
            disabled={pending}
          >
            {pending && <Loader2 className='size-4 animate-spin' />}
            {t('Create')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id='sub-account-create-form'
          onSubmit={form.handleSubmit(submit)}
          className='space-y-4'
        >
          <FormField
            control={form.control}
            name='username'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Username')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    autoComplete='off'
                    maxLength={NAME_MAX_LENGTH}
                    placeholder={t('Enter username')}
                    disabled={pending}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='display_name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Display Name')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    autoComplete='off'
                    maxLength={NAME_MAX_LENGTH}
                    placeholder={t('Enter display name')}
                    disabled={pending}
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='password'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Password')}</FormLabel>
                <FormControl>
                  <PasswordInput
                    {...field}
                    autoComplete='new-password'
                    placeholder={t('Enter password (8–128 characters)')}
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
                <FormLabel>{t('Confirm password')}</FormLabel>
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
