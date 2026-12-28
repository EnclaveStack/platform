import { Alert, Button, buttonClass, Card, EmptyState, Icons, Inline, Page, PageHeader, Row, Rows, Skeleton, Stack, Table, Text } from '@enclavestack/ui';
import { Link } from 'react-router';
import { useApi } from '../api/context';
import type { ConnectionUse } from '../api/generated';
import type { Connection } from '../api/types';
import { PhaseDot } from '../components/StatusBadge';
import { useProject } from '../lib/project';
import { sectionByKind } from '../lib/sections';
import { useLoad } from '../lib/useLoad';
import { usePolling } from '../lib/usePolling';

// Outside providers in use (CON-101, L2.5-002 §24).

const USE: Record<ConnectionUse, string> = {
  files: 'Files', backups: 'Backups', dns: 'DNS', 'public-access': 'Public access', email: 'Sending email', secrets: 'Secrets',
  alerts: 'Alerts', logs: 'Logs', images: 'Container images', code: 'Code', 'app-service': 'Used by your apps',
};

/** What can be connected, and the page whose form does it. */
const CONNECT: { to: string; label: string; text: string }[] = [
  { to: '/buckets?new=1', label: 'Storage', text: 'A bucket at AWS S3, Cloudflare R2 or any S3 service.' },
  { to: '/zones?new=1', label: 'DNS', text: 'A zone at Cloudflare or Route 53.' },
  { to: '/tunnels?new=1', label: 'Public access', text: 'Cloudflare, Tailscale, ngrok or a server you rent.' },
  { to: '/email?new=1', label: 'Email', text: 'A provider that delivers what your apps send.' },
  { to: '/secret-stores?new=1', label: 'Secret stores', text: 'Vault, 1Password, AWS, Doppler or Infisical.' },
  { to: '/channels?new=1', label: 'Alerts', text: 'Slack, Discord, Telegram or a webhook.' },
  { to: '/log-exports?new=1', label: 'Logs', text: 'Grafana Loki, OpenTelemetry, S3 or an HTTP address.' },
  { to: '/catalogue?category=connections', label: 'Services for your apps', text: 'Supabase, Neon, Firebase, Auth0, Clerk or Sentry.' },
];

const SHOWN = 4;

export function byProvider(items: Connection[]): { provider: string; title: string; items: Connection[] }[] {
  const out = new Map<string, { provider: string; title: string; items: Connection[] }>();
  for (const c of items) {
    const p = out.get(c.provider) ?? { provider: c.provider, title: c.title, items: [] };
    p.items.push(c);
    out.set(c.provider, p);
  }
  return [...out.values()];
}

export function ConnectionsPage() {
  const api = useApi();
  const { project, allowed } = useProject();
  const list = useLoad(`connections:${project}`, () => api.listConnections(project || undefined));
  usePolling(true, 10_000, list.reload);
  const providers = byProvider(list.data ?? []);

  return (
    <Page>
      <PageHeader label="Connections" title="Connections"
        lede={`Providers outside EnclaveStack that ${project ? `${project} uses` : 'your projects use'}: what for, and which secret has the keys.`} />
      {list.error && (
        <Alert>
          <Inline justify="between">
            <span>{list.error.message}</span>
            <Button size="sm" onClick={list.reload}>Retry</Button>
          </Inline>
        </Alert>
      )}
      <Stack gap={4}>
        {!list.data ? !list.error && <Skeleton shape="block" /> : providers.length === 0 ? (
          <EmptyState icon={<Icons.Globe />} title="Nothing outside is connected">
            {project ? `Everything ${project} uses runs on your own machines.` : 'Everything you use runs on your own machines.'}
          </EmptyState>
        ) : providers.map((p) => (
          <Card key={p.provider} as="section" title={p.title}>
            <Table values aria-label={p.title}>
              <thead>
                <tr>
                  <th scope="col">For</th><th scope="col">Where</th><th scope="col">Used by</th><th scope="col">Keys in the secret</th>
                  {!project && <th scope="col">Project</th>}
                </tr>
              </thead>
              <tbody>
                {p.items.map((c) => (
                  <tr key={`${c.project}/${c.use}/${c.target}/${c.credentialsSecret}`}>
                    <td><Text weight="semibold">{USE[c.use]}</Text></td>
                    <td><Text mono size="sm">{c.target || '—'}</Text></td>
                    <td>
                      <Inline gap={3} wrap>
                        {c.resources.slice(0, SHOWN).map((r) => (
                          <Inline key={r.id} gap={1}>
                            <PhaseDot phase={r.phase} />
                            <Link to={`/${sectionByKind(r.kind).slug}/${encodeURIComponent(r.id)}`}>{r.name}</Link>
                          </Inline>
                        ))}
                        {c.resources.length > SHOWN && <Text size="sm" tone="subtle">and {c.resources.length - SHOWN} more</Text>}
                      </Inline>
                    </td>
                    <td><Text mono size="sm">{c.credentialsSecret || '—'}</Text></td>
                    {!project && <td><Text tone="muted">{c.project}</Text></td>}
                  </tr>
                ))}
              </tbody>
            </Table>
          </Card>
        ))}
        {list.data && allowed('editor') && (
          <Card as="section" title={providers.length ? 'Connect something else' : 'What you can connect'}>
            <Rows>
              {CONNECT.map((c) => (
                <Row key={c.label}>
                  <Stack gap={0} grow>
                    <Text weight="semibold">{c.label}</Text>
                    <Text size="sm" tone="subtle">{c.text}</Text>
                  </Stack>
                  <Link to={c.to} className={buttonClass({ size: 'sm' })} aria-label={`Connect: ${c.label}`}>Connect</Link>
                </Row>
              ))}
            </Rows>
          </Card>
        )}
        <Text size="sm" tone="subtle">This lists what is set up here. An app that reaches a provider by itself, through its environment, isn't listed.</Text>
      </Stack>
    </Page>
  );
}
