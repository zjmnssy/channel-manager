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
import { useEffect, useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { MultiSelect } from '@/components/multi-select'
import { TagInput } from '@/components/tag-input'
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
import { useWecomRobots } from '@/features/system-settings/integrations/wecom-robots/hooks/use-wecom-robots'

import { useReceivableBillSiteOptions } from '../../hooks/use-receivable-bill-site-options'
import { siteDisplayName } from '../../lib/site-name'
import { useSaveReminder } from '../hooks/use-save-reminder'
import {
  getReminderFormSchema,
  isReminderFormField,
  REMINDER_EMAIL_MAX_RECIPIENTS,
  REMINDER_FORM_DEFAULTS,
  toReminderFormValues,
  toReminderPayload,
  type ReminderFormMode,
  type ReminderFormValues,
} from '../lib/reminder-form'
import type { ReceivableBillReminder } from '../types'
import { ReminderModeFields } from './reminder-mode-fields'

type ReminderFormDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** The reminder to edit; null to create one. */
  reminder: ReceivableBillReminder | null
}

const FORM_ID = 'reminder-form'

export function ReminderFormDialog(props: ReminderFormDialogProps) {
  const { t } = useTranslation()
  const mode: ReminderFormMode = props.reminder ? 'update' : 'create'
  const { sites } = useReceivableBillSiteOptions()
  const robotsQuery = useWecomRobots()

  const schema = useMemo(() => getReminderFormSchema(t, mode), [t, mode])
  const form = useForm<ReminderFormValues>({
    resolver: zodResolver(schema),
    defaultValues: REMINDER_FORM_DEFAULTS,
  })

  useEffect(() => {
    if (!props.open) {
      form.reset(REMINDER_FORM_DEFAULTS)
      return
    }
    form.reset(
      props.reminder
        ? toReminderFormValues(props.reminder)
        : REMINDER_FORM_DEFAULTS
    )
  }, [props.open, props.reminder, form])

  // A deleted site has nothing to total, so it is not offered for a new reminder.
  // A disabled site is still offered: enabling it restarts the cycle cursor.
  const siteItems = sites
    .filter((site) => !site.deleted)
    .map((site) => ({
      value: String(site.id),
      label: siteDisplayName(t, site.name, site),
    }))
  const robotOptions = (robotsQuery.data ?? []).map((robot) => ({
    value: String(robot.id),
    label: robot.enabled
      ? robot.name
      : t('{{name}} (disabled)', { name: robot.name }),
  }))

  const save = useSaveReminder({
    onSaved: () => props.onOpenChange(false),
    onFieldError: (field, message) => {
      if (!isReminderFormField(field)) return false
      form.setError(field, { message })
      return true
    },
  })

  const submit = form.handleSubmit((values) =>
    save.mutate({
      id: props.reminder?.id,
      payload: toReminderPayload(values, mode),
    })
  )

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={mode === 'update' ? t('Edit reminder') : t('New reminder')}
      contentClassName='sm:max-w-xl'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='submit' form={FORM_ID} disabled={save.isPending}>
            {save.isPending ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form id={FORM_ID} onSubmit={submit} className='space-y-4'>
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
            name='site_id'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Site')}</FormLabel>
                {props.reminder ? (
                  // The site is fixed once the reminder exists.
                  <FormControl>
                    <Input value={props.reminder.site_name} readOnly disabled />
                  </FormControl>
                ) : (
                  <Select
                    value={field.value}
                    onValueChange={field.onChange}
                    items={siteItems}
                  >
                    <FormControl>
                      <SelectTrigger className='w-full'>
                        <SelectValue placeholder={t('Select a site')} />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent>
                      {siteItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
                <FormMessage />
              </FormItem>
            )}
          />

          <ReminderModeFields form={form} stored={props.reminder} />

          <div className='space-y-3'>
            <p className='text-sm font-medium'>{t('Channels')}</p>
            <FormField
              control={form.control}
              name='email_recipients'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Email recipients')}</FormLabel>
                  <FormControl>
                    <TagInput
                      value={field.value}
                      onChange={field.onChange}
                      placeholder={t(
                        'Type an email address and press Enter (up to {{max}})',
                        { max: REMINDER_EMAIL_MAX_RECIPIENTS }
                      )}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Configure the email service (SMTP or Resend) in System Settings first, or the email channel fails to send.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='wecom_robot_ids'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('WeCom group robots')}</FormLabel>
                  <FormControl>
                    <MultiSelect
                      options={robotOptions}
                      selected={field.value}
                      onChange={field.onChange}
                      placeholder={t('Select WeCom group robots')}
                      emptyText={t('No WeCom robots configured yet.')}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          {mode === 'create' && (
            <FormField
              control={form.control}
              name='enabled'
              render={({ field }) => (
                <FormItem className='flex items-center gap-3'>
                  <FormLabel>{t('Enabled')}</FormLabel>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
          )}
        </form>
      </Form>
    </Dialog>
  )
}
