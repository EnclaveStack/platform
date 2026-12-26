import { describe, expect, it } from 'vitest';
import type { AppSpec, BackupSpec, BucketSpec, CacheSpec, FunctionSpec, JobSpec, Resource } from '../api/types';
import { cliCommand, tofuBlock } from './codegen';
import { validateApp, validateBackup, validateBucket, validateCache, validateFunction, validateJob } from './validation';

// The same cases as pkg/api/portable_test.go: the console agrees with the server on L2-017 (ADR-002).

const fields = (errs: Record<string, string>) => Object.keys(errs).sort().join(',');
const source = { git: 'https://github.com/acme/web.git', ref: 'main' };
const res = (kind: Resource['kind'], name: string, spec: object) => ({ id: 'x', kind, name, project: 'default', spec, outputs: {} }) as unknown as Resource;

describe('portable environments (L2-017)', () => {
  it('accepts cache modes', () => {
    expect(validateCache({ engine: 'redis', version: '7', mode: 'durable' })).toEqual({});
    expect(fields(validateCache({ engine: 'redis', version: '7', mode: 'lasting' } as unknown as CacheSpec))).toBe('spec.mode');
  });

  it.each<[AppSpec, string]>([
    [{ image: 'ghcr.io/acme/api:1', imageCredentialsSecret: 'ghcr' }, ''],
    [{ image: 'ghcr.io/acme/api:1', imageCredentialsSecret: 'Bad Name' }, 'spec.imageCredentialsSecret'],
    [{ source, imageCredentialsSecret: 'ghcr' }, 'spec.imageCredentialsSecret'],
    [{ source, imageCredentialsSecret: 'ghcr', beforeDeploy: { command: ['migrate'], image: 'ghcr.io/acme/migrate:1' } }, ''],
    [{ image: 'a', beforeDeploy: { command: ['migrate'] } }, ''],
    [{ image: 'a', beforeDeploy: { command: [] } }, 'spec.beforeDeploy.command'],
    [{ image: 'a', beforeDeploy: { command: ['x'.repeat(1025)] } }, 'spec.beforeDeploy.command'],
    [{ image: 'a', beforeDeploy: { command: ['m'], timeoutSeconds: 1801 } }, 'spec.beforeDeploy.timeoutSeconds'],
    [{ image: 'a', beforeDeploy: { command: ['m'], image: 'not an image' } }, 'spec.beforeDeploy.image'],
  ])('checks the app %j', (spec, want) => expect(fields(validateApp(spec))).toBe(want));

  it('checks jobs and functions', () => {
    expect(validateJob({ schedule: '@daily', image: 'a', imageCredentialsSecret: 'ghcr' })).toEqual({});
    expect(fields(validateJob({ schedule: '@daily', app: 'api', imageCredentialsSecret: 'ghcr' }))).toBe('spec.imageCredentialsSecret');
    expect(fields(validateFunction({ image: 'a', imageCredentialsSecret: '-' }))).toBe('spec.imageCredentialsSecret');
  });

  it('writes the CLI and OpenTofu for them', () => {
    const cache = res('cache', 'events', { engine: 'redis', version: '7', mode: 'durable' } satisfies CacheSpec);
    expect(cliCommand(cache)).toContain('--mode durable');
    expect(tofuBlock(cache)).toContain('mode = "durable"');
    expect(cliCommand(res('cache', 'pages', { engine: 'redis', version: '7', mode: 'cache' }))).not.toContain('--mode');

    const app = res('app', 'api', { image: 'ghcr.io/acme/api:1', imageCredentialsSecret: 'ghcr',
      beforeDeploy: { command: ['sh', '-c', 'node migrate.js'], timeoutSeconds: 120, image: 'acme/migrate:1' } } satisfies AppSpec);
    const cli = cliCommand(app);
    expect(cli).toContain('--image-credentials ghcr');
    expect(cli).toContain("--before-deploy sh \\\n  --before-deploy -c \\\n  --before-deploy 'node migrate.js'");
    expect(cli).toContain('--before-deploy-timeout 120s');
    expect(cli).toContain('--before-deploy-image acme/migrate:1');
    const hcl = tofuBlock(app);
    expect(hcl).toContain('image_credentials_secret = "ghcr"');
    expect(hcl).toContain('command = ["sh", "-c", "node migrate.js"]');
    expect(hcl).toContain('timeout_seconds = 120');

    for (const r of [res('job', 'tidy', { schedule: '@daily', image: 'a', imageCredentialsSecret: 'ghcr' } satisfies JobSpec),
      res('function', 'thumbs', { image: 'a', imageCredentialsSecret: 'ghcr' } satisfies FunctionSpec)]) {
      expect(cliCommand(r)).toContain('--image-credentials ghcr');
      expect(tofuBlock(r)).toContain('image_credentials_secret = "ghcr"');
    }
  });
});

const outside = { endpoint: 'https://s3.ap-south-1.amazonaws.com', bucket: 'acme-media', credentialsSecret: 'aws' };

describe('control-plane backups and outside buckets (L2-017)', () => {
  // The cases of pkg/api/portable2_test.go.
  it.each<[BackupSpec, string]>([
    [{ source: { controlPlane: true }, destination: { bucket: 'vault' }, encryptionSecret: 'pass' }, ''],
    [{ source: { controlPlane: true }, destination: { bucket: 'vault' } }, 'spec.encryptionSecret'],
    [{ source: { controlPlane: true, database: 'orders' }, destination: { bucket: 'vault' }, encryptionSecret: 'pass' }, 'spec.source'],
    [{ source: {}, destination: { bucket: 'vault' } }, 'spec.source'],
    [{ source: { database: 'orders' }, destination: { bucket: 'vault' }, encryptionSecret: 'pass' }, ''],
    [{ source: { database: 'orders' }, destination: { bucket: 'vault' }, encryptionSecret: 'Not A Name' }, 'spec.encryptionSecret'],
  ])('checks the backup %j', (spec, want) => expect(fields(validateBackup(spec))).toBe(want));

  it.each<[BucketSpec, string]>([
    [{ external: outside }, ''],
    [{ versioning: true }, ''],
    [{ external: { ...outside, endpoint: 'http://s3.example.com' } }, 'spec.external.endpoint'],
    [{ external: { ...outside, credentialsSecret: '' } }, 'spec.external.credentialsSecret'],
    [{ external: outside, versioning: true }, 'spec.versioning'],
  ])('checks the bucket %j', (spec, want) => expect(fields(validateBucket(spec))).toBe(want));

  it('writes the CLI and OpenTofu for them', () => {
    const own = res('backup', 'enclave', { source: { controlPlane: true }, destination: { bucket: 'vault' }, encryptionSecret: 'pass' } satisfies BackupSpec);
    expect(cliCommand(own)).toContain('--control-plane \\\n  --bucket vault \\\n  --encryption-secret pass');
    expect(tofuBlock(own)).toContain('source = { control_plane = true }');
    expect(tofuBlock(own)).toContain('encryption_secret = "pass"');
    const media = res('bucket', 'media', { external: { ...outside, region: 'ap-south-1' } } satisfies BucketSpec);
    expect(cliCommand(media)).toContain('--external-endpoint https://s3.ap-south-1.amazonaws.com \\\n  --external-region ap-south-1 \\\n  --external-bucket acme-media \\\n  --external-credentials aws');
    expect(tofuBlock(media)).toContain('external = {');
    expect(tofuBlock(media)).toContain('credentials_secret = "aws"');
    expect(tofuBlock(media)).not.toContain('versioning');
    expect(cliCommand(res('bucket', 'local', { versioning: true }))).toBe('enclave bucket create local --versioning --wait');
  });

  it('limits processors and permissions (L2-018)', () => {
    const limits = { cpus: 0.5, dockerPermissions: true };
    for (const [kind, spec] of [['app', { image: 'a', ...limits }], ['function', { image: 'a', ...limits }], ['job', { schedule: '@daily', image: 'a', ...limits }]] as const) {
      const check = kind === 'app' ? validateApp : kind === 'job' ? validateJob : validateFunction;
      expect(check(spec as never)).toEqual({});
      expect(fields(check({ ...spec, cpus: 0 } as never))).toBe('');
      for (const cpus of [-1, 0.05, 65, NaN]) expect(fields(check({ ...spec, cpus } as never))).toBe('spec.cpus');
      expect(cliCommand(res(kind, 'web', spec))).toMatch(/--cpus 0\.5 \\\n {2}--docker-permissions/);
      expect(tofuBlock(res(kind, 'web', spec))).toMatch(/cpus = 0\.5\n {2}docker_permissions = true/);
      expect(cliCommand(res(kind, 'web', { ...spec, cpus: 0, dockerPermissions: false }))).not.toMatch(/--cpus|--docker/);
    }
  });
});
