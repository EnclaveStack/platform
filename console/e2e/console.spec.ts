import { expect, test, type Page } from '@playwright/test';
import { readFileSync } from 'node:fs';

// One operator journey through the real server, in order (serial): setup → every kind → edit →
// delete → tokens → sign out. Each step checks the UI and, where it matters, the API itself.

test.describe.configure({ mode: 'serial' });

const ADMIN = { email: 'e2e@example.com', password: 'e2e-password-123' };
let page: Page;

test.beforeAll(async ({ browser }) => {
  page = await browser.newPage();
});

// The sidebar: section links appear in the breadcrumb too (CON-63), so navigation clicks go through the sidebar.
const sidebar = () => page.getByRole('complementary', { name: 'Console navigation' });

async function create(kind: string, fill: (panel: ReturnType<Page['getByRole']>) => Promise<void>) {
  const section = { app: 'apps', database: 'databases', cache: 'caches', bucket: 'buckets', secret: 'secrets' }[kind]!;
  await sidebar().getByRole('link', { name: new RegExp(`^${section[0]!.toUpperCase()}${section.slice(1)}`) }).click();
  await page.getByRole('button', { name: `New ${kind}` }).first().click();
  const panel = page.getByRole('dialog', { name: `New ${kind}` });
  await fill(panel);
  await panel.getByRole('button', { name: `Create ${kind}` }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
}

test('first-run setup with the printed code', async () => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'First-run setup' })).toBeVisible();
  const code = readFileSync(process.env.ES_E2E_SETUP_CODE_FILE!, 'utf8').trim();
  await page.getByLabel('Setup code', { exact: true }).fill(code);
  await page.getByLabel('Machine name', { exact: true }).fill('E2E machine');
  await page.getByLabel('Admin email', { exact: true }).fill(ADMIN.email);
  await page.getByLabel('Password', { exact: true }).fill(ADMIN.password);
  await page.getByRole('button', { name: 'Create admin and open console' }).click();
  // Setup lands on the overview (CON-65): nothing yet, so nothing needs attention.
  await expect(page.getByRole('group', { name: 'Overview' })).toBeVisible();
  await expect(page.getByText('No services yet.', { exact: true })).toBeVisible();
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await expect(page.getByRole('region', { name: 'Apps list' })).toBeVisible();
  await expect(page.getByText('No apps yet.')).toBeVisible();
});

test('the sidebar folds to a rail with every control inside it, and opens again (CON-61)', async () => {
  const box = (await sidebar().boundingBox())!;
  await sidebar().getByRole('button', { name: 'Fold the sidebar to icons' }).click();
  await expect.poll(async () => (await sidebar().boundingBox())!.width).toBeLessThan(100); // the width animates
  const rail = (await sidebar().boundingBox())!;
  const expand = sidebar().getByRole('button', { name: 'Expand the sidebar' });
  await expect(expand).toBeVisible();
  // Nothing sticks out of the rail: every button and link sits within its width.
  for (const control of await sidebar().locator('button:visible, a:visible').all()) {
    const b = (await control.boundingBox())!;
    expect(b.x, await control.getAttribute('aria-label') ?? await control.innerText()).toBeGreaterThanOrEqual(rail.x - 1);
    expect(b.x + b.width).toBeLessThanOrEqual(rail.x + rail.width + 1);
  }
  await expand.click();
  await expect.poll(async () => (await sidebar().boundingBox())!.width).toBe(box.width);
  await expect(sidebar().getByText('EnclaveStack', { exact: true })).toBeVisible();
  await expect(sidebar().getByRole('button', { name: 'Fold the sidebar to icons' })).toBeVisible();
});

test('create every kind from the console', async () => {
  await create('secret', async (p) => {
    await p.getByLabel('Name', { exact: true }).fill('stripe-key');
    await p.getByLabel('Value', { exact: true }).fill('sk_e2e_value');
  });
  await create('database', async (p) => {
    await p.getByLabel('Name', { exact: true }).fill('orders');
    await p.getByLabel('PostgreSQL version').selectOption('17');
  });
  await expect(page.getByText('orders-password', { exact: true })).toBeVisible();
  await create('cache', async (p) => {
    await p.getByLabel('Name', { exact: true }).fill('sessions');
    await p.getByLabel('Max memory (MiB)').fill('128');
  });
  await create('bucket', async (p) => {
    await p.getByLabel('Name', { exact: true }).fill('media');
    await p.getByLabel(/versioning/).check();
  });
  await create('app', async (p) => {
    await p.getByLabel('Name', { exact: true }).fill('web');
    await p.getByLabel('Image', { exact: true }).fill('nginx:1.27-alpine');
    await p.getByLabel('Port', { exact: true }).fill('80');
    await p.getByLabel('Publish the port on this machine').check();
    await p.getByRole('button', { name: 'Add secret variable' }).click();
    await p.getByLabel('Secret environment variables name 1').fill('STRIPE_KEY');
    await p.getByLabel('Secret environment variables secret 1').selectOption('stripe-key');
  });
  // Parity: the API sees exactly what the console made (ADR-003).
  const res = await page.request.get('/api/v1/resources');
  const names = (await res.json()).items.map((r: { kind: string; name: string }) => `${r.kind}/${r.name}`).sort();
  expect(names).toEqual(['app/web', 'bucket/media', 'cache/sessions', 'database/orders', 'secret/objectstore-credentials', 'secret/orders-password', 'secret/stripe-key']);
});

test('validation and conflicts show next to the field', async () => {
  await sidebar().getByRole('link', { name: /^Caches/ }).click();
  await page.getByRole('button', { name: 'New cache' }).first().click();
  const panel = page.getByRole('dialog', { name: 'New cache' });
  await panel.getByLabel('Name', { exact: true }).fill('sessions');
  await panel.getByRole('button', { name: 'Create cache' }).click();
  await expect(panel.getByText('A cache named sessions already exists.')).toBeVisible();
  await panel.getByLabel('Name', { exact: true }).fill('x');
  await panel.getByLabel('Max memory (MiB)').fill('9000');
  await panel.getByRole('button', { name: 'Create cache' }).click();
  await expect(panel.getByText(/lowercase letters/)).toBeVisible();
  await expect(panel.getByText('Use 64–4096 MiB.')).toBeVisible();
  await page.keyboard.press('Escape');
});

test('edit an app in place and redeploy it', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await page.getByRole('button', { name: 'Edit' }).click();
  const panel = page.getByRole('dialog', { name: 'Edit app web' });
  await panel.getByLabel('Image', { exact: true }).fill('nginx:1.28-alpine');
  await panel.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole('region', { name: 'Details' }).getByText('nginx:1.28-alpine', { exact: true })).toBeVisible();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('button', { name: 'Redeploy' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('tab', { name: 'Events' }).click();
  await expect(page.getByText('Image pulled again and a new revision deployed.')).toBeVisible();
});

test('give an app read access to a bucket, see it, and take it away (CON-70, CON-71)', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await page.getByRole('button', { name: 'Edit' }).click();
  let panel = page.getByRole('dialog', { name: 'Edit app web' });
  await panel.getByRole('button', { name: 'Add bucket' }).click();
  await panel.getByLabel('Bucket 1', { exact: true }).selectOption('media');
  await expect(panel.getByLabel('Bucket 1 access')).toHaveValue('read');
  await panel.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  // The card: the bucket, its level, the keys' secret and the variables.
  const card = page.getByRole('region', { name: 'Bucket access' });
  await expect(card.getByRole('link', { name: 'media' })).toBeVisible();
  await expect(card.getByText('Read', { exact: true })).toBeVisible();
  await expect(card.getByRole('link', { name: 'web-bucket-credentials' })).toBeVisible();
  await expect(card.getByText(/AWS_ACCESS_KEY_ID/)).toBeVisible();
  // The server agrees, keeps the keys out of the app, and won't delete a bucket in use.
  const app = (await (await page.request.get('/api/v1/resources?kind=app&name=web')).json()).items[0];
  expect(app.spec.bucketAccess).toEqual([{ bucket: 'media', access: 'read' }]);
  expect(app.outputs.bucketCredentialsSecret).toBe('web-bucket-credentials');
  expect(JSON.stringify(app)).not.toContain('secretKey');
  const bucket = (await (await page.request.get('/api/v1/resources?kind=bucket&name=media')).json()).items[0];
  const del = await page.request.delete(`/api/v1/resources/${bucket.id}`, { headers: { 'X-Enclave-CSRF': '1' } });
  expect(del.status()).toBe(409);
  // Taken away: the card goes, and so do the keys.
  await page.getByRole('button', { name: 'Edit' }).click();
  panel = page.getByRole('dialog', { name: 'Edit app web' });
  await panel.getByRole('button', { name: 'Remove bucket 1' }).click();
  await panel.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole('region', { name: 'Bucket access' })).toHaveCount(0);
  const keys = await (await page.request.get('/api/v1/resources?kind=secret&name=web-bucket-credentials')).json();
  expect(keys.items).toEqual([]);
});

test('make a transcoder with an HLS ladder, a rendition and a webhook (CON-72, CON-73)', async () => {
  await sidebar().getByRole('link', { name: /^Transcoders/ }).click();
  await page.getByRole('button', { name: 'New transcoder' }).first().click();
  const panel = page.getByRole('dialog', { name: 'New transcoder' });
  await panel.getByLabel('Name').fill('videos');
  await panel.getByLabel('Bucket').first().selectOption('media');
  await panel.getByLabel('Folder').first().fill('incoming/');
  await panel.getByLabel('Bucket').nth(1).selectOption('media');
  await panel.getByLabel('Folder').nth(1).fill('processed/{meta:video-id}/');
  for (const p of ['mp4-720p', 'thumbnail']) await panel.getByRole('checkbox', { name: new RegExp(`^${p}`) }).uncheck();
  await panel.getByRole('checkbox', { name: /adaptive HLS stream/ }).check();
  await expect(panel.getByLabel('Rung 3 name')).toHaveValue('1080p');
  await panel.getByRole('button', { name: 'Add rendition' }).click();
  await panel.getByLabel('Rendition 1 name').fill('selfie');
  await panel.getByLabel('Rendition 1 width').fill('720');
  await panel.getByLabel('Rendition 1 height').fill('1280');
  await panel.getByLabel('Webhook URL').fill('https://video.example.com/done');
  await panel.getByRole('button', { name: 'Create transcoder' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole('region', { name: 'HLS ladder' }).getByText('hls/master.m3u8')).toBeVisible();
  await expect(page.getByRole('region', { name: 'Renditions' }).getByText('selfie.mp4')).toBeVisible();
  await expect(page.getByRole('region', { name: 'Notify' }).getByText('https://video.example.com/done')).toBeVisible();
  const tc = (await (await page.request.get('/api/v1/resources?kind=transcoder&name=videos')).json()).items[0];
  expect(tc.spec.hls.rungs.map((r: { name: string }) => r.name)).toEqual(['360p', '720p', '1080p']);
  expect(tc.spec.hls.segmentSeconds).toBe(6);
  expect(tc.spec.renditions[0]).toMatchObject({ name: 'selfie', container: 'mp4', maxWidth: 720, maxHeight: 1280, audioKbps: 128 });
  expect(tc.spec.presets).toBeUndefined();
  const del = await page.request.delete(`/api/v1/resources/${tc.id}`, { headers: { 'X-Enclave-CSRF': '1' } });
  expect(del.status()).toBe(202);
});

test('read a bucket\'s details, upload a file with a tag, download and delete it (CON-74, CON-75)', async () => {
  await sidebar().getByRole('link', { name: /^Buckets/ }).click();
  await page.getByRole('link', { name: /media/ }).click();
  // Details: each line explained, addresses whole and copyable, the keys' secret a link.
  const details = page.getByRole('region', { name: 'Details' });
  await expect(details.getByText('The S3 address apps inside EnclaveStack use. It is what AWS_ENDPOINT_URL is set to.')).toBeVisible();
  await expect(details.getByText(/^http:\/\/es-system-objectstore:9000$/)).toBeVisible();
  await expect(details.getByRole('button', { name: 'Copy S3 endpoint' })).toBeVisible();
  await expect(details.getByRole('link', { name: 'objectstore-credentials' })).toBeVisible();
  // Files.
  await page.getByRole('tab', { name: 'Objects' }).click();
  await expect(page.getByText('No files yet')).toBeVisible();
  await page.getByRole('button', { name: 'Upload' }).first().click();
  const dialog = page.getByRole('alertdialog', { name: 'Upload to media' });
  await dialog.getByLabel('Choose files').setInputFiles({ name: 'clip.mov', mimeType: 'video/quicktime', buffer: Buffer.from('e2e video bytes') });
  await dialog.getByLabel('Folder').fill('incoming/');
  await dialog.getByRole('button', { name: 'Add tag' }).click();
  await dialog.getByLabel('Tag 1 name').fill('video-id');
  await dialog.getByLabel('Tag 1 value').fill('v42');
  await dialog.getByRole('button', { name: 'Upload' }).click();
  const files = page.getByRole('table', { name: 'Files' });
  await expect(files.getByText('clip.mov')).toBeVisible();
  const link = files.getByRole('link', { name: 'Download incoming/clip.mov' });
  const got = await page.request.get((await link.getAttribute('href')) ?? '');
  expect(got.status()).toBe(200);
  expect(await got.text()).toBe('e2e video bytes');
  expect(got.headers()['x-enclave-tag-video-id']).toBe('v42');
  expect(got.headers()['content-disposition']).toBe('attachment; filename=clip.mov');
  await page.getByRole('button', { name: 'Delete incoming/clip.mov' }).click();
  await page.getByRole('alertdialog', { name: 'Delete this file?' }).getByRole('button', { name: 'Delete file' }).click();
  await expect(page.getByText('This folder is empty')).toBeVisible();
});

test('reveal a secret, and refuse deleting it while the app uses it', async () => {
  await sidebar().getByRole('link', { name: /^Secrets/ }).click();
  await page.getByRole('link', { name: /stripe-key/ }).click();
  await page.getByRole('button', { name: 'Reveal value' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Reveal' }).click();
  await expect(page.getByLabel('Secret value')).toHaveText('sk_e2e_value');
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await dialog.getByLabel(/Type/).fill('stripe-key');
  await dialog.getByRole('button', { name: 'Delete secret' }).click();
  await expect(dialog.getByText(/Used by the app web/)).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
});

test('serve the app on a domain, then remove the domain (CON-19, CON-20)', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await page.getByRole('button', { name: 'Add domain' }).click();
  const panel = page.getByRole('dialog', { name: 'New domain' });
  await expect(panel.getByLabel('App', { exact: true })).toHaveValue('web');
  await panel.getByLabel('Name', { exact: true }).fill('web-local');
  await panel.getByLabel('Hostname', { exact: true }).fill('web.localhost');
  await panel.getByRole('button', { name: 'Create domain' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole('region', { name: 'Details' }).getByText('https://web.localhost', { exact: true })).toBeVisible();
  await expect(page.getByRole('heading', { name: "Trust this machine's certificates" })).toBeVisible();
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await dialog.getByLabel(/Type/).fill('web-local');
  await dialog.getByRole('button', { name: 'Delete domain' }).click();
  await expect(page.getByText('No domains yet.')).toBeVisible({ timeout: 20_000 });
});

test('make the app public with a quick link, see its address, then delete the link (CON-76, CON-80)', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await page.getByRole('button', { name: 'Make public' }).click();
  await page.getByRole('dialog', { name: 'Make web public' }).getByRole('button', { name: 'Use Quick link' }).click();
  const panel = page.getByRole('dialog', { name: 'Make web public' });
  await expect(panel.getByLabel('App', { exact: true })).toHaveValue('web');
  await panel.getByLabel('Name', { exact: true }).fill('web-link');
  await panel.getByRole('button', { name: 'Create tunnel' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  const address = page.getByRole('region', { name: 'Public address' });
  await expect(address.getByText(/^https:\/\/.+\.trycloudflare\.com$/)).toBeVisible();
  await expect(address.getByText(/Temporary/)).toBeVisible();
  await expect(address.getByText('Gate: Sign in')).toBeVisible();
  // The app's page lists the address too.
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await expect(page.getByRole('region', { name: 'Public addresses' }).getByText(/trycloudflare\.com/)).toBeVisible();
  await sidebar().getByRole('link', { name: /^Tunnels/ }).click();
  await page.getByRole('link', { name: /web-link/ }).click();
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await dialog.getByLabel(/Type/).fill('web-link');
  await dialog.getByRole('button', { name: 'Delete tunnel' }).click();
  await expect(page.getByText('No tunnels yet.')).toBeVisible({ timeout: 20_000 });
});

test('run a job from the console and read its output (CON-22)', async () => {
  await sidebar().getByRole('link', { name: /^Jobs/ }).click();
  await page.getByRole('button', { name: 'New job' }).first().click();
  const panel = page.getByRole('dialog', { name: 'New job' });
  await panel.getByLabel('Name', { exact: true }).fill('tick');
  await panel.getByLabel('Schedule', { exact: true }).fill('@daily');
  await panel.getByLabel('Run with', { exact: true }).selectOption('image');
  await panel.getByLabel('Image', { exact: true }).fill('busybox:1.37');
  await panel.getByLabel('Command', { exact: true }).fill('echo from-e2e');
  await panel.getByRole('button', { name: 'Create job' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('button', { name: 'Run now' }).click();
  const runs = page.getByRole('table', { name: 'Runs' });
  await expect(runs.getByText('Succeeded')).toBeVisible({ timeout: 20_000 });
  await runs.getByRole('button', { name: /Output of run/ }).click();
  await expect(page.getByLabel('Run output')).toContainText('tick: echo from-e2e');
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await dialog.getByLabel(/Type/).fill('tick');
  await dialog.getByRole('button', { name: 'Delete job' }).click();
  await expect(page.getByText('No jobs yet.')).toBeVisible({ timeout: 20_000 });
});

test('back up a cache, restore it into a new one, and delete the backup (CON-23)', async () => {
  await sidebar().getByRole('link', { name: /^Caches/ }).click();
  await page.getByRole('link', { name: /sessions/ }).click();
  await page.getByRole('tab', { name: 'Backups' }).click();
  await page.getByRole('button', { name: 'Set up backups' }).click();
  const panel = page.getByRole('dialog', { name: 'New backup' });
  await panel.getByLabel('Name', { exact: true }).fill('sessions-nightly');
  await expect(panel.getByLabel('Cache', { exact: true })).toHaveValue('sessions');
  await panel.getByLabel('Bucket', { exact: true }).selectOption('media');
  await panel.getByRole('button', { name: 'Create backup' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('button', { name: 'Back up now' }).click();
  const runs = page.getByRole('table', { name: 'Backup runs' });
  await expect(runs.getByText('Succeeded')).toBeVisible({ timeout: 20_000 });
  await runs.getByRole('button', { name: /Details of run/ }).click();
  await expect(page.getByRole('dialog', { name: /^Run run_/ })).toContainText(/enclave-backups\/sessions\/\d{8}T\d{6}\.\d{3}Z-run_[a-z2-7]{16}\.rdb/);
  await page.keyboard.press('Escape');
  await runs.getByRole('button', { name: /Restore run/ }).click();
  const drawer = page.getByRole('dialog', { name: 'Restore backup' });
  await expect(drawer.getByRole('radio', { name: /Into a new cache/ })).toBeChecked();
  await drawer.getByLabel('New cache name').fill('sessions-copy');
  await drawer.getByRole('button', { name: 'Restore into sessions-copy' }).click();
  await expect(page.getByRole('heading', { name: 'sessions-copy' })).toBeVisible();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  const copy = (await (await page.request.get('/api/v1/resources?kind=cache')).json()).items.find((r: { name: string }) => r.name === 'sessions-copy');
  expect(copy.outputs.restoredFrom).toMatch(/^sessions-nightly run run_/);

  await sidebar().getByRole('link', { name: /^Backups/ }).click();
  await page.getByRole('link', { name: /sessions-nightly/ }).click();
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await expect(dialog).toContainText('Backups already stored in the bucket are kept');
  await dialog.getByLabel(/Type/).fill('sessions-nightly');
  await dialog.getByRole('button', { name: 'Delete backup' }).click();
  await expect(page.getByText('No backups yet.')).toBeVisible({ timeout: 20_000 });
});

test('build an app from Git and read its build log (CON-24)', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('button', { name: 'New app' }).first().click();
  const panel = page.getByRole('dialog', { name: 'New app' });
  await panel.getByLabel('Name', { exact: true }).fill('site');
  await panel.getByRole('radio', { name: /A Git repository/ }).check();
  await panel.getByLabel('Repository', { exact: true }).fill('https://git.example.com/acme/site.git');
  await panel.getByRole('button', { name: 'Add build argument' }).click();
  await panel.getByLabel('Build arguments name 1').fill('MODE');
  await panel.getByLabel('Build arguments value 1').fill('e2e');
  await panel.getByRole('button', { name: 'Create app' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByText('https://git.example.com/acme/site.git @ main')).toBeVisible();
  await page.getByRole('tab', { name: 'Build log' }).click();
  await expect(page.getByLabel('Build output')).toContainText('naming to enclave.local/site:r1-');
  const app = (await (await page.request.get('/api/v1/resources?kind=app')).json()).items.find((r: { name: string }) => r.name === 'site');
  expect(app.outputs.builtCommit).toMatch(/^[0-9a-f]{40}$/);
  expect(app.spec.source).toMatchObject({ git: 'https://git.example.com/acme/site.git', ref: 'main', buildArgs: { MODE: 'e2e' } });
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await dialog.getByLabel(/Type/).fill('site');
  await dialog.getByRole('button', { name: 'Delete app' }).click();
  await expect(page.getByRole('heading', { name: 'site' })).toHaveCount(0, { timeout: 20_000 });
});

test('networks, firewalls, load balancers, zones and records (CON-26 – CON-30)', async () => {
  const open = async (label: RegExp, kind: string) => {
    await sidebar().getByRole('link', { name: label }).click();
    await page.getByRole('button', { name: `New ${kind}` }).first().click();
    return page.getByRole('dialog', { name: `New ${kind}` });
  };
  const ready = () => expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });

  let p = await open(/^Networks/, 'network');
  await p.getByLabel('Name', { exact: true }).fill('backend');
  await p.getByLabel('Address range').fill('10.40.0.0/16');
  await p.getByRole('button', { name: 'Add subnet' }).click();
  await p.getByLabel('Subnets name 1').fill('data');
  await p.getByLabel('Subnets value 1').fill('10.40.1.0/24');
  await p.getByRole('button', { name: 'Create network' }).click();
  await ready();
  await expect(page.getByText('es-net-backend')).toBeVisible();

  p = await open(/^Firewalls/, 'firewall');
  await p.getByLabel('Name', { exact: true }).fill('web-in');
  await p.getByLabel('app/web').check();
  await p.getByRole('button', { name: 'Add rule' }).click();
  await p.getByLabel('Rule 1 ports').fill('80');
  await p.getByLabel('Rule 1 sources').fill('any');
  await p.getByRole('button', { name: 'Create firewall' }).click();
  await ready();
  await expect(page.getByText('Allow tcp 80 from any')).toBeVisible();

  p = await open(/^Load balancers/, 'load balancer');
  await p.getByLabel('Name', { exact: true }).fill('web-lb');
  await p.getByLabel('Port', { exact: true }).fill('8080');
  await p.getByRole('button', { name: 'Add target' }).click();
  await p.getByLabel('Target 1 app').selectOption('web');
  await p.getByRole('button', { name: 'Create load balancer' }).click();
  await ready();
  await expect(page.getByText('web-lb.loadbalancer.internal')).toBeVisible();

  await create('secret', async (s) => {
    await s.getByLabel('Name', { exact: true }).fill('cf-token');
    await s.getByLabel('Value', { exact: true }).fill('{"apiToken":"e2e"}');
  });
  p = await open(/^DNS/, 'zone');
  await p.getByLabel('Name', { exact: true }).fill('example');
  await p.getByLabel('Zone', { exact: true }).fill('example.com');
  await p.getByLabel('Credentials secret').selectOption('cf-token');
  await p.getByRole('button', { name: 'Create zone' }).click();
  await ready();
  // Records are added from their zone, which is filled in (CON-29).
  await page.getByRole('tab', { name: 'Records' }).click();
  await page.getByRole('button', { name: 'Add record' }).click();
  p = page.getByRole('dialog', { name: 'New record' });
  await expect(p.getByLabel('Zone', { exact: true })).toHaveValue('example');
  await p.getByLabel('Name', { exact: true }).fill('www');
  await p.getByLabel('Record name').fill('www');
  await p.getByLabel('Type', { exact: true }).selectOption('CNAME');
  await p.getByLabel('Values').fill('web.example.net');
  await p.getByRole('button', { name: 'Create record' }).click();
  await ready();
  await sidebar().getByRole('link', { name: /^DNS/ }).click();
  await page.getByRole('link', { name: /example/ }).click();
  await page.getByRole('tab', { name: 'Records' }).click();
  await expect(page.getByRole('table', { name: 'Records in example.com' }).getByText('www.example.com')).toBeVisible();
  const rec = (await (await page.request.get('/api/v1/resources?kind=record')).json()).items[0];
  expect(rec.outputs.fqdn).toBe('www.example.com');

  // Remove what names the app, so the next step can delete it.
  for (const [label, name, kind] of [[/^Load balancers/, 'web-lb', 'load balancer'], [/^Firewalls/, 'web-in', 'firewall']] as const) {
    await sidebar().getByRole('link', { name: label }).click();
    await page.getByRole('region', { name: / list$/ }).getByRole('link', { name: new RegExp(name) }).click();
    await page.getByRole('button', { name: 'Delete' }).click();
    const dialog = page.getByRole('alertdialog');
    await dialog.getByLabel(/Type/).fill(name);
    await dialog.getByRole('button', { name: `Delete ${kind}` }).click();
    await expect(page.getByRole('heading', { name })).toHaveCount(0, { timeout: 20_000 });
  }
});

test('VMs, volumes and snapshots (CON-32 – CON-36)', async () => {
  const KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXTqZbAPryM1c8TBIUjg6rtRL1Dfr2uR7E954v/Icd4 e2e@enclave';
  const summary = () => page.getByRole('group', { name: 'Summary' });
  const ready = () => expect(summary().getByText('Ready')).toBeVisible({ timeout: 20_000 });
  const open = async (label: RegExp, kind: string) => {
    await sidebar().getByRole('link', { name: label }).click();
    await page.getByRole('button', { name: `New ${kind}` }).first().click();
    return page.getByRole('dialog', { name: `New ${kind}` });
  };

  let p = await open(/^Volumes/, 'volume');
  await p.getByLabel('Name', { exact: true }).fill('data');
  await p.getByRole('radio', { name: /Disk/ }).check();
  await p.getByLabel('Size (GiB)').fill('20');
  await p.getByRole('button', { name: 'Create volume' }).click();
  await ready();

  p = await open(/^VMs/, 'VM');
  await p.getByLabel('Name', { exact: true }).fill('worker');
  await p.getByRole('radio', { name: /Debian 12/ }).check();
  await p.getByRole('radio', { name: /Medium/ }).check();
  await p.getByLabel('Public keys').fill(KEY);
  await p.getByLabel('data', { exact: true }).check();
  await p.getByRole('button', { name: 'Create VM' }).click();
  await ready();
  await expect(page.getByText('enclave vm ssh worker')).toBeVisible();
  await expect(page.getByText('worker.vm.internal')).toBeVisible();

  // An edit that restarts asks first (CON-33); stop and start (VM-06).
  await page.getByRole('button', { name: 'Edit' }).click();
  p = page.getByRole('dialog', { name: 'Edit vm worker' });
  await p.getByLabel('CPUs', { exact: true }).fill('4');
  await p.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('alertdialog')).toContainText('restart to apply the new CPUs');
  await page.getByRole('alertdialog').getByRole('button', { name: 'Save and restart' }).click();
  await ready();
  await summary().getByRole('button', { name: 'Stop' }).click();
  await expect(summary().getByRole('button', { name: 'Start' })).toBeVisible({ timeout: 20_000 });
  await summary().getByRole('button', { name: 'Start' }).click();
  await expect(summary().getByRole('button', { name: 'Stop' })).toBeVisible({ timeout: 20_000 });

  // A snapshot of the VM, and a new VM from it (CON-35).
  await summary().getByRole('button', { name: 'Take snapshot' }).click();
  p = page.getByRole('dialog', { name: 'Take snapshot' });
  await p.getByLabel('Name', { exact: true }).fill('worker-1');
  await p.getByRole('button', { name: 'Create snapshot' }).click();
  await ready();
  await summary().getByRole('button', { name: 'Launch VM' }).click();
  p = page.getByRole('dialog', { name: 'Launch VM from snapshot' });
  await expect(p.getByLabel('Snapshot', { exact: true })).toHaveValue('worker-1');
  await p.getByLabel('Name', { exact: true }).fill('clone');
  await p.getByLabel('Public keys').fill(KEY);
  await p.getByRole('button', { name: 'Create VM' }).click();
  await ready();
  const vms = (await (await page.request.get('/api/v1/resources?kind=vm')).json()).items;
  expect(vms.map((v: { spec: { image: string } }) => v.spec.image).sort()).toEqual(['debian-12', 'snapshot/worker-1']);

  // Clean up, VMs first: their disk can't go while attached.
  for (const [label, name, kind] of [[/^VMs/, 'clone', 'VM'], [/^VMs/, 'worker', 'VM'], [/^Snapshots/, 'worker-1', 'snapshot'], [/^Volumes/, 'data', 'volume']] as const) {
    await sidebar().getByRole('link', { name: label }).click();
    await page.getByRole('region', { name: / list$/ }).getByRole('link', { name: new RegExp(`^${name}`) }).click();
    await page.getByRole('button', { name: 'Delete' }).click();
    const dialog = page.getByRole('alertdialog');
    await dialog.getByLabel(/Type/).fill(name);
    await dialog.getByRole('button', { name: `Delete ${kind}` }).click();
    await expect(page.getByRole('heading', { name, exact: true })).toHaveCount(0, { timeout: 20_000 });
  }
});

test('queues, topics, a MySQL database and email (CON-37 – CON-39, CON-43)', async () => {
  const summary = () => page.getByRole('group', { name: 'Summary' });
  const ready = () => expect(summary().getByText('Ready')).toBeVisible({ timeout: 20_000 });
  const open = async (label: RegExp, kind: string) => {
    await sidebar().getByRole('link', { name: label }).click();
    await page.getByRole('button', { name: `New ${kind}` }).first().click();
    return page.getByRole('dialog', { name: `New ${kind}` });
  };

  let p = await open(/^Databases/, 'database');
  await p.getByLabel('Name', { exact: true }).fill('legacy');
  await p.getByRole('radio', { name: /MySQL/ }).check();
  await expect(p.getByLabel('MySQL version')).toHaveValue('8.4');
  await p.getByRole('button', { name: 'Create database' }).click();
  await ready();
  await expect(page.getByText(/^mysql:\/\/legacy:<password>@/)).toBeVisible();

  p = await open(/^Queues/, 'queue');
  await p.getByLabel('Name', { exact: true }).fill('emails');
  await p.getByRole('button', { name: 'Create queue' }).click();
  await ready();

  // A topic fans out to the queue; the queue's Messages tab receives and deletes (CON-38, CON-39).
  p = await open(/^Topics/, 'topic');
  await p.getByLabel('Name', { exact: true }).fill('orders');
  await p.getByRole('button', { name: 'Add subscription' }).click();
  await p.getByLabel('Queue').selectOption('emails');
  await p.getByRole('button', { name: 'Create topic' }).click();
  await ready();
  await page.getByRole('tab', { name: 'Deliveries' }).click();
  await page.getByLabel('Message').fill('order 1');
  await page.getByRole('button', { name: 'Publish' }).click();
  await expect(page.getByText('queue/emails')).toBeVisible();

  await sidebar().getByRole('link', { name: /^Queues/ }).click();
  await page.getByRole('region', { name: / list$/ }).getByRole('link', { name: /^emails/ }).click();
  await page.getByRole('tab', { name: 'Messages' }).click();
  await expect(page.getByText('1 waiting')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('button', { name: 'Receive up to 10' }).click();
  const received = page.getByRole('table', { name: 'Received messages' });
  await expect(received).toContainText('order 1');
  await received.getByRole('button', { name: 'Delete' }).click();
  await expect(received).toHaveCount(0);

  // Email: a test message is kept and opens (CON-43).
  p = await open(/^Email/, 'email service');
  await p.getByLabel('Name', { exact: true }).fill('shop-mail');
  await p.getByLabel('Domain').fill('example.com');
  await p.getByRole('button', { name: 'Create email service' }).click();
  await ready();
  await page.getByRole('tab', { name: 'Messages' }).click();
  await page.getByRole('button', { name: 'Send a test message' }).click();
  const drawer = page.getByRole('dialog', { name: 'Send a test message' });
  await drawer.getByLabel('To').fill('a@b.test');
  await drawer.getByRole('button', { name: 'Send' }).click();
  await page.getByRole('button', { name: 'A test from EnclaveStack' }).click();
  await expect(page.getByRole('dialog', { name: 'A test from EnclaveStack' })).toContainText('Hello from EnclaveStack.');
  await page.keyboard.press('Escape');

  for (const [label, name, kind] of [[/^Topics/, 'orders', 'topic'], [/^Queues/, 'emails', 'queue'], [/^Email/, 'shop-mail', 'email service'], [/^Databases/, 'legacy', 'database']] as const) {
    await sidebar().getByRole('link', { name: label }).click();
    await page.getByRole('region', { name: / list$/ }).getByRole('link', { name: new RegExp(`^${name}`) }).click();
    await page.getByRole('button', { name: 'Delete' }).click();
    const dialog = page.getByRole('alertdialog');
    await dialog.getByLabel(/Type/).fill(name);
    await dialog.getByRole('button', { name: `Delete ${kind}` }).click();
    await expect(page.getByRole('heading', { name, exact: true })).toHaveCount(0, { timeout: 20_000 });
  }
});

test('projects keep names apart; the switcher scopes lists and creates (CON-45)', async () => {
  await sidebar().getByRole('link', { name: 'Projects' }).click();
  await page.getByRole('button', { name: 'New project' }).click();
  const panel = page.getByRole('dialog', { name: 'New project' });
  await panel.getByLabel('Name', { exact: true }).fill('shop');
  await panel.getByLabel('Description').fill('the shop');
  await panel.getByRole('button', { name: 'Create project' }).click();
  await expect(page.getByRole('cell', { name: 'shop', exact: true })).toBeVisible();
  await page.getByRole('button', { name: /^Project:/ }).click();
  await page.getByRole('option', { name: 'shop', exact: true }).click();
  await sidebar().getByRole('link', { name: /^Secrets/ }).click();
  await expect(page).toHaveURL(/\?project=shop/);
  await page.getByRole('button', { name: 'New secret' }).first().click();
  const sp = page.getByRole('dialog', { name: 'New secret' });
  await expect(sp.getByText('shop', { exact: true })).toBeVisible();
  await sp.getByLabel('Name', { exact: true }).fill('stripe-key');
  await sp.getByLabel('Value', { exact: true }).fill('sk_shop');
  await sp.getByRole('button', { name: 'Create secret' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  // The same name lives in default and in shop (ADR-035).
  const items = (await (await page.request.get('/api/v1/resources?kind=secret&name=stripe-key')).json()).items as { project: string }[];
  expect(items.map((r) => r.project).sort()).toEqual(['default', 'shop']);
  await page.getByRole('button', { name: /^Project:/ }).click();
  await page.getByRole('option', { name: 'All projects', exact: true }).click();
});

test('a project is paused, marked live, stopped and started (CON-94)', async () => {
  await sidebar().getByRole('link', { name: 'Projects' }).click();
  const row = page.getByRole('row').filter({ has: page.getByText('shop', { exact: true }) });
  await expect(row.getByText('Running')).toBeVisible();
  await page.getByRole('button', { name: 'Pause shop' }).click();
  await page.getByRole('alertdialog', { name: 'Pause shop?' }).getByRole('button', { name: 'Pause project' }).click();
  await expect(row.getByText('Paused')).toBeVisible({ timeout: 20_000 });
  await row.getByRole('button', { name: 'Edit' }).click();
  const drawer = page.getByRole('dialog', { name: 'Edit shop' });
  await drawer.getByRole('checkbox', { name: /^Live/ }).check();
  await drawer.getByRole('button', { name: 'Save' }).click();
  await expect(row.getByText('Live', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Stop shop' }).click();
  const ask = page.getByRole('alertdialog', { name: 'Stop shop?' });
  await expect(ask.getByText(/This is the live project/)).toBeVisible();
  await ask.getByRole('button', { name: 'Stop project' }).click();
  await expect(row.getByText('Stopped')).toBeVisible({ timeout: 20_000 });
  if (process.env.ES_E2E_SHOTS) await page.screenshot({ path: `${process.env.ES_E2E_SHOTS}/projects.png` });
  await page.getByRole('button', { name: 'Start shop' }).click();
  await expect(row.getByText('Running')).toBeVisible({ timeout: 20_000 });
});

test('monitoring: metrics of an app, the machine dashboard, a channel and an alert (CON-49 – CON-51)', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await page.getByRole('tab', { name: 'Metrics' }).click();
  await expect(page.getByRole('tab', { name: '1h' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByText('CPU', { exact: true }).first()).toBeVisible();
  await sidebar().getByRole('link', { name: /^Monitoring/ }).click();
  await page.getByRole('region', { name: 'Monitoring list' }).getByRole('link', { name: 'This machine' }).click();
  await expect(page.getByRole('heading', { name: 'This machine' })).toBeVisible();
  await expect(page.getByText('Disk free', { exact: true }).first()).toBeVisible();

  await sidebar().getByRole('link', { name: /^Channels/ }).click();
  await page.getByRole('button', { name: 'New channel' }).first().click();
  const cp = page.getByRole('dialog', { name: 'New channel' });
  await cp.getByLabel('Name', { exact: true }).fill('ops');
  await cp.getByLabel('URL', { exact: true }).fill('http://127.0.0.1:9/hook');
  await cp.getByRole('button', { name: 'Create channel' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await page.getByRole('button', { name: 'Send a test' }).click();
  await expect(page.getByRole('status').filter({ hasText: /127\.0\.0\.1:9/ })).toBeVisible({ timeout: 20_000 });

  await sidebar().getByRole('link', { name: /^Alerts/ }).click();
  await page.getByRole('button', { name: 'New alert' }).first().click();
  const ap = page.getByRole('dialog', { name: 'New alert' });
  await ap.getByLabel('Name', { exact: true }).fill('disk-full');
  await ap.getByRole('button', { name: 'Disk nearly full' }).click();
  await ap.getByRole('checkbox', { name: 'ops' }).check();
  await ap.getByRole('button', { name: 'Create alert' }).click();
  await expect(page.getByRole('group', { name: 'Summary' }).getByText('Ready')).toBeVisible({ timeout: 20_000 });
  await expect(page.getByText(/When Disk full of this machine is above 90 % for 5 minutes, notify ops/)).toBeVisible();
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await dialog.getByLabel(/Type/).fill('disk-full');
  await dialog.getByRole('button', { name: 'Delete alert' }).click();
  await expect(page.getByText('No alerts yet.')).toBeVisible({ timeout: 20_000 });
});

test('invite a viewer who joins from the link and can only look (CON-46, CON-48)', async ({ browser }) => {
  await sidebar().getByRole('link', { name: 'People' }).click();
  await page.getByRole('button', { name: 'Invite someone' }).click();
  const panel = page.getByRole('dialog', { name: 'Invite someone' });
  await panel.getByLabel('Email').fill('viewer@example.com');
  await panel.getByRole('radio', { name: /^Viewer/ }).check();
  await panel.getByRole('button', { name: 'Invite and show the link' }).click();
  const link = (await page.getByRole('status', { name: 'Link to send' }).getByLabel('Link', { exact: true }).textContent())!.trim();
  expect(link).toMatch(/\/invite\?code=/);
  await page.getByRole('button', { name: 'Done' }).click();

  const other = await browser.newPage();
  await other.goto(link);
  await expect(other.getByRole('heading', { name: 'Join this machine' })).toBeVisible();
  await expect(other.getByLabel('Email', { exact: true })).toHaveValue('viewer@example.com');
  await other.getByLabel('Password', { exact: true }).fill('viewer-password-1');
  await other.getByLabel('The same password again').fill('viewer-password-1');
  await other.getByRole('button', { name: 'Join' }).click();
  await expect(other.getByRole('group', { name: 'Overview' })).toBeVisible();
  await expect(other.getByRole('link', { name: 'New app' })).toHaveCount(0);
  await other.getByRole('complementary', { name: 'Console navigation' }).getByRole('link', { name: /^Apps/ }).click();
  await expect(other.getByRole('region', { name: 'Apps list' })).toBeVisible();
  await expect(other.getByText('View only').first()).toBeVisible();
  await expect(other.getByRole('button', { name: 'New app' })).toHaveCount(0);
  expect((await other.request.post('/api/v1/resources', { data: { kind: 'secret', name: 'nope', spec: { value: 'x' } }, headers: { 'X-Enclave-CSRF': '1' } })).status()).toBe(403);
  await other.close();

  await page.reload();
  await expect(page.getByRole('row', { name: /viewer@example\.com/ }).getByText('Active')).toBeVisible({ timeout: 10_000 });
  await sidebar().getByRole('link', { name: 'Audit log' }).click();
  await expect(page.getByText('user_invited').first()).toBeVisible();
});

test('delete the app with the typed name', async () => {
  await sidebar().getByRole('link', { name: /^Apps/ }).click();
  await page.getByRole('link', { name: /web/ }).click();
  await page.getByRole('button', { name: 'Delete' }).click();
  const dialog = page.getByRole('alertdialog');
  await expect(dialog.getByRole('button', { name: 'Delete app' })).toBeDisabled();
  await dialog.getByLabel(/Type/).fill('web');
  await dialog.getByRole('button', { name: 'Delete app' }).click();
  await expect(page.getByText('No apps yet.')).toBeVisible({ timeout: 20_000 });
});

test('API tokens work for code and stop working when revoked', async ({ playwright }) => {
  await sidebar().getByRole('link', { name: 'API tokens' }).click();
  await page.getByLabel('Name', { exact: true }).fill('ci');
  await page.getByRole('button', { name: 'Create token' }).click();
  const token = (await page.getByRole('status', { name: 'New token' }).getByLabel('Token', { exact: true }).textContent())!.trim();
  expect(token).toMatch(/^es_pat_/);
  const cli = await playwright.request.newContext({ baseURL: page.url().split('/settings')[0], extraHTTPHeaders: { Authorization: `Bearer ${token}` } });
  expect((await cli.get('/api/v1/machine')).status()).toBe(200);
  await page.getByLabel("I've copied it").check();
  await page.getByRole('button', { name: 'Done' }).click();
  const row = page.getByRole('row', { name: /ci/ });
  await row.getByRole('button', { name: 'Revoke' }).click();
  await page.getByRole('alertdialog').getByRole('button', { name: 'Revoke token' }).click();
  await expect(row).toHaveCount(0);
  expect((await cli.get('/api/v1/machine')).status()).toBe(401);
  await cli.dispose();
});

test('sign out and back in', async () => {
  await page.getByRole('button', { name: 'Sign out' }).click();
  await expect(page.getByRole('heading', { name: 'Sign in to the console' })).toBeVisible();
  await page.getByLabel('Email', { exact: true }).fill(ADMIN.email);
  await page.getByLabel('Password', { exact: true }).fill('wrong-password-x');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('alert')).toContainText("don't match");
  await page.getByLabel('Password', { exact: true }).fill(ADMIN.password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  // CON-03: back to the page that was open when the session ended.
  await expect(page.getByRole('heading', { name: 'API tokens' })).toBeVisible();
});
