import { Alert, Button, buttonClass, Card, EmptyState, Icons, Inline, Page, PageHeader, SegmentedTabs, Skeleton, Stack, TabPanel, StatRow, StatTile, Status, type StatusTone, Table, Text } from '@enclavestack/ui';
import { useState } from 'react';
import { Link } from 'react-router';
import { useApi } from '../api/context';
import type { ServiceState } from '../api/generated';
import type { Resource } from '../api/types';
import { SectionIcon } from '../components/SectionIcon';
import { inProgress } from '../components/StatusBadge';
import { useProject } from '../lib/project';
import { NAV_GROUPS, sectionByKind } from '../lib/sections';
import { countServices, isOnDemand, isService, serviceState } from '../lib/services';
import { useLoad } from '../lib/useLoad';
import { usePolling } from '../lib/usePolling';

// Running services (CON-99, L2.5-002 §24): what the overview's number counts, by category.

const LABEL: Record<ServiceState, string> = { running: 'Running', stopped: 'Stopped', changing: 'Changing', failed: 'Failed' };
const TONE: Record<ServiceState, StatusTone> = { running: 'ok', stopped: 'idle', changing: 'busy', failed: 'bad' };
type Filter = 'all' | ServiceState;
const FILTERS: { id: Filter; label: string }[] = [{ id: 'all', label: 'All' }, ...(['running', 'stopped', 'changing', 'failed'] as const).map((id) => ({ id, label: LABEL[id] }))];

function ServiceTable({ label, items, withProject, onDemand }: { label: string; items: Resource[]; withProject: boolean; onDemand?: boolean }) {
  return (
    <Table values aria-label={label}>
      <thead>
        <tr>
          <th scope="col">Name</th><th scope="col">Kind</th><th scope="col">State</th>
          {withProject && <th scope="col">Project</th>}
          <th scope="col">Machine</th>
        </tr>
      </thead>
      <tbody>
        {items.map((r) => {
          const state = serviceState(r);
          return (
            <tr key={r.id}>
              <td>
                <Inline gap={2}>
                  <SectionIcon kind={r.kind} />
                  <Link to={`/${sectionByKind(r.kind).slug}/${encodeURIComponent(r.id)}`}><Text weight="semibold">{r.name}</Text></Link>
                </Inline>
              </td>
              <td><Text tone="muted">{sectionByKind(r.kind).noun}</Text></td>
              <td><Status tone={TONE[state]}>{onDemand && state === 'running' ? 'On' : onDemand && state === 'stopped' ? 'Off' : LABEL[state]}</Status></td>
              {withProject && <td><Text tone="muted">{r.project}</Text></td>}
              <td><Text tone="muted">{typeof r.outputs.machine === 'string' && r.outputs.machine ? r.outputs.machine : '—'}</Text></td>
            </tr>
          );
        })}
      </tbody>
    </Table>
  );
}

export function RunningPage() {
  const api = useApi();
  const { project } = useProject();
  const [filter, setFilter] = useState<Filter>('all');
  const list = useLoad(`running:${project}`, () => api.listResources(undefined, project || undefined));
  const live = (list.data ?? []).filter((r) => r.status.phase !== 'deleting');
  usePolling(true, live.some((r) => inProgress(r.status.phase)) ? 1000 : 5000, list.reload);

  const n = countServices(live);
  const shown = live.filter((r) => filter === 'all' || serviceState(r) === filter).sort((a, b) => a.name.localeCompare(b.name));
  const groups = NAV_GROUPS.map((g) => ({ ...g, items: shown.filter((r) => isService(r) && (g.items as readonly string[]).includes(sectionByKind(r.kind).slug)) }))
    .filter((g) => g.items.length > 0);
  const onDemand = shown.filter(isOnDemand);
  const search = project ? `?project=${encodeURIComponent(project)}` : '';

  return (
    <Page>
      <PageHeader label="Running services" title="Running services"
        back={<Link to={`/${search}`} className={buttonClass({ variant: 'ghost', size: 'sm' })}><Icons.ChevronLeft /> Overview</Link>}
        lede={project ? `Everything in ${project} that has a program of its own.` : 'Everything that has a program of its own, in every project you can see.'} />
      {list.error && (
        <Alert>
          <Inline justify="between">
            <span>{list.error.message}</span>
            <Button size="sm" onClick={list.reload}>Retry</Button>
          </Inline>
        </Alert>
      )}
      <StatRow label="Services">
        <StatTile label="Running" icon={<Icons.Activity />} value={n.running} note={list.data ? `of ${n.total} services` : '…'} tone="ok" />
        <StatTile label="Stopped" icon={<Icons.CirclePause />} value={n.stopped} note="off on purpose" />
        <StatTile label="Need attention" icon={<Icons.CircleAlert />} value={n.failed} note="failed" tone={n.failed ? 'bad' : 'plain'} />
      </StatRow>
      <Stack gap={4}>
        <div><SegmentedTabs label="Show" tabs={FILTERS} selected={filter} onSelect={setFilter} idPrefix="running" /></div>
        <TabPanel idPrefix="running" id={filter}>
        {!list.data ? !list.error && <Skeleton shape="block" /> : groups.length === 0 && onDemand.length === 0 ? (
          <EmptyState icon={<Icons.Activity />} title={filter === 'all' ? 'No services yet' : `Nothing is ${LABEL[filter].toLowerCase()}`}>
            {filter === 'all' ? 'Apps, databases and the like show here once you make one.' : 'Choose All to see every service.'}
          </EmptyState>
        ) : (
          <Stack gap={4}>
            {groups.map((g) => (
              <Card key={g.id} as="section" title={g.heading}>
                <ServiceTable label={g.heading} items={g.items} withProject={!project} />
              </Card>
            ))}
            {onDemand.length > 0 && (
              <Card as="section" title="Runs when needed">
                <ServiceTable label="Runs when needed" items={onDemand} withProject={!project} onDemand />
              </Card>
            )}
          </Stack>
        )}
        </TabPanel>
        <Text size="sm" tone="subtle">Secrets, networks, buckets and other settings are ready without a program of their own, so they aren't counted here.</Text>
      </Stack>
    </Page>
  );
}
