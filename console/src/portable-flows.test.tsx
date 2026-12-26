import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { AppSpec, BackupSpec, BucketSpec, CacheSpec } from './api/types';
import { renderConsole, signIn } from './test-console';

// L2-017 flows (CON-89 – CON-91) through real routes and components on the mock adapter.

describe('portable environments in the console', () => {
  it('creates a durable cache and says what that means (CON-89)', async () => {
    const { user, api } = renderConsole('/caches');
    await signIn(user);
    await user.click((await screen.findAllByRole('button', { name: 'New cache' }))[0]!);
    const panel = await screen.findByRole('dialog', { name: 'New cache' });
    await user.type(within(panel).getByLabelText('Name'), 'events');
    await user.selectOptions(within(panel).getByLabelText('When memory is full'), 'durable');
    expect(within(panel).getByText(/writes fail with an OOM error/)).toBeInTheDocument();
    await user.click(within(panel).getByRole('button', { name: 'Create cache' }));
    expect(await screen.findByRole('heading', { name: 'events' })).toBeInTheDocument();
    expect((await api.listResources('cache')).find((r) => r.name === 'events')?.spec as CacheSpec).toMatchObject({ mode: 'durable' });
    expect(await screen.findByText(/Durable: writes are refused/)).toBeInTheDocument();
  });

  it('deploys a private image with a command before each deploy (CON-90, CON-91)', async () => {
    const { user, api } = renderConsole('/apps');
    await signIn(user);
    await api.createResource('secret', 'ghcr', { value: '{"username":"bot","password":"token"}' });
    await user.click((await screen.findAllByRole('button', { name: 'New app' }))[0]!);
    const panel = await screen.findByRole('dialog', { name: 'New app' });
    await user.type(within(panel).getByLabelText('Name'), 'api');
    const image = within(panel).getByLabelText('Image');
    await user.clear(image);
    await user.type(image, 'ghcr.io/acme/api:1');
    await within(panel).findByRole('option', { name: 'ghcr' });
    await user.selectOptions(within(panel).getByLabelText('Image credentials (private images)'), 'ghcr');
    await user.type(within(panel).getByLabelText('Run before each deploy'), 'node{enter}migrate.js');
    const timeout = within(panel).getByLabelText('Stop it after (s)');
    await user.clear(timeout);
    await user.type(timeout, '1801');
    await user.click(within(panel).getByRole('button', { name: 'Create app' }));
    expect(await within(panel).findByText('Use 1–1800 seconds.')).toBeInTheDocument();
    await user.clear(timeout);
    await user.type(timeout, '120');
    await user.click(within(panel).getByRole('button', { name: 'Create app' }));
    expect(await screen.findByRole('heading', { name: 'api' })).toBeInTheDocument();
    const app = (await api.listResources('app')).find((r) => r.name === 'api')!;
    expect(app.spec as AppSpec).toMatchObject({ imageCredentialsSecret: 'ghcr', beforeDeploy: { command: ['node', 'migrate.js'], timeoutSeconds: 120 } });
    expect(await screen.findByText(/node migrate\.js · at most 120 s/)).toBeInTheDocument();
  });

  it('backs up EnclaveStack itself and says how to bring it back (CON-92)', async () => {
    const { user, api } = renderConsole('/backups');
    await signIn(user);
    await api.createResource('secret', 'pass', { value: 'correct horse battery' });
    await api.createResource('bucket', 'vault', {});
    await user.click((await screen.findAllByRole('button', { name: 'New backup' }))[0]!);
    const panel = await screen.findByRole('dialog', { name: 'New backup' });
    await user.type(within(panel).getByLabelText('Name'), 'enclave');
    await user.selectOptions(within(panel).getByLabelText('Back up'), 'controlPlane');
    expect(within(panel).queryByLabelText('Database')).not.toBeInTheDocument();
    await within(panel).findByRole('option', { name: 'vault' });
    await user.selectOptions(within(panel).getByLabelText('Bucket'), 'vault');
    await user.click(within(panel).getByRole('button', { name: 'Create backup' }));
    expect(await within(panel).findByText(/always encrypted/)).toBeInTheDocument();
    await user.selectOptions(within(panel).getByLabelText('Passphrase secret'), 'pass');
    await user.click(within(panel).getByRole('button', { name: 'Create backup' }));
    expect(await screen.findByRole('heading', { name: 'enclave' })).toBeInTheDocument();
    const made = (await api.listResources('backup')).find((r) => r.name === 'enclave')!;
    expect(made.spec as BackupSpec).toMatchObject({ source: { controlPlane: true }, encryptionSecret: 'pass' });
    expect(await screen.findByText('This control plane (every setting and secret)')).toBeInTheDocument();
  });

  it('uses a bucket outside, and gives an app its keys (CON-93)', async () => {
    const { user, api } = renderConsole('/buckets');
    await signIn(user);
    await api.createResource('secret', 'aws', { value: '{"accessKey":"AKIA","secretKey":"k"}' });
    await user.click((await screen.findAllByRole('button', { name: 'New bucket' }))[0]!);
    const panel = await screen.findByRole('dialog', { name: 'New bucket' });
    await user.type(within(panel).getByLabelText('Name'), 'photos');
    await user.selectOptions(within(panel).getByLabelText('Where it lives'), 'outside');
    await user.type(within(panel).getByLabelText('Endpoint'), 'https://s3.ap-south-1.amazonaws.com');
    await user.type(within(panel).getByLabelText('Bucket there'), 'acme-photos');
    await within(panel).findByRole('option', { name: 'aws' });
    await user.selectOptions(within(panel).getByLabelText('Credentials secret'), 'aws');
    await user.click(within(panel).getByRole('button', { name: 'Create bucket' }));
    expect(await screen.findByRole('heading', { name: 'photos' })).toBeInTheDocument();
    const made = (await api.listResources('bucket')).find((r) => r.name === 'photos')!;
    expect((made.spec as BucketSpec).external).toEqual({ endpoint: 'https://s3.ap-south-1.amazonaws.com', bucket: 'acme-photos', credentialsSecret: 'aws' });
    expect(await screen.findByText('Outside EnclaveStack')).toBeInTheDocument();
    expect(screen.queryByText('Versioning')).not.toBeInTheDocument();
  });

  it('restores a volume backup into a volume', async () => {
    const { user, api } = renderConsole('/backups');
    await signIn(user);
    await api.createResource('volume', 'uploads', { type: 'filesystem' });
    await api.createResource('bucket', 'vault', {});
    const b = await api.createResource('backup', 'uploads-nightly', { source: { volume: 'uploads' }, destination: { bucket: 'vault' } } as BackupSpec);
    await waitFor(async () => expect((await api.getResource(b.id)).status.phase).toBe('ready'));
    await api.runNow(b.id);
    await user.click(await screen.findByRole('link', { name: /uploads-nightly/ }));
    await user.click(await screen.findByRole('tab', { name: 'Runs' }));
    await user.click(await screen.findByRole('button', { name: /Restore run/ }, { timeout: 5000 }));
    const drawer = await screen.findByRole('dialog', { name: 'Restore backup' });
    expect(within(drawer).getByLabelText('New volume name')).toHaveValue('uploads-restored');
  });

  it('pauses, stops and starts a project, and marks the live one (CON-94)', async () => {
    const { user, api } = renderConsole('/settings/projects');
    await signIn(user);
    await api.createProject('shop', 'The shop');
    const db = await api.createResource('database', 'main', { engine: 'postgres', version: '17' } as never, 'shop');
    const app = await api.createResource('app', 'api', { image: 'nginx', port: 80 }, 'shop');
    const phases = async () => [(await api.getResource(db.id)).status.phase, (await api.getResource(app.id)).status.phase];
    await waitFor(async () => expect(await phases()).toEqual(['ready', 'ready']), { timeout: 5000 });
    const row = async () => (await screen.findByText('shop', { selector: 'td *' })).closest('tr')!;

    await user.click(await screen.findByRole('button', { name: 'Pause shop' }));
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Pause shop?' })).getByRole('button', { name: 'Pause project' }));
    await waitFor(async () => expect(within(await row()).getByText('Paused')).toBeInTheDocument(), { timeout: 5000 });
    expect(await phases()).toEqual(['ready', 'stopped']);

    await user.click(within(await row()).getByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'Edit shop' });
    await user.click(within(drawer).getByRole('checkbox', { name: /^Live/ }));
    await user.click(within(drawer).getByRole('button', { name: 'Save' }));
    await waitFor(async () => expect(within(await row()).getByText('Live')).toBeInTheDocument());

    await user.click(screen.getByRole('button', { name: 'Stop shop' }));
    const ask = await screen.findByRole('alertdialog', { name: 'Stop shop?' });
    expect(within(ask).getByText(/This is the live project/)).toBeInTheDocument();
    await user.click(within(ask).getByRole('button', { name: 'Stop project' }));
    await waitFor(async () => expect(within(await row()).getByText('Stopped')).toBeInTheDocument(), { timeout: 5000 });
    expect(await phases()).toEqual(['stopped', 'stopped']);

    await user.click(screen.getByRole('button', { name: 'Start shop' }));
    await waitFor(async () => expect(within(await row()).getByText('Running')).toBeInTheDocument(), { timeout: 5000 });
    expect(await phases()).toEqual(['ready', 'ready']);
  });

  it('says where copied data came from and can undo the copy, but only while the project is paused (CON-94)', async () => {
    const { user, api } = renderConsole('/databases');
    await signIn(user);
    const db = await api.createResource('database', 'copied-main', { engine: 'postgres', version: '17' } as never);
    await waitFor(async () => expect((await api.getResource(db.id)).status.phase).toBe('ready'), { timeout: 5000 });
    await user.click((await screen.findAllByRole('link', { name: 'copied-main' }))[0]!);
    expect(await screen.findByText('Data copied from')).toBeInTheDocument();
    expect(screen.queryByText('pendingCopy')).not.toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: 'Undo the copy' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Undo the copy' }));
    expect(await screen.findByText(/Pause the project default first/)).toBeInTheDocument();
    await api.updateProject('default', { state: 'paused' });
    await user.click(await screen.findByRole('button', { name: 'Undo the copy' }));
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Undo the copy' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Undo the copy' })).not.toBeInTheDocument(), { timeout: 5000 });
    expect((await api.getResource(db.id)).outputs.previousDataFrom).toBeUndefined();
  });
});
