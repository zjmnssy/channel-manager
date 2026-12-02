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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'

import { SettingsSection } from '../../components/settings-section'
import { WecomRobotFormDialog } from './components/wecom-robot-form-dialog'
import { WecomRobotTable } from './components/wecom-robot-table'
import { useWecomRobots } from './hooks/use-wecom-robots'
import type { WecomRobot } from './types'

export function WecomRobotsSection() {
  const { t } = useTranslation()
  const { data: robots = [], isLoading } = useWecomRobots()
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editingRobot, setEditingRobot] = useState<WecomRobot | null>(null)

  const handleCreate = () => {
    setEditingRobot(null)
    setDialogOpen(true)
  }

  const handleEdit = (robot: WecomRobot) => {
    setEditingRobot(robot)
    setDialogOpen(true)
  }

  const handleDialogChange = (open: boolean) => {
    setDialogOpen(open)
    if (!open) setEditingRobot(null)
  }

  if (isLoading) {
    return (
      <SettingsSection title={t('WeCom Group Robots')}>
        <div className='text-muted-foreground py-8 text-center text-sm'>
          {t('Loading...')}
        </div>
      </SettingsSection>
    )
  }

  return (
    <SettingsSection title={t('WeCom Group Robots')}>
      <Alert>
        <AlertDescription className='space-y-1 text-sm'>
          <p>
            {t(
              'In the WeCom group chat settings, add a "Message Push" robot (formerly "Group Robot") and copy its Webhook URL here.'
            )}
          </p>
          <p>
            {t(
              'Anyone who has the Webhook URL can post to the group. Keep it secret.'
            )}
          </p>
          <p>
            {t(
              'Bill reminders under Receivable Bills are sent to these robots. Other notifications are not sent here yet.'
            )}
          </p>
        </AlertDescription>
      </Alert>

      <WecomRobotTable
        robots={robots}
        onEdit={handleEdit}
        onCreate={handleCreate}
      />

      <WecomRobotFormDialog
        open={dialogOpen}
        onOpenChange={handleDialogChange}
        robot={editingRobot}
      />
    </SettingsSection>
  )
}
