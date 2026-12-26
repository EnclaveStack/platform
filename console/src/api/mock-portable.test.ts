import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createMockApi, DEMO_ADMIN } from './mock';
import type { ApiError, AppSpec, BackupSpec, CacheSpec, CDNSpec } from './types';

// The mock holds L2-017 to the server's contract (L3-002 §19).

beforeEach(() => vi.useFakeTimers());
afterEach(() => vi.useRealTimers());

const fails = async (p: Promise<unknown>) => p.then(() => null, (e: unknown) => e as ApiError);

async function signedIn() {
  const api = createMockApi({ latencyMs: 0, stepMs: 50, storage: null });
  await api.signIn(DEMO_ADMIN.email, DEMO_ADMIN.password);
  return api;
}

describe('mock api, portable environments', () => {
  it('fills in the defaults the server does', async () => {
    const api = await signedIn();
    const cache = await api.createResource('cache', 'pages', { engine: 'redis', version: '7' } as CacheSpec);
    expect((cache.spec as CacheSpec).mode).toBe('cache');
    const app = await api.createResource('app', 'one', { image: 'a', beforeDeploy: { command: ['migrate'] } } as AppSpec);
    expect((app.spec as AppSpec).beforeDeploy).toEqual({ command: ['migrate'], timeoutSeconds: 600 });
  });

  it('refuses missing credentials and keeps a secret that is in use', async () => {
    const api = await signedIn();
    const missing = await fails(api.createResource('app', 'two', { image: 'a', imageCredentialsSecret: 'nope' } as AppSpec));
    expect(missing?.details?.[0]).toMatchObject({ field: 'spec.imageCredentialsSecret', code: 'NOT_FOUND' });
    const secret = await api.createResource('secret', 'registry', { value: '{"username":"bot","password":"t"}' });
    await api.createResource('app', 'two', { image: 'a', imageCredentialsSecret: 'registry' } as AppSpec);
    expect((await fails(api.deleteResource(secret.id)))?.code).toBe('RESOURCE_IN_USE');
  });

  it('leaves the command and the credentials out of previews (BFD-06)', async () => {
    const api = await signedIn();
    const app = await api.createResource('app', 'web', { source: { git: 'https://github.com/acme/web.git', ref: 'main' },
      previews: { enabled: true }, beforeDeploy: { command: ['migrate'] } } as AppSpec);
    await vi.advanceTimersByTimeAsync(2000);
    const preview = await api.createPreview(app.id, 'feature/x');
    expect(preview.spec as AppSpec).not.toHaveProperty('beforeDeploy');
  });
});

describe('mock api, control-plane backups and outside buckets', () => {
  const external = { endpoint: 'https://s3.ap-south-1.amazonaws.com', bucket: 'acme-media', credentialsSecret: 'aws' };

  it('backs the control plane up encrypted, and restores it only on a new machine (CPB)', async () => {
    const api = await signedIn();
    await api.createResource('secret', 'pass', { value: 'correct horse battery' });
    await api.createResource('bucket', 'vault', {});
    const spec: BackupSpec = { source: { controlPlane: true }, destination: { bucket: 'vault' }, encryptionSecret: 'pass' };
    expect((await fails(api.createResource('backup', 'own', { ...spec, encryptionSecret: 'nope' })))?.details?.[0]).toMatchObject({ field: 'spec.encryptionSecret', code: 'NOT_FOUND' });
    const own = await api.createResource('backup', 'own', spec);
    await vi.advanceTimersByTimeAsync(2000);
    const run = await api.runNow(own.id);
    await vi.advanceTimersByTimeAsync(2000);
    const done = await api.getRun(own.id, run.id);
    expect(done.message).toMatch(/^Backed up the control plane .* encrypted\.$/);
    expect(done.artifact?.key).toMatch(/^enclave-backups\/control-plane\/.*\.tar\.gz\.age$/);
    expect((await fails(api.restore(own.id, { runId: run.id, mode: 'new', name: 'copy' })))?.code).toBe('ACTION_NOT_SUPPORTED');
    const thief = await fails(api.createResource('app', 'thief', { image: 'a', secretEnv: { P: 'pass' } } as AppSpec));
    expect(thief?.details?.[0]).toMatchObject({ field: 'spec.secretEnv.P', code: 'NOT_ALLOWED' });
  });

  it('uses outside buckets with their own keys (EXB)', async () => {
    const api = await signedIn();
    const missing = await fails(api.createResource('bucket', 'media', { external }));
    expect(missing?.details?.[0]).toMatchObject({ field: 'spec.external.credentialsSecret', code: 'NOT_FOUND' });
    const secret = await api.createResource('secret', 'aws', { value: '{"accessKey":"AKIA","secretKey":"k"}' });
    const media = await api.createResource('bucket', 'media', { external });
    await api.createResource('bucket', 'local', {});
    await vi.advanceTimersByTimeAsync(2000);
    expect((await api.getResource(media.id)).outputs).toMatchObject({ endpoint: external.endpoint, externalBucket: 'acme-media', credentialsSecret: 'aws' });
    expect((await fails(api.deleteResource(secret.id)))?.code).toBe('RESOURCE_IN_USE');
    expect((await fails(api.updateResource(media.id, { external: { ...external, bucket: 'moved-away' } }, (await api.getResource(media.id)).generation)))?.code).toBe('IMMUTABLE_FIELD');
    expect((await fails(api.createResource('cdn', 'assets', { hostname: 'assets.localhost', origin: 'bucket/media' } as CDNSpec)))?.details?.[0]).toMatchObject({ field: 'spec.origin', code: 'NOT_ALLOWED' });

    const app = (bucketAccess: AppSpec['bucketAccess']) => ({ image: 'a', bucketAccess }) as AppSpec;
    expect((await fails(api.createResource('app', 'mixed', app([{ bucket: 'media', access: 'readwrite' }, { bucket: 'local', access: 'read' }]))))?.details?.[0]?.field).toBe('spec.bucketAccess[1].bucket');
    expect((await fails(api.createResource('app', 'reader', app([{ bucket: 'media', access: 'read' }]))))?.details?.[0]?.field).toBe('spec.bucketAccess[0].access');
    const ok = await api.createResource('app', 'writer', app([{ bucket: 'media', access: 'readwrite' }]));
    await vi.advanceTimersByTimeAsync(2000);
    expect((await api.getResource(ok.id)).outputs.bucketCredentialsSecret).toBe('aws');
    expect((await api.listResources('secret')).some((s) => s.name === 'writer-bucket-credentials')).toBe(false);
  });
});
