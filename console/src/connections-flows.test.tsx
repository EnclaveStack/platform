import { screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it } from 'vitest';
import { helpFor } from './lib/details';
import { renderConsole, signIn } from './test-console';

// Outside providers, and what the sections say (L2-019 CON-101 – CON-103), on the mock adapter.

beforeEach(() => localStorage.clear());

describe('connections', () => {
  it('names the providers in use, what uses them and the secret with the keys, and follows the project', async () => {
    const { user, api, router } = renderConsole('/', { seed: 'demo' });
    await signIn(user);
    await api.createResource('secret', 'cf-token', { value: 'very-secret' });
    await api.createResource('zone', 'main-zone', { provider: 'cloudflare', zone: 'example.com', credentialsSecret: 'cf-token' });
    const card = await screen.findByRole('region', { name: 'Outside providers' });
    expect(await within(card).findByText('hooks.example.com')).toBeInTheDocument();
    await user.click(within(card).getByRole('link', { name: 'See connections' }));
    expect(router.state.location.pathname).toBe('/connections');
    const cloudflare = await screen.findByRole('table', { name: 'Cloudflare' });
    expect(within(cloudflare).getByText('example.com')).toBeInTheDocument();
    expect(within(cloudflare).getByText('cf-token')).toBeInTheDocument();
    expect(within(cloudflare).getByRole('link', { name: 'main-zone' })).toHaveAttribute('href', expect.stringMatching(/^\/zones\//));
    expect(document.body).not.toHaveTextContent('very-secret');
    expect(document.body).not.toHaveTextContent('hooks.example.com/enclave');

    await user.click(screen.getByRole('button', { name: /^Project:/ }));
    await user.click(await screen.findByRole('option', { name: 'shop' }));
    expect(await screen.findByText('Nothing outside is connected')).toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: 'Connect: DNS' }));
    expect(await screen.findByRole('dialog', { name: 'New zone' })).toBeInTheDocument();
  });

  it('offers a viewer no forms', async () => {
    const { user } = renderConsole('/connections', { seed: 'demo', as: { machineRole: null, projectRoles: { default: 'viewer' } } });
    await signIn(user);
    expect(await screen.findByRole('table', { name: 'hooks.example.com' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /^Connect:/ })).not.toBeInTheDocument();
  });
});

describe('sections', () => {
  it('say Running for services and Ready for settings (CON-102)', async () => {
    const { user } = renderConsole('/secrets', { seed: 'demo' });
    await signIn(user);
    const tiles = await screen.findByRole('group', { name: 'Secrets by state' });
    expect(within(tiles).getByRole('group', { name: 'Ready' })).toBeInTheDocument();
    expect(within(tiles).queryByRole('group', { name: 'Running' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: /^Databases/ }));
    expect(within(await screen.findByRole('group', { name: 'Databases by state' })).getByRole('group', { name: 'Running' })).toBeInTheDocument();
  });

  it('say when other projects have some, and show them (CON-103)', async () => {
    localStorage.setItem('enclave.project', 'shop');
    const { user } = renderConsole('/databases', { seed: 'demo' });
    await signIn(user);
    expect(await screen.findByText('No databases yet.')).toBeInTheDocument();
    expect(await screen.findByText('1 in another project.')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Show all projects' }));
    await waitFor(() => expect(screen.getByRole('link', { name: 'orders' })).toBeInTheDocument());
  });
});

describe('finding your way (CON-104 – CON-108)', () => {
  it('names the browser tab after the page, and skips to the content', async () => {
    const { user } = renderConsole('/databases', { seed: 'demo' });
    await signIn(user);
    await user.click(await screen.findByRole('link', { name: 'orders' }));
    await waitFor(() => expect(document.title).toBe('orders · EnclaveStack'));
    await user.click(screen.getByRole('button', { name: 'Skip to content' }));
    expect(screen.getByRole('main')).toHaveFocus();
    await user.click(screen.getByRole('link', { name: 'Overview' }));
    await waitFor(() => expect(document.title).toBe('Overview · EnclaveStack'));
  });

  it('says why a resource of a stopped project is off, and starts the project', async () => {
    const { user, api } = renderConsole('/apps', { seed: 'demo' });
    await signIn(user);
    const app = (await api.listResources('app', 'shop')).find((r) => r.name === 'storefront');
    if (!app) throw new Error('the demo has no app storefront in shop');
    await waitFor(async () => expect((await api.getResource(app.id)).status.phase).toBe('ready'), { timeout: 8000 });
    await api.updateProject('shop', { state: 'stopped' });
    await user.click(await screen.findByRole('link', { name: 'storefront' }));
    expect(await screen.findByText(/off because the project shop is stopped/)).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Progress' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Start shop' }));
    await waitFor(() => expect(screen.queryByText(/off because the project/)).not.toBeInTheDocument());
    expect((await api.listProjects()).find((p) => p.name === 'shop')?.state).toBe('running');
  }, 15_000);

  it('gives lists facts, and explains a label for the kind it is on', async () => {
    const { user, api } = renderConsole('/jobs', { seed: 'demo' });
    await signIn(user);
    await api.createResource('job', 'sweep', { image: 'alpine:3', schedule: '0 2 * * *' });
    expect(await screen.findByText('Every day at 02:00', undefined, { timeout: 7000 })).toBeInTheDocument();
    expect(helpFor('backup', 'Source')).toBe('What it copies.');
    expect(helpFor('app', 'Source')).toMatch(/Git repository/);
  });

  it('keeps the whole address through signing in, and names a resource\'s own project', async () => {
    const { user, api, router } = renderConsole('/databases?project=shop', { seed: 'demo' });
    await signIn(user);
    await screen.findByRole('heading', { name: 'Databases', level: 1 });
    expect(router.state.location.search).toBe('?project=shop');
    const orders = (await api.listResources('database')).find((r) => r.name === 'orders');
    await router.navigate(`/databases/${orders?.id ?? ''}?project=shop`);
    const crumbs = await screen.findByRole('navigation', { name: 'Breadcrumb' });
    expect(await within(crumbs).findByRole('link', { name: 'default' })).toHaveAttribute('href', '/databases?project=default');
  });

  it('sends "new stack" to the catalogue', async () => {
    const { user, router } = renderConsole('/stacks?new=1', { seed: 'demo' });
    await signIn(user);
    await waitFor(() => expect(router.state.location.pathname).toBe('/catalogue'));
  });
});
