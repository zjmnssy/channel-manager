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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useEffect, useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'

import {
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../../../components/settings-form-layout'
import { createWecomRobot, updateWecomRobot } from '../api'
import {
  SUCCESS_MESSAGES,
  WECOM_ROBOTS_QUERY_KEY,
  WECOM_ROBOT_LANGUAGE_OPTIONS,
} from '../constants'
import {
  getWecomRobotFormSchema,
  toWecomRobotFormValues,
  toWecomRobotPayload,
  WECOM_ROBOT_FORM_DEFAULTS,
  type WecomRobotFormMode,
  type WecomRobotFormValues,
} from '../lib/wecom-robot-form'
import type { WecomRobot } from '../types'

type WecomRobotFormDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  robot: WecomRobot | null
}

const FORM_ID = 'wecom-robot-form'

function isFormField(value: unknown): value is keyof WecomRobotFormValues {
  return (
    typeof value === 'string' && Object.hasOwn(WECOM_ROBOT_FORM_DEFAULTS, value)
  )
}

export function WecomRobotFormDialog(props: WecomRobotFormDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const mode: WecomRobotFormMode = props.robot ? 'update' : 'create'

  const schema = useMemo(() => getWecomRobotFormSchema(t, mode), [t, mode])
  const form = useForm<WecomRobotFormValues>({
    resolver: zodResolver(schema),
    defaultValues: WECOM_ROBOT_FORM_DEFAULTS,
  })

  useEffect(() => {
    if (!props.open) {
      form.reset(WECOM_ROBOT_FORM_DEFAULTS)
      return
    }
    form.reset(
      props.robot
        ? toWecomRobotFormValues(props.robot)
        : WECOM_ROBOT_FORM_DEFAULTS
    )
  }, [props.open, props.robot, form])

  const languageItems = WECOM_ROBOT_LANGUAGE_OPTIONS.map((option) => ({
    value: option.value,
    label: t(option.labelKey),
  }))

  const mutation = useMutation({
    mutationFn: async () => {
      const payload = toWecomRobotPayload(form.getValues(), mode)
      let res
      try {
        res = props.robot
          ? await updateWecomRobot(props.robot.id, payload)
          : await createWecomRobot(payload)
      } catch (error) {
        // The original error can carry the request body (with the webhook URL)
        // in its config, and the MutationCache keeps the thrown error.
        throw createServerError(
          isAxiosError(error) ? error.response?.data : undefined,
          getServerErrorMessage(error)
        )
      }
      if (!res.success) throw createServerError(res)
      return res
    },
    onSuccess: () => {
      toast.success(
        t(
          mode === 'update'
            ? SUCCESS_MESSAGES.ROBOT_UPDATED
            : SUCCESS_MESSAGES.ROBOT_CREATED
        )
      )
      void queryClient.invalidateQueries({ queryKey: WECOM_ROBOTS_QUERY_KEY })
      props.onOpenChange(false)
    },
    onError: (error: Error) => {
      const field = (error.cause as { field?: unknown } | undefined)?.field
      if (isFormField(field)) {
        form.setError(field, { message: error.message })
        return
      }
      handleServerError(error)
    },
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={mode === 'update' ? t('Edit Robot') : t('Add Robot')}
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={FORM_ID} disabled={mutation.isPending}>
            {mutation.isPending ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={FORM_ID}
          onSubmit={form.handleSubmit(() => mutation.mutate())}
          className='space-y-4'
        >
          <FormField
            control={form.control}
            name='name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Name')}</FormLabel>
                <FormControl>
                  <Input {...field} autoComplete='off' />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='webhook_url'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Webhook URL')}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    autoComplete='off'
                    spellCheck={false}
                    autoCapitalize='off'
                    autoCorrect='off'
                    placeholder={props.robot?.webhook_url_masked}
                  />
                </FormControl>
                {mode === 'update' && (
                  <FormDescription>
                    {t('Leave blank to keep the existing address')}
                  </FormDescription>
                )}
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='language'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Message language')}</FormLabel>
                <Select
                  value={field.value}
                  onValueChange={field.onChange}
                  items={languageItems}
                >
                  <FormControl>
                    <SelectTrigger className='w-full'>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent>
                    {languageItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enabled')}</FormLabel>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
