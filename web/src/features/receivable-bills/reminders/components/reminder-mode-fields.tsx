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
import { useId } from 'react'
import { useWatch, type UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Checkbox } from '@/components/ui/checkbox'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

import {
  COMBINE_MODE_LABEL_KEYS,
  MONTH_DAYS,
  WEEKDAY_LABEL_KEYS,
} from '../constants'
import {
  getRestartNotices,
  type ReminderFormValues,
  type RestartNotices,
} from '../lib/reminder-form'
import type { ReceivableBillReminder } from '../types'

type ReminderModeFieldsProps = {
  form: UseFormReturn<ReminderFormValues>
  /** The reminder being edited; null when creating. */
  stored: ReceivableBillReminder | null
}

const COMBINE_MODES = ['concurrent', 'exclusive'] as const

// The shared toggle marks a pressed item with bg-muted alone, which is the
// dialog's own background in the dark theme and next to it in the light one.
// A chosen day takes the primary color instead, like a picked calendar date.
const REMINDER_DAY_ITEM_CLASS =
  'aria-pressed:border-primary aria-pressed:bg-primary aria-pressed:text-primary-foreground'

/** The amount reminder, the cycle reminder and how the two work together. */
export function ReminderModeFields(props: ReminderModeFieldsProps) {
  const { t } = useTranslation()
  const id = useId()
  const form = props.form
  const amountEnabled = useWatch({
    control: form.control,
    name: 'amount_enabled',
  })
  const cycleEnabled = useWatch({
    control: form.control,
    name: 'cycle_enabled',
  })
  const cycleType = useWatch({ control: form.control, name: 'cycle_type' })
  // Watched so the notices below follow the edit; the values are read whole.
  useWatch({ control: form.control, name: 'amount_threshold' })
  useWatch({ control: form.control, name: 'cycle_days' })
  const notices: RestartNotices = props.stored
    ? getRestartNotices(props.stored, form.getValues())
    : { amount: false, cycleTurnedOn: false, cycleRescheduled: false }

  return (
    <div className='space-y-4'>
      <FormField
        control={form.control}
        name='amount_enabled'
        render={({ field }) => (
          <FormItem>
            <div className='flex items-center gap-2'>
              <FormControl>
                <Checkbox
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
              <FormLabel>{t('Amount reminder')}</FormLabel>
            </div>
            <FormMessage />
          </FormItem>
        )}
      />
      {amountEnabled && (
        <FormField
          control={form.control}
          name='amount_threshold'
          render={({ field }) => (
            <FormItem className='ps-6'>
              <FormLabel>{t('Total consumption exceeds (USD)')}</FormLabel>
              <FormControl>
                <Input {...field} inputMode='decimal' autoComplete='off' />
              </FormControl>
              {notices.amount && (
                <FormDescription>
                  {t('After saving, the amount total restarts from now.')}
                </FormDescription>
              )}
              <FormMessage />
            </FormItem>
          )}
        />
      )}

      <FormField
        control={form.control}
        name='cycle_enabled'
        render={({ field }) => (
          <FormItem>
            <div className='flex items-center gap-2'>
              <FormControl>
                <Checkbox
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
              <FormLabel>{t('Cycle reminder')}</FormLabel>
            </div>
            <FormMessage />
          </FormItem>
        )}
      />
      {cycleEnabled && (
        <div className='space-y-3 ps-6'>
          <FormField
            control={form.control}
            name='cycle_type'
            render={({ field }) => (
              <FormItem>
                <RadioGroup
                  value={field.value}
                  onValueChange={(value) => {
                    if (value !== 'week' && value !== 'month') return
                    // The days of one cycle type mean nothing in the other.
                    form.setValue('cycle_days', [], { shouldDirty: true })
                    field.onChange(value)
                  }}
                  aria-label={t('Cycle type')}
                  className='flex flex-wrap gap-x-5 gap-y-3'
                >
                  {[
                    { value: 'week', label: t('Weekly') },
                    { value: 'month', label: t('Monthly') },
                  ].map((option) => (
                    <div key={option.value} className='flex items-center gap-2'>
                      <RadioGroupItem
                        value={option.value}
                        id={`${id}-${option.value}`}
                      />
                      <Label htmlFor={`${id}-${option.value}`}>
                        {option.label}
                      </Label>
                    </div>
                  ))}
                </RadioGroup>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='cycle_days'
            render={({ field }) => (
              <FormItem>
                <ToggleGroup
                  multiple
                  value={field.value.map(String)}
                  onValueChange={(values) => field.onChange(values.map(Number))}
                  aria-label={t('Reminder days')}
                  variant='outline'
                  size='sm'
                  spacing={1}
                  className='w-full flex-wrap'
                >
                  {cycleType === 'week'
                    ? WEEKDAY_LABEL_KEYS.map((labelKey, index) => (
                        <ToggleGroupItem
                          key={labelKey}
                          value={String(index + 1)}
                          className={REMINDER_DAY_ITEM_CLASS}
                        >
                          {t(labelKey)}
                        </ToggleGroupItem>
                      ))
                    : MONTH_DAYS.map((day) => (
                        <ToggleGroupItem
                          key={day}
                          value={String(day)}
                          className={REMINDER_DAY_ITEM_CLASS}
                        >
                          {day}
                        </ToggleGroupItem>
                      ))}
                </ToggleGroup>
                {notices.cycleTurnedOn && (
                  <FormDescription>
                    {t(
                      'After saving, the cycle reminder counts from the latest reminder day.'
                    )}
                  </FormDescription>
                )}
                {notices.cycleRescheduled && (
                  <FormDescription>
                    {t(
                      'The next cycle notice starts right after the last one, with no day repeated or left out. If a new reminder day has already passed, it goes out soon after saving.'
                    )}
                  </FormDescription>
                )}
                <FormMessage />
              </FormItem>
            )}
          />
        </div>
      )}

      {amountEnabled && cycleEnabled && (
        <FormField
          control={form.control}
          name='combine_mode'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('When both are on')}</FormLabel>
              <RadioGroup
                value={field.value}
                onValueChange={(value) => {
                  if (value === 'concurrent' || value === 'exclusive') {
                    field.onChange(value)
                  }
                }}
                aria-label={t('When both are on')}
                className='flex flex-wrap gap-x-5 gap-y-3'
              >
                {COMBINE_MODES.map((mode) => (
                  <div key={mode} className='flex items-center gap-2'>
                    <RadioGroupItem value={mode} id={`${id}-${mode}`} />
                    <Label htmlFor={`${id}-${mode}`}>
                      {t(COMBINE_MODE_LABEL_KEYS[mode])}
                    </Label>
                  </div>
                ))}
              </RadioGroup>
              <FormDescription>
                {t(
                  'Concurrent: each reminder fires on its own. Exclusive: only one kind is sent between two cycle reminders.'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
      )}
    </div>
  )
}
