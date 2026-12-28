import { Alert, Badge, Button, Card, Checkbox, ConfirmDialog, Drawer, Field, Form, Icons, Inline, Input, Page, PageHead, Stack, Status, type StatusTone, Table, Text, Textarea, useToast, VisuallyHidden } from '@enclavestack/ui';
import { useState, type FormEvent } from 'react';
import { useApi } from '../api/context';
import { RULES } from '../api/generated';
import { ApiError, type Project, type ProjectState } from '../api/types';
import { useProject } from '../lib/project';
import { formatAgo } from '../lib/format';
import { useLoad } from '../lib/useLoad';
import { usePolling } from '../lib/usePolling';
import { validateName } from '../lib/validation';

const STATE: Record<ProjectState, { word: string; tone: StatusTone }> = {
  running: { word: 'Running', tone: 'ok' }, paused: { word: 'Paused', tone: 'idle' }, stopped: { word: 'Stopped', tone: 'idle' },
};
const CHANGING: Record<ProjectState, string> = { running: 'Starting', paused: 'Pausing', stopped: 'Stopping' };
const TURN_OFF = {
  paused: { verb: 'Pause', body: 'Its apps, functions, jobs and VMs stop. Its databases and caches keep running, and all data is kept.' },
  stopped: { verb: 'Stop', body: 'Everything in it stops, its databases too. All data is kept.' },
} as const;

/** The state in words, what is still changing, and where its data came from (CON-94). */
function ProjectStateCell({ p }: { p: Project }) {
  return (
    <Stack gap={0}>
      <Status tone={p.settled ? STATE[p.state].tone : 'busy'}>{p.settled ? STATE[p.state].word : CHANGING[p.state]}</Status>
      {!p.settled && <Text size="xs" tone="subtle">Waiting for {p.waiting.slice(0, 3).join(', ')}{p.waiting.length > 3 ? ` and ${p.waiting.length - 3} more` : ''}</Text>}
      {p.copiedFrom && <Text size="xs" tone="subtle">Data from {p.copiedFrom}{p.copiedAt ? `, ${formatAgo(p.copiedAt)}` : ''}</Text>}
    </Stack>
  );
}

// Projects (CON-45, PRJ-*): machine admins create, describe and delete them. A project holds resources
// whose names only need to be unique inside it; `default` always exists.
export function ProjectsPage() {
  const api = useApi();
  const toast = useToast();
  const { project: current, setProject, projectsChanged } = useProject();
  const projects = useLoad('projects', () => api.listProjects());
  const [editing, setEditing] = useState<Project | 'new' | null>(null);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [live, setLive] = useState(false);
  const [turningOff, setTurningOff] = useState<{ p: Project; to: 'paused' | 'stopped' } | null>(null);
  const [deleting, setDeleting] = useState<Project | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [left, setLeft] = useState<string[]>([]);

  usePolling(Boolean(projects.data?.some((p) => !p.settled)), 1000, projects.reload);

  async function changeState(p: Project, state: ProjectState) {
    setBusy(true);
    try {
      await api.updateProject(p.name, { state });
      toast(`${CHANGING[state]} ${p.name}`);
    } catch (err) {
      toast(err instanceof ApiError ? err.message : 'That did not work. Try again.');
    } finally {
      setBusy(false);
      setTurningOff(null);
      projects.reload();
    }
  }

  function open(p: Project | 'new') {
    setEditing(p);
    setError(null);
    setName(p === 'new' ? '' : p.name);
    setDescription(p === 'new' ? '' : p.description);
    setLive(p !== 'new' && p.live);
  }

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!editing) return;
    if (editing === 'new') {
      const bad = validateName(name);
      if (bad) return setError(bad);
    }
    if ([...description].length > RULES.projectDescriptionMax) return setError('Use at most 280 characters.');
    setBusy(true);
    setError(null);
    try {
      if (editing === 'new') {
        await api.createProject(name, description);
        toast(`Created ${name}`);
        projectsChanged();
      } else {
        await api.updateProject(editing.name, { description, live });
        toast(`Saved ${editing.name}`);
      }
      setEditing(null);
      projects.reload();
    } catch (err) {
      setError(err instanceof ApiError ? (err.details[0]?.message ?? err.message) : 'That did not work. Try again.');
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!deleting) return;
    try {
      await api.deleteProject(deleting.name);
      toast(`Deleted ${deleting.name}`);
      if (current === deleting.name) setProject('');
      projectsChanged();
      setDeleting(null);
      projects.reload();
    } catch (err) {
      // A project with resources lists what's left (PRJ-05).
      setDeleteError(err instanceof ApiError ? err.message : 'That did not work. Try again.');
      setLeft(err instanceof ApiError ? err.details.map((d) => d.field) : []);
    }
  }

  return (
    <Page>
      <PageHead title="Projects" lede="Projects keep resources apart: each has its own names, people, private DNS and network. Pick one at the top of the sidebar to work in it." />
      <Card title="Projects" action={<Button variant="dark" icon={<Icons.Plus />} onClick={() => open('new')}>New project</Button>}>
        {projects.error && <Alert>{projects.error.message}</Alert>}
        <Table>
          <thead>
            <tr><th scope="col">Name</th><th scope="col">State</th><th scope="col">Description</th><th scope="col">Resources</th><th scope="col">Network</th><th scope="col">Created</th><th scope="col"><VisuallyHidden>Actions</VisuallyHidden></th></tr>
          </thead>
          <tbody>
            {projects.data?.map((p) => (
              <tr key={p.name}>
                <td><Inline gap={2}><Text weight="semibold" mono>{p.name}</Text>{p.live && <Badge tone="soft">Live</Badge>}</Inline></td>
                <td><ProjectStateCell p={p} /></td>
                <td><Text tone="muted">{p.description || '—'}</Text></td>
                <td><Text mono>{p.resources}</Text></td>
                <td><Text tone="muted">{p.isolated ? 'Its own' : 'Shared'}</Text></td>
                <td><Text tone="muted">{new Date(p.createdAt).toLocaleDateString()}</Text></td>
                <td>
                  <Inline gap={1} justify="end">
                    <Button size="sm" onClick={() => setProject(p.name)}>Open</Button>
                    {p.state !== 'running' && <Button size="sm" disabled={busy} aria-label={`Start ${p.name}`} onClick={() => void changeState(p, 'running')}>Start</Button>}
                    {p.state === 'running' && <Button size="sm" disabled={busy} aria-label={`Pause ${p.name}`} onClick={() => setTurningOff({ p, to: 'paused' })}>Pause</Button>}
                    {p.state !== 'stopped' && <Button size="sm" disabled={busy} aria-label={`Stop ${p.name}`} onClick={() => setTurningOff({ p, to: 'stopped' })}>Stop</Button>}
                    <Button size="sm" onClick={() => open(p)}>Edit</Button>
                    {p.name !== RULES.defaultProject && (
                      <Button size="sm" variant="danger-outline" onClick={() => { setDeleteError(null); setLeft([]); setDeleting(p); }}>Delete</Button>
                    )}
                  </Inline>
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>
      {editing && (
        <Drawer title={editing === 'new' ? 'New project' : `Edit ${editing.name}`} onClose={() => setEditing(null)}>
          <Form onSubmit={save} noValidate>
            {error && <Alert>{error}</Alert>}
            <Field id="project-name" label="Name" hint={editing === 'new' ? '3–40 lowercase letters, numbers or hyphens. It can’t change later.' : 'Names can’t change.'}>
              <Input id="project-name" mono value={name} readOnly={editing !== 'new'} onChange={(e) => setName(e.target.value)} autoComplete="off" spellCheck={false} placeholder="shop" />
            </Field>
            <Field id="project-description" label="Description" hint="Optional, up to 280 characters.">
              <Textarea id="project-description" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} />
            </Field>
            {editing !== 'new' && (
              <Checkbox checked={live} onChange={(e) => setLive(e.target.checked)} label="Live: it holds the real data. Nothing can be copied over it, its databases, files and volumes can’t be deleted, and its DNS names win." />
            )}
            <Button type="submit" variant="dark" size="lg" block disabled={busy}>{busy ? 'Saving…' : editing === 'new' ? 'Create project' : 'Save'}</Button>
          </Form>
        </Drawer>
      )}
      {turningOff && (
        <ConfirmDialog title={`${TURN_OFF[turningOff.to].verb} ${turningOff.p.name}?`} danger={turningOff.p.live} busy={busy} confirmLabel={`${TURN_OFF[turningOff.to].verb} project`}
          body={<p>{turningOff.p.live ? 'This is the live project: people can’t reach it while it is off. ' : ''}{TURN_OFF[turningOff.to].body}</p>}
          onCancel={() => setTurningOff(null)} onConfirm={() => void changeState(turningOff.p, turningOff.to)} />
      )}
      {deleting && (
        <ConfirmDialog title={`Delete ${deleting.name}?`} danger confirmLabel="Delete project" typeToConfirm={deleting.name}
          error={deleteError ? <Stack gap={1}><span>{deleteError}</span>{left.map((x) => <Text key={x} mono size="sm">{x}</Text>)}</Stack> : undefined}
          body={<p>Only an empty project can be deleted. People lose their roles in it.</p>} onCancel={() => setDeleting(null)} onConfirm={() => void remove()} />
      )}
    </Page>
  );
}
