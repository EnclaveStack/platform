import { screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import type { AppSpec } from './api/types';
import { renderConsole, signIn } from './test-console';

// L2-018 flows (CON-95 – CON-98) through real routes and components on the mock adapter.

beforeEach(() => localStorage.clear());

describe('isolation and data protection in the console', () => {
  it.each([
    ['app', '/apps', 'nginx:1.27-alpine'],
    ['function', '/functions', 'alpine:3.22'],
  ] as const)('limits the processors of an %s (CON-95)', async (kind, path, image) => {
    const { user, api } = renderConsole(path);
    await signIn(user);
    await user.click((await screen.findAllByRole('button', { name: `New ${kind}` }))[0]!);
    const panel = await screen.findByRole('dialog', { name: `New ${kind}` });
    await user.type(within(panel).getByLabelText('Name'), 'web');
    const field = within(panel).getByLabelText('Image');
    await user.clear(field);
    await user.type(field, image);
    await user.type(within(panel).getByLabelText('CPU limit'), '65');
    await user.click(within(panel).getByRole('checkbox', { name: /Docker's default permissions/ }));
    await user.click(within(panel).getByRole('button', { name: `Create ${kind}` }));
    expect(await within(panel).findByText('Use 0.1–64 processors, or leave it empty for no limit.')).toBeInTheDocument();
    await user.clear(within(panel).getByLabelText('CPU limit'));
    await user.type(within(panel).getByLabelText('CPU limit'), '0.5');
    await user.click(within(panel).getByRole('button', { name: `Create ${kind}` }));
    expect(await screen.findByRole('heading', { name: 'web' })).toBeInTheDocument();
    expect((await api.listResources(kind)).find((r) => r.name === 'web')?.spec as AppSpec).toMatchObject({ cpus: 0.5, dockerPermissions: true });
    expect(await screen.findByText('0.5 processors')).toBeInTheDocument();
    expect(screen.getByText("Docker's defaults")).toBeInTheDocument();

    // Emptying the field takes the limit away.
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    const edit = await screen.findByRole('dialog', { name: /Edit/ });
    expect(within(edit).getByLabelText('CPU limit')).toHaveValue('0.5');
    await user.clear(within(edit).getByLabelText('CPU limit'));
    await user.click(within(edit).getByRole('checkbox', { name: /Docker's default permissions/ }));
    await user.click(within(edit).getByRole('button', { name: /Save|Update/ }));
    await waitFor(async () => {
      const spec = (await api.listResources(kind)).find((r) => r.name === 'web')?.spec as AppSpec;
      expect(spec.cpus ?? 0).toBe(0);
      expect(spec.dockerPermissions ?? false).toBe(false);
    });
  });

  it('starts a database whose data is gone empty only when told to (CON-97)', async () => {
    const { user, api, router } = renderConsole('/databases');
    await signIn(user);
    const db = await api.createResource('database', 'lost-orders', { engine: 'postgres', version: '16' });
    await waitFor(async () => expect((await api.getResource(db.id)).status.phase).toBe('failed'));
    await router.navigate(`/databases/${db.id}`);
    expect(await screen.findByText(/It wasn't started empty/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Start empty' }));
    const dialog = await screen.findByRole('alertdialog', { name: 'Start lost-orders empty?' });
    expect(within(dialog).getByRole('button', { name: 'Start empty' })).toBeDisabled();
    await user.type(within(dialog).getByRole('textbox'), 'lost-orders');
    await user.click(within(dialog).getByRole('button', { name: 'Start empty' }));
    await waitFor(async () => expect((await api.getResource(db.id)).status.phase).toBe('ready'), { timeout: 5000 });
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Start empty' })).not.toBeInTheDocument());
  });

  it('warns when a machine promises more memory than it has (CON-96)', async () => {
    const { user, api } = renderConsole('/');
    await signIn(user);
    await screen.findByRole('group', { name: 'Headline numbers' });
    expect(screen.queryByText(/promises/)).not.toBeInTheDocument();
    await api.createResource('app', 'one', { image: 'nginx', memoryMiB: 16384 });
    await api.createResource('app', 'two', { image: 'nginx', memoryMiB: 16384 });
    await waitFor(() => expect(screen.getByText(/promises .* of memory and has 16/)).toBeInTheDocument(), { timeout: 15_000 });
  }, 20_000);

  it('says which network a project has, and keeps live data (CON-98)', async () => {
    const { user, api } = renderConsole('/settings/projects');
    await signIn(user);
    await api.createProject('shop', '');
    await user.click(await screen.findByRole('button', { name: 'New project' }));
    const panel = await screen.findByRole('dialog', { name: 'New project' });
    await user.type(within(panel).getByLabelText('Name'), 'blog');
    await user.click(within(panel).getByRole('button', { name: 'Create project' }));
    const row = async (name: string) => (await screen.findByText(name, { selector: 'td *' })).closest('tr')!;
    expect(within(await row('blog')).getByText('Its own')).toBeInTheDocument();
    expect(within(await row('default')).getByText('Shared')).toBeInTheDocument();

    const db = await api.createResource('database', 'orders', { engine: 'postgres', version: '16' }, 'shop');
    await api.updateProject('shop', { live: true });
    await expect(api.deleteResource(db.id)).rejects.toMatchObject({ code: 'PROJECT_LIVE' });
    await api.updateProject('shop', { live: false });
    await expect(api.deleteResource(db.id)).resolves.toBeTruthy();
  });
});
