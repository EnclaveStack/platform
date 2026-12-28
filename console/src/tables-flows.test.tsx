import { screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { renderConsole, signIn } from './test-console';

// A PostgreSQL database's tables in the console (L2-019 CON-100) through real routes on the mock adapter.

beforeEach(() => localStorage.clear());

async function openTables(as?: 'viewer') {
  const it = renderConsole('/databases', { seed: 'demo', ...(as ? { as: { machineRole: null, projectRoles: { default: as } } } : {}) });
  await signIn(it.user);
  await it.user.click(await screen.findByRole('link', { name: 'orders' }));
  await it.user.click(await screen.findByRole('tab', { name: 'Tables' }));
  return it;
}

const firstRow = () => within(screen.getByRole('table', { name: /^Rows of/ })).getAllByRole('row')[1]!;

describe("a database's tables", () => {
  it('lists them, and pages, sorts and filters the rows of one', async () => {
    const { user } = await openTables();
    const tables = await screen.findByRole('table', { name: 'Tables' });
    expect(within(tables).getByRole('button', { name: 'billing.invoices' })).toBeInTheDocument();
    expect(within(tables).getByText('about 60')).toBeInTheDocument();
    await user.type(screen.getByRole('searchbox', { name: 'Search tables' }), 'cust');
    expect(screen.queryByRole('button', { name: 'billing.invoices' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'customers' }));
    expect(await screen.findByText('customer1@example.com')).toBeInTheDocument();
    expect(screen.getByText('Rows 1 – 50')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Next' }));
    expect(await screen.findByText('customer60@example.com')).toBeInTheDocument();
    expect(screen.getByText('Rows 51 – 60')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled();

    // Sorting goes back to the first page: up, then down.
    await user.click(screen.getByRole('button', { name: 'id' }));
    await waitFor(() => expect(firstRow()).toHaveTextContent('customer1@'));
    await user.click(screen.getByRole('button', { name: 'id' }));
    await waitFor(() => expect(firstRow()).toHaveTextContent('customer60@'));
    expect(screen.getByRole('columnheader', { name: /id/ })).toHaveAttribute('aria-sort', 'descending');

    const form = screen.getByRole('form', { name: 'Filter rows' });
    await user.selectOptions(within(form).getByLabelText('Column'), 'email');
    await user.selectOptions(within(form).getByLabelText('Comparison'), 'contains');
    await user.type(within(form).getByLabelText('Text'), 'MER12@');
    await user.click(within(form).getByRole('button', { name: 'Apply' }));
    await waitFor(() => expect(screen.getByText('Rows 1 – 1')).toBeInTheDocument());
    expect(firstRow()).toHaveTextContent('customer12@example.com');
    await user.click(within(form).getByRole('button', { name: 'Clear' }));
    await waitFor(() => expect(screen.getByText('Rows 1 – 50')).toBeInTheDocument());

    await user.click(screen.getByRole('button', { name: 'All tables' }));
    expect(await screen.findByRole('table', { name: 'Tables' })).toBeInTheDocument();
  });

  it('hides a column with secrets until someone asks, and hides it again', async () => {
    const { user } = await openTables();
    await user.click(await screen.findByRole('button', { name: 'customers' }));
    expect(await screen.findAllByText('••••')).toHaveLength(49); // one row has no password
    expect(screen.queryByText('hash-1')).not.toBeInTheDocument();
    expect(within(screen.getByLabelText('Column')).queryByRole('option', { name: 'password_hash' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Show password_hash' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Show password_hash?' });
    expect(dialog).toHaveTextContent('audit log');
    await user.click(within(dialog).getByRole('button', { name: 'Show column' }));
    expect(await screen.findByText('hash-1')).toBeInTheDocument();

    // Sorted by it and hidden again, the sort goes too: the page still loads.
    await user.click(screen.getByRole('button', { name: 'password_hash' }));
    await user.click(await screen.findByRole('button', { name: 'Hide password_hash' }));
    expect(await screen.findAllByText('••••')).toHaveLength(49);
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('says so when there are none, and when the database is off', async () => {
    const { user, api } = renderConsole('/databases');
    await signIn(user);
    await api.createProject('shop', '');
    const db = await api.createResource('database', 'fresh', { engine: 'postgres', version: '16' }, 'shop');
    await waitFor(async () => expect((await api.getResource(db.id)).status.phase).toBe('ready'), { timeout: 3000 });
    await user.click(await screen.findByRole('link', { name: 'fresh' }));
    await user.click(await screen.findByRole('tab', { name: 'Tables' }));
    expect(await screen.findByText('No tables yet')).toBeInTheDocument();
    await api.updateProject('shop', { state: 'stopped' });
    await user.click(screen.getByRole('link', { name: 'All databases' }));
    await user.click(await screen.findByRole('link', { name: 'fresh' }));
    await user.click(await screen.findByRole('tab', { name: 'Tables' }));
    expect(await screen.findByText(/This database is off/)).toBeInTheDocument();
    await expect(api.listTables(db.id)).rejects.toMatchObject({ code: 'ACTION_NOT_SUPPORTED' });
  }, 20_000);

  it('tells a viewer that only editors open tables, and the API agrees', async () => {
    const { api } = await openTables('viewer');
    expect(await screen.findByText("Only editors can open a database's tables.")).toBeInTheDocument();
    const db = (await api.listResources('database'))[0]!;
    await expect(api.readRows(db.id, { table: 'customers' })).rejects.toMatchObject({ code: 'FORBIDDEN' });
  });

  it('has no Tables tab for another engine', async () => {
    const { user, api } = renderConsole('/databases');
    await signIn(user);
    await api.createResource('database', 'legacy', { engine: 'mysql', version: '8.4' });
    await user.click(await screen.findByRole('link', { name: 'legacy' }, { timeout: 8000 }));
    expect(await screen.findByRole('tab', { name: 'Events' })).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: 'Tables' })).not.toBeInTheDocument();
  }, 15_000);
});
