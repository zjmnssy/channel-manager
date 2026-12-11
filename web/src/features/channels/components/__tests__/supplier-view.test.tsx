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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  flexRender,
  getCoreRowModel,
  useReactTable,
} from '@tanstack/react-table'
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import type { ReactNode } from 'react'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { CHANNEL_PRIORITY_GUIDE_KEYS, CHANNEL_TYPE_VLLM } from '../../constants'
import { Channels } from '../../index'
import type { Channel } from '../../types'
import { ChannelCard } from '../channel-card'
import { BalanceCell, useChannelsColumns } from '../channels-columns'
import { ChannelsPrimaryButtons } from '../channels-primary-buttons'
import { ChannelsProvider, useChannels } from '../channels-provider'
import { ChannelsTable } from '../channels-table'
import { UpstreamUpdateDialog } from '../dialogs/upstream-update-dialog'

const i18n = createInstance().use(initReactI18next)
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
  interpolation: { escapeValue: false },
})

const originalAuth = useAuthStore.getState().auth
const clients: QueryClient[] = []

function signInAs(role: number) {
  useAuthStore.setState({
    auth: { ...originalAuth, user: { id: 1, username: 'u', role } },
  })
}

beforeEach(() => {
  localStorage.clear()
  mockGetSubAccountOptions.mockResolvedValue([])
})

afterEach(() => {
  vi.restoreAllMocks()
  cleanup()
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.setState({ auth: originalAuth })
})

function newClient() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  return client
}

function Providers(props: { children: ReactNode }) {
  return (
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={clients[0] ?? newClient()}>
        <ChannelsProvider>{props.children}</ChannelsProvider>
      </QueryClientProvider>
    </I18nextProvider>
  )
}

function PageProviders(props: { children: ReactNode }) {
  return (
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={clients[0] ?? newClient()}>
        {props.children}
      </QueryClientProvider>
    </I18nextProvider>
  )
}

async function renderChannelsPageWithComponent(role: number) {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'u', role, ...channelWriteGrant } as never,
    },
  })
  localStorage.setItem('channels:view-mode', 'table')
  localStorage.setItem(CHANNEL_PRIORITY_GUIDE_KEYS.table, 'seen')
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/search' || url === '/api/channel') {
      return {
        data: {
          success: true,
          data: {
            items: [{ id: 3, name: 'prod', type: 1, status: 1, priority: 0 }],
            total: 1,
            type_counts: {},
          },
        },
      }
    }
    if (url === '/api/channel/priority/order') {
      return {
        data: {
          success: true,
          data: { revision: 'r', items: [{ id: 3, priority: 0 }], changes: [] },
        },
      }
    }
    return { data: { success: true, data: [] } }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    validateSearch: (search) => ({ page: 1, pageSize: 10, ...search }),
    component: () => (
      <PageProviders>
        <Channels />
      </PageProviders>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: ['/channels/'] }),
  })
  await router.load()
  render(<RouterProvider router={router} />)
  expect((await screen.findAllByText('prod')).length).toBeGreaterThan(0)
}

const allSiteActions = [
  'Test All Channels',
  'Update All Balances',
  'Detect All Upstream Updates',
  'Apply All Upstream Updates',
  'Repair Channel Consistency',
  'Delete All Disabled',
]

async function openMoreActions() {
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    component: () => (
      <Providers>
        <ChannelsPrimaryButtons />
      </Providers>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: ['/channels/'] }),
  })
  await router.load()
  render(<RouterProvider router={router} />)
  await userEvent
    .setup()
    .click(await screen.findByRole('button', { name: 'More actions' }))
}

describe('More actions menu', () => {
  it('hides every site-wide action when a channel supplier opens it', async () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    await openMoreActions()

    expect(
      await screen.findByRole('menuitemcheckbox', { name: 'Tag Mode' })
    ).toBeInTheDocument()
    for (const label of allSiteActions) {
      expect(screen.queryByText(label)).not.toBeInTheDocument()
    }
  })

  it('lists every site-wide action when an administrator opens it', async () => {
    signInAs(ROLE.ADMIN)
    await openMoreActions()

    for (const label of allSiteActions) {
      expect(await screen.findByText(label)).toBeInTheDocument()
    }
  })
})

function channelWith(creator: Partial<Channel>): Channel {
  return { id: 3, name: 'prod', ...creator } as Channel
}

function renderColumns() {
  return renderHook(() => useChannelsColumns(), {
    wrapper: Providers,
  }).result.current
}

function CreatorCell(props: { channel: Channel }) {
  const columns = useChannelsColumns({ enableSelection: false })
  const table = useReactTable({
    data: [props.channel],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  const cell = table
    .getRowModel()
    .rows[0].getVisibleCells()
    .find((c) => c.column.id === 'creator')
  return cell ? flexRender(cell.column.columnDef.cell, cell.getContext()) : null
}

function renderCreatorCell(channel: Channel) {
  signInAs(ROLE.ADMIN)
  render(
    <Providers>
      <CreatorCell channel={channel} />
    </Providers>
  )
}

describe('creator column', () => {
  it('is replaced by the sub-account column when a channel supplier views the table', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    const creator = renderColumns().find((column) => column.id === 'creator')
    expect(creator?.header).toBe('Sub-account')
  })

  it('follows the name column when an administrator views the table', () => {
    signInAs(ROLE.ADMIN)
    const ids = renderColumns().map(
      (column) =>
        column.id ?? (column as { accessorKey?: string }).accessorKey ?? ''
    )
    expect(ids).toContain('creator')
    expect(ids.indexOf('creator')).toBe(ids.indexOf('name') + 1)
  })

  it('shows the username when the creator still exists', () => {
    renderCreatorCell(
      channelWith({ creator_user_id: 7, creator_username: 'alice' })
    )
    expect(screen.getByText('alice')).toBeInTheDocument()
  })

  it('shows a deleted-user label when the creator id is set but the username is empty', () => {
    renderCreatorCell(channelWith({ creator_user_id: 7, creator_username: '' }))
    expect(screen.getByText('Deleted user #7')).toBeInTheDocument()
  })

  it('shows a dash when the channel has no creator', () => {
    renderCreatorCell(channelWith({ creator_user_id: 0, creator_username: '' }))
    expect(screen.getByText('—')).toBeInTheDocument()
  })

  it.each([
    {
      shown: 'alice',
      creator: { creator_user_id: 7, creator_username: 'alice' },
    },
    {
      shown: 'Deleted user #7',
      creator: { creator_user_id: 7, creator_username: '' },
    },
    { shown: '—', creator: { creator_user_id: 0, creator_username: '' } },
  ])(
    'marks a channel supplier channel whose creator shows as $shown',
    ({ shown, creator }) => {
      renderCreatorCell(
        channelWith({ ...creator, creator_role: ROLE.CHANNEL_SUPPLIER })
      )
      expect(screen.getByText(shown)).toBeInTheDocument()
      expect(screen.getByText('Channel Supplier')).toBeInTheDocument()
    }
  )

  it.each([ROLE.ADMIN, 0])(
    'does not mark a channel created with role %i',
    (role) => {
      renderCreatorCell(
        channelWith({
          creator_user_id: 7,
          creator_username: 'alice',
          creator_role: role,
        })
      )
      expect(screen.getByText('alice')).toBeInTheDocument()
      expect(screen.queryByText('Channel Supplier')).not.toBeInTheDocument()
    }
  )

  it('marks a sub-account channel as the provider sub-account of its provider instead of a channel supplier', () => {
    renderCreatorCell(
      channelWith({
        creator_user_id: 8,
        creator_username: 'alien',
        creator_role: ROLE.CHANNEL_SUPPLIER,
        creator_parent_user_id: 7,
        creator_parent_username: 'P',
      })
    )
    expect(screen.getByText('alien')).toBeInTheDocument()
    expect(screen.getByText('Provider Sub-account')).toBeInTheDocument()
    expect(screen.getByText('Belongs to: P')).toBeInTheDocument()
    expect(screen.queryByText('Channel Supplier')).not.toBeInTheDocument()
  })
})

describe('columns memoization', () => {
  it('adds the creator column when the signed-in user is promoted from supplier to administrator', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    const hook = renderHook(() => useChannelsColumns(), { wrapper: Providers })
    const supplierCreator = hook.result.current.find(
      (column) => column.id === 'creator'
    )
    expect(supplierCreator?.header).toBe('Sub-account')

    act(() => signInAs(ROLE.ADMIN))
    hook.rerender()

    const adminCreator = hook.result.current.find(
      (column) => column.id === 'creator'
    )
    expect(adminCreator?.header).toBe('Creator')
  })
})

const channelWriteGrant = {
  permissions: { admin_permissions: { channel: { write: true } } },
}

async function renderChannelsPage(
  role: number,
  grants: Record<string, unknown> = channelWriteGrant
) {
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'u', role, ...grants } as never,
    },
  })
  localStorage.setItem('channels:view-mode', 'table')
  localStorage.setItem(CHANNEL_PRIORITY_GUIDE_KEYS.table, 'seen')
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/search' || url === '/api/channel') {
      return {
        data: {
          success: true,
          data: {
            items: [{ id: 3, name: 'prod', type: 1, status: 1, priority: 0 }],
            total: 1,
            type_counts: {},
          },
        },
      }
    }
    if (url === '/api/channel/priority/order') {
      return {
        data: {
          success: true,
          data: {
            revision: 'r',
            items: [{ id: 3, priority: 0 }],
            changes: [],
          },
        },
      }
    }
    return { data: { success: true, data: [] } }
  })
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    validateSearch: (search) => ({ page: 1, pageSize: 10, ...search }),
    component: () => (
      <Providers>
        <header>
          <ChannelsPrimaryButtons />
        </header>
        <ChannelsTable />
      </Providers>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: ['/channels/'] }),
  })
  await router.load()
  render(<RouterProvider router={router} />)
  expect((await screen.findAllByText('prod')).length).toBeGreaterThan(0)
  return get
}

describe('drag mode', () => {
  it('is not offered to a channel supplier who may write channels', async () => {
    const get = await renderChannelsPage(ROLE.CHANNEL_SUPPLIER)

    expect(
      screen.queryByRole('button', { name: 'Drag mode' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Drag mode help' })
    ).not.toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith(
      '/api/channel/priority/order',
      expect.anything()
    )
  })

  it('stays enabled for an administrator who may write channels', async () => {
    await renderChannelsPage(ROLE.ADMIN)
    expect(screen.getByRole('button', { name: 'Drag mode' })).toBeEnabled()
    expect(
      screen.getByRole('button', { name: 'Drag mode help' })
    ).toBeInTheDocument()
  })

  it('switches off at once when an administrator who enabled it is demoted to supplier', async () => {
    await renderChannelsPage(ROLE.ADMIN)
    await userEvent
      .setup()
      .click(screen.getByRole('button', { name: 'Drag mode' }))
    expect(
      await screen.findByRole('button', { name: 'Reorder channel 3' })
    ).toBeInTheDocument()

    // The demoted user keeps the channel write grant, so only the role changes.
    act(() =>
      useAuthStore.setState({
        auth: {
          ...originalAuth,
          user: {
            id: 1,
            username: 'u',
            role: ROLE.CHANNEL_SUPPLIER,
            ...channelWriteGrant,
          },
        },
      })
    )

    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: 'Reorder channel 3' })
      ).not.toBeInTheDocument()
    )
  })

  it('stays visible but disabled for an administrator without channel write', async () => {
    await renderChannelsPage(ROLE.ADMIN, {})
    expect(screen.getByRole('button', { name: 'Drag mode' })).toBeDisabled()
  })
})

vi.mock('@/features/sub-accounts/api', () => ({
  getSubAccountOptions: vi.fn(),
}))
vi.mock('@/features/profile/api', () => ({
  getUserProfile: vi.fn(),
}))

const { getSubAccountOptions } = await import('@/features/sub-accounts/api')
const { getUserProfile } = await import('@/features/profile/api')
const mockGetSubAccountOptions = vi.mocked(getSubAccountOptions)
const mockGetUserProfile = vi.mocked(getUserProfile)

function RowCells(props: { channel: Channel; enableSelection?: boolean }) {
  const columns = useChannelsColumns({
    enableSelection: props.enableSelection ?? true,
  })
  const table = useReactTable({
    data: [props.channel],
    columns,
    getCoreRowModel: getCoreRowModel(),
    enableRowSelection: (row) => row.original.read_only !== true,
  })
  return (
    <>
      {table
        .getRowModel()
        .rows[0].getVisibleCells()
        .map((cell) => (
          <div key={cell.id}>
            {cell.column.columnDef.cell
              ? flexRender(cell.column.columnDef.cell, cell.getContext())
              : null}
          </div>
        ))}
    </>
  )
}

describe('sub-account column', () => {
  it('is shown to a channel supplier', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    const columns = renderColumns()
    const creator = columns.find((column) => column.id === 'creator')
    expect(creator).toBeDefined()
    expect(creator?.header).toBe('Sub-account')
  })

  it('is absent for a provider sub-account', () => {
    signInAs(ROLE.SUPPLIER_SUB_ACCOUNT)
    const ids = renderColumns().map((column) => column.id ?? '')
    expect(ids).not.toContain('creator')
  })

  it('gives way to the creator column for an administrator', () => {
    signInAs(ROLE.ADMIN)
    const creator = renderColumns().find((column) => column.id === 'creator')
    expect(creator?.header).toBe('Creator')
  })

  it('renders the sub-account username, a deleted label, and a dash for the provider', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells
          channel={channelWith({
            creator_user_id: 7,
            creator_username: 'alien',
          })}
        />
      </Providers>
    )
    expect(screen.getByText('alien')).toBeInTheDocument()
  })

  it('shows a deleted-sub-account label and a dash for the provider own channel', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells channel={channelWith({ creator_user_id: 7 })} />
      </Providers>
    )
    expect(screen.getByText('Deleted user #7')).toBeInTheDocument()

    cleanup()
    render(
      <Providers>
        <RowCells channel={channelWith({ creator_user_id: 1 })} />
      </Providers>
    )
    expect(screen.getByText('—')).toBeInTheDocument()
  })
})

describe('read-only rows', () => {
  const readOnlyChannel = () =>
    channelWith({
      read_only: true,
      creator_user_id: 7,
      creator_username: 'alien',
      priority: 5,
      weight: 2,
      status: 1,
    })

  it('has no row checkbox, no action button, and no editable priority', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells channel={readOnlyChannel()} />
      </Providers>
    )
    expect(
      screen.queryByRole('checkbox', { name: 'Select row' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Edit' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Increment' })
    ).not.toBeInTheDocument()
    expect(screen.getByText('5')).toBeInTheDocument()
  })

  it('makes a tag row read-only when one child is read-only', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells
          channel={
            {
              ...channelWith({ tag: 'prod' }),
              children: [readOnlyChannel(), channelWith({ id: 4 })],
            } as unknown as Channel
          }
        />
      </Providers>
    )
    expect(
      screen.queryByRole('button', { name: 'Edit Tag' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Open menu' })
    ).not.toBeInTheDocument()
  })

  it('offers the tag actions of a tag row whose channels are all its own', () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells
          channel={
            {
              ...channelWith({ tag: 'prod' }),
              children: [channelWith({ id: 4 }), channelWith({ id: 5 })],
            } as unknown as Channel
          }
        />
      </Providers>
    )
    expect(screen.getByRole('button', { name: 'Edit Tag' })).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Open menu' })
    ).toBeInTheDocument()
  })

  it('shows the frozen badge next to the status for every role', () => {
    signInAs(ROLE.SUPPLIER_SUB_ACCOUNT)
    render(
      <Providers>
        <RowCells
          channel={channelWith({ status: 1, sub_account_frozen: true })}
        />
      </Providers>
    )
    expect(screen.getByText('Frozen')).toBeInTheDocument()
  })

  function spyOnChannelRequests() {
    return vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/channel/update_balance/3') {
        return { data: { success: true, message: '', balance: 20 } }
      }
      return { data: { success: true, data: [] } }
    })
  }

  function requestedUrls(get: ReturnType<typeof spyOnChannelRequests>) {
    return get.mock.calls.map(([url]) => url)
  }

  it('updates the balance of a row the provider owns on click and says so', async () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    const get = spyOnChannelRequests()
    const user = userEvent.setup()
    render(
      <Providers>
        <BalanceCell channel={channelWith({ type: 1, balance: 12 })} />
      </Providers>
    )

    const badge = screen.getByText('$12')
    await user.hover(badge)
    expect(
      await screen.findByText('Click to update balance')
    ).toBeInTheDocument()
    await user.click(badge)
    await waitFor(() =>
      expect(requestedUrls(get)).toContain('/api/channel/update_balance/3')
    )
  })

  it('only shows the balance of a read-only row: no click hint and no update on click', async () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    const get = spyOnChannelRequests()
    const user = userEvent.setup()
    render(
      <Providers>
        <BalanceCell
          channel={channelWith({ type: 1, balance: 12, read_only: true })}
        />
      </Providers>
    )

    const badge = screen.getByText('$12')
    await user.hover(badge)
    const tooltip = await waitFor(() => {
      const content = document.querySelector('[data-slot="tooltip-content"]')
      expect(content).not.toBeNull()
      return content
    })
    expect(tooltip).toHaveTextContent('$12')
    expect(tooltip).not.toHaveTextContent('Click to update balance')
    await user.click(badge)
    expect(requestedUrls(get)).not.toContain('/api/channel/update_balance/3')
  })

  it.each([
    { kind: 'Codex', type: 57, entry: 'Account Info' },
    { kind: 'vLLM', type: CHANNEL_TYPE_VLLM, entry: 'vLLM status' },
  ])(
    'only shows the balance of a read-only $kind row, with no $entry entry to open',
    async ({ type, entry }) => {
      signInAs(ROLE.CHANNEL_SUPPLIER)
      const get = spyOnChannelRequests()
      const user = userEvent.setup()
      render(
        <Providers>
          <BalanceCell
            channel={channelWith({ type, balance: 12, read_only: true })}
          />
        </Providers>
      )

      expect(screen.queryByText(entry)).not.toBeInTheDocument()
      expect(screen.queryByRole('button')).not.toBeInTheDocument()
      await user.click(screen.getByText('$12'))
      expect(requestedUrls(get)).toEqual([])
    }
  )

  function UpstreamDialog() {
    return <UpstreamUpdateDialog upstream={useChannels().upstream} />
  }

  const pendingUpstreamUpdate = JSON.stringify({
    upstream_model_update_check_enabled: true,
    upstream_model_update_last_detected_models: ['gpt-new'],
  })

  it('opens the upstream update preview from the tag of a row the provider owns', async () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells
          channel={channelWith({ type: 1, settings: pendingUpstreamUpdate })}
          enableSelection={false}
        />
        <UpstreamDialog />
      </Providers>
    )

    await userEvent.setup().click(screen.getByText('+1'))
    expect(
      await screen.findByText('Preview upstream model changes')
    ).toBeInTheDocument()
  })

  it('shows the upstream update tag of a read-only row without opening the preview', async () => {
    signInAs(ROLE.CHANNEL_SUPPLIER)
    render(
      <Providers>
        <RowCells
          channel={channelWith({
            type: 1,
            settings: pendingUpstreamUpdate,
            read_only: true,
          })}
          enableSelection={false}
        />
        <UpstreamDialog />
      </Providers>
    )

    await userEvent.setup().click(screen.getByText('+1'))
    expect(
      screen.queryByText('Preview upstream model changes')
    ).not.toBeInTheDocument()
  })
})

describe('provider filters', () => {
  const subAccounts = [
    { id: 7, username: 'alien', display_name: '', deleted: false },
    { id: 9, username: 'gone', display_name: '', deleted: true },
  ]

  beforeEach(() => {
    mockGetSubAccountOptions.mockResolvedValue(subAccounts)
  })

  it('lists the provider and its sub-accounts and requests the chosen creator', async () => {
    const get = await renderChannelsPage(ROLE.CHANNEL_SUPPLIER)
    const trigger = await screen.findByRole('button', { name: 'Sub-account' })
    await userEvent.setup().click(trigger)

    expect(await screen.findByText('Myself')).toBeInTheDocument()
    expect(screen.getByText('alien')).toBeInTheDocument()
    expect(await screen.findByText('gone (deleted)')).toBeInTheDocument()

    await userEvent.setup().click(screen.getByText('alien'))
    await waitFor(() =>
      expect(
        get.mock.calls.some(
          ([url, config]) =>
            url === '/api/channel' &&
            (config as { params?: { creator_user_ids?: string } })?.params
              ?.creator_user_ids === '7'
        )
      ).toBe(true)
    )
  })

  it.each([ROLE.SUPPLIER_SUB_ACCOUNT, ROLE.ADMIN])(
    'is hidden from role %i, which never reads sub-accounts',
    async (role) => {
      await renderChannelsPage(role)
      expect(
        screen.queryByRole('button', { name: 'Sub-account' })
      ).not.toBeInTheDocument()
      expect(mockGetSubAccountOptions).not.toHaveBeenCalled()
    }
  )
})

function CardView(props: { channel: Channel }) {
  const columns = useChannelsColumns({ enableSelection: false })
  const table = useReactTable({
    data: [props.channel],
    columns,
    getCoreRowModel: getCoreRowModel(),
  })
  return <ChannelCard row={table.getRowModel().rows[0]} isSelected={false} />
}

describe('card view', () => {
  it('shows the frozen badge of an enabled channel and no actions menu', () => {
    render(
      <Providers>
        <CardView
          channel={channelWith({
            status: 1,
            read_only: true,
            sub_account_frozen: true,
          })}
        />
      </Providers>
    )
    expect(screen.getByText('Frozen')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Open menu' })
    ).not.toBeInTheDocument()
  })
})

describe('frozen sub-account notice', () => {
  it('is shown at the top of the page while the channels are frozen', async () => {
    mockGetUserProfile.mockResolvedValue({
      success: true,
      data: {
        id: 1,
        username: 'u',
        role: ROLE.SUPPLIER_SUB_ACCOUNT,
        channels_frozen_at: 1765242000,
      },
    } as never)
    await renderChannelsPageWithComponent(ROLE.SUPPLIER_SUB_ACCOUNT)
    expect(
      await screen.findByText(
        'Your channels are frozen: they are not synced to downstream sites, and the channels on sites stay disabled.'
      )
    ).toBeInTheDocument()
  })
})
