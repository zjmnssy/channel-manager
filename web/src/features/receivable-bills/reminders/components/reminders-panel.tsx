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

import type { ReceivableBillReminder } from '../types'
import { ReminderFormDialog } from './reminder-form-dialog'
import { RemindersTable } from './reminders-table'

/** The reminders list with the dialog that creates and edits them. */
export function RemindersPanel() {
  const [dialogOpen, setDialogOpen] = useState(false)
  const [editing, setEditing] = useState<ReceivableBillReminder | null>(null)

  const handleCreate = () => {
    setEditing(null)
    setDialogOpen(true)
  }

  const handleEdit = (reminder: ReceivableBillReminder) => {
    setEditing(reminder)
    setDialogOpen(true)
  }

  const handleDialogChange = (open: boolean) => {
    setDialogOpen(open)
    if (!open) setEditing(null)
  }

  return (
    <>
      <RemindersTable onCreate={handleCreate} onEdit={handleEdit} />
      <ReminderFormDialog
        open={dialogOpen}
        onOpenChange={handleDialogChange}
        reminder={editing}
      />
    </>
  )
}
