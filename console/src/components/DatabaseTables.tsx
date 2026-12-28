import { Alert, Button, Card, ConfirmDialog, EmptyState, Field, Icons, IconButton, Inline, Input, Select, Skeleton, Stack, Table, Text } from '@enclavestack/ui';
import { useState, type FormEvent } from 'react';
import { useApi } from '../api/context';
import { ROWS, type FilterOp } from '../api/generated';
import { ApiError, type Resource, type RowFilter, type TableInfo } from '../api/types';
import { formatBytes } from '../lib/format';
import { useLoad } from '../lib/useLoad';

// A PostgreSQL database's tables (CON-100, L2.5-002 §24). It only reads.

const errorText = (e: Error) => (e instanceof ApiError ? [e.message, ...e.details.map((d) => d.message)].join(' ') : 'That did not work. Try again.');
const fullName = (t: { schema: string; name: string }) => (t.schema === 'public' ? t.name : `${t.schema}.${t.name}`);
const OPS: Record<FilterOp, string> = { equals: 'is', contains: 'contains', empty: 'is empty', 'not-empty': 'is not empty' };
const takesValue = (op: FilterOp) => op === 'equals' || op === 'contains';

function Problem({ error, onRetry }: { error: Error; onRetry: () => void }) {
  return (
    <Alert role="alert">
      <Inline justify="between">
        <span>{errorText(error)}</span>
        <Button size="sm" onClick={onRetry}>Retry</Button>
      </Inline>
    </Alert>
  );
}

export function DatabaseTables({ database, canEdit }: { database: Resource; canEdit: boolean }) {
  const [open, setOpen] = useState<TableInfo | null>(null);
  if (!canEdit) return <Card><Text tone="muted">Only editors can open a database's tables.</Text></Card>;
  if (database.status.phase !== 'ready') {
    return (
      <Card>
        <Text tone="muted">
          {database.status.phase === 'stopped' ? 'This database is off. Start its project to look at its tables.' : 'The tables show here once the database is ready.'}
        </Text>
      </Card>
    );
  }
  return open ? <TableRows key={fullName(open)} database={database} table={open} onBack={() => setOpen(null)} /> : <TableNames database={database} onOpen={setOpen} />;
}

function TableNames({ database, onOpen }: { database: Resource; onOpen: (t: TableInfo) => void }) {
  const api = useApi();
  const [query, setQuery] = useState('');
  const list = useLoad(`tables:${database.id}`, () => api.listTables(database.id));
  if (list.error) return <Problem error={list.error} onRetry={list.reload} />;
  if (!list.data) return <Skeleton shape="block" />;
  if (list.data.items.length === 0) {
    return <EmptyState icon={<Icons.Database />} title="No tables yet">Tables show here once your app, or a program of yours, has made them.</EmptyState>;
  }
  const items = list.data.items.filter((t) => fullName(t).toLowerCase().includes(query.trim().toLowerCase()));
  return (
    <Stack gap={4}>
      <Text size="sm" tone="muted">Look, but not change: EnclaveStack only reads your tables. Who opens which one is in the audit log.</Text>
      <Inline gap={2} justify="between">
        <Input type="search" sunk aria-label="Search tables" placeholder="Search tables…" value={query} onChange={(e) => setQuery(e.target.value)} />
        <Button size="sm" variant="ghost" icon={<Icons.RefreshCw />} onClick={list.reload}>Refresh</Button>
      </Inline>
      {items.length === 0 ? <Text tone="muted">No table has “{query.trim()}” in its name.</Text> : (
        <Card padding="flush">
          <Table values aria-label="Tables">
            <thead><tr><th scope="col">Name</th><th scope="col">Kind</th><th scope="col">Rows</th><th scope="col">Size</th></tr></thead>
            <tbody>
              {items.map((t) => (
                <tr key={`${t.schema}.${t.name}`}>
                  <td><Button size="sm" variant="ghost" onClick={() => onOpen(t)}>{fullName(t)}</Button></td>
                  <td><Text tone="muted">{t.type}</Text></td>
                  <td><Text tone="muted">{t.rows === null ? '—' : `about ${t.rows.toLocaleString()}`}</Text></td>
                  <td><Text tone="muted">{t.type === 'view' || t.type === 'foreign table' ? '—' : formatBytes(t.sizeBytes)}</Text></td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      )}
    </Stack>
  );
}

function TableRows({ database, table, onBack }: { database: Resource; table: TableInfo; onBack: () => void }) {
  const api = useApi();
  const [offset, setOffset] = useState(0);
  const [sort, setSort] = useState<{ column: string; descending: boolean } | null>(null);
  const [filter, setFilter] = useState<RowFilter | null>(null);
  const [show, setShow] = useState<string[]>([]);
  const [asking, setAsking] = useState<string | null>(null);
  const query = {
    schema: table.schema, table: table.name, limit: ROWS.default, offset,
    ...(sort ? { sort: sort.column, descending: sort.descending } : {}), ...(filter ? { filter } : {}), ...(show.length ? { show } : {}),
  };
  const page = useLoad(`rows:${database.id}:${JSON.stringify(query)}`, () => api.readRows(database.id, query));
  // The columns stay while another page loads, so the filter and the heads don't jump.
  const [columns, setColumns] = useState(page.data?.columns);
  if (page.data && page.data.columns !== columns) setColumns(page.data.columns);
  const cut = new Set(page.data?.cut.map(([r, c]) => `${r}:${c}`));
  const rows = page.data?.rows;

  const hide = (name: string) => {
    setShow(show.filter((c) => c !== name));
    // What is hidden can't be sorted or filtered by.
    if (sort?.column === name) setSort(null);
    if (filter?.column === name) setFilter(null);
    setOffset(0);
  };

  return (
    <Stack gap={4}>
      <Inline gap={2} wrap justify="between">
        <Inline gap={2} wrap>
          <Button size="sm" variant="ghost" icon={<Icons.ChevronLeft />} onClick={onBack}>All tables</Button>
          <Text mono weight="semibold">{fullName(table)}</Text>
        </Inline>
        <Button size="sm" variant="ghost" icon={<Icons.RefreshCw />} onClick={page.reload}>Refresh</Button>
      </Inline>
      {columns && (
        <FilterForm columns={columns.filter((c) => !c.hidden).map((c) => c.name)} active={filter !== null}
          onApply={(f) => { setFilter(f); setOffset(0); }} />
      )}
      {page.error && <Problem error={page.error} onRetry={page.reload} />}
      {!page.data && !page.error && <Skeleton shape="block" />}
      {columns && rows && (
        <Card padding="flush">
          <Table values aria-label={`Rows of ${fullName(table)}`}>
            <thead>
              <tr>
                {columns.map((c) => {
                  const by = sort?.column === c.name ? sort : null;
                  return (
                    <th key={c.name} scope="col" title={c.type} aria-sort={by ? (by.descending ? 'descending' : 'ascending') : undefined}>
                      <Inline gap={1}>
                        {c.primaryKey && <Icons.KeyRound aria-label="Primary key" size={14} />}
                        {c.hidden ? <Text mono size="sm">{c.name}</Text> : (
                          <Button size="sm" variant="ghost" onClick={() => { setSort({ column: c.name, descending: by !== null && !by.descending }); setOffset(0); }}>
                            {c.name}{by && (by.descending ? <Icons.ChevronDown aria-hidden="true" /> : <Icons.ChevronUp aria-hidden="true" />)}
                          </Button>
                        )}
                        {c.hidden && <IconButton size="sm" variant="ghost" label={`Show ${c.name}`} icon={<Icons.Eye />} onClick={() => setAsking(c.name)} />}
                        {show.includes(c.name) && <IconButton size="sm" variant="ghost" label={`Hide ${c.name}`} icon={<Icons.EyeOff />} onClick={() => hide(c.name)} />}
                      </Inline>
                    </th>
                  );
                })}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, i) => (
                <tr key={offset + i}>
                  {row.map((v, j) => (
                    <td key={columns[j]?.name ?? j}>
                      {v === null ? <Text size="sm" tone="subtle">empty</Text>
                        : columns[j]?.hidden ? <Text size="sm" tone="subtle" aria-label="hidden">••••</Text>
                          : <Text mono size="sm" title={v}>{v.length > 80 ? `${v.slice(0, 80)}…` : v}{v.length <= 80 && cut.has(`${i}:${j}`) && '…'}</Text>}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </Table>
          {rows.length === 0 && <Inline justify="center"><Text tone="muted">{filter ? 'No row matches this filter.' : offset ? 'There are no more rows.' : 'This table has no rows.'}</Text></Inline>}
        </Card>
      )}
      <Inline gap={2} justify="between">
        <Text size="sm" tone="subtle" role="status">{rows?.length ? `Rows ${(offset + 1).toLocaleString()} – ${(offset + rows.length).toLocaleString()}` : ''}</Text>
        <Inline gap={2}>
          <Button size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - ROWS.default))}>Previous</Button>
          <Button size="sm" disabled={!page.data?.more} onClick={() => setOffset(offset + ROWS.default)}>Next</Button>
        </Inline>
      </Inline>
      {asking && (
        <ConfirmDialog title={`Show ${asking}?`} confirmLabel="Show column"
          body={<>Its name says that it holds secrets, so its values stay in the database until you ask. The audit log records that you showed <Text mono>{asking}</Text> of {fullName(table)}.</>}
          onCancel={() => setAsking(null)}
          onConfirm={() => { setShow([...show, asking]); setAsking(null); }} />
      )}
    </Stack>
  );
}

function FilterForm({ columns, active, onApply }: { columns: string[]; active: boolean; onApply: (f: RowFilter | null) => void }) {
  const [chosen, setChosen] = useState('');
  const [op, setOp] = useState<FilterOp>('equals');
  const [value, setValue] = useState('');
  const column = columns.includes(chosen) ? chosen : columns[0]; // a column can be hidden again
  if (!column) return null;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onApply({ column, op, ...(takesValue(op) ? { value } : {}) });
  };
  return (
    <form onSubmit={submit} aria-label="Filter rows">
      <Inline gap={2} wrap align="end">
          <Field id="filter-column" label="Column">
            <Select id="filter-column" value={column} onChange={(e) => setChosen(e.target.value)}>{columns.map((c) => <option key={c}>{c}</option>)}</Select>
          </Field>
          <Field id="filter-op" label="Comparison">
            <Select id="filter-op" value={op} onChange={(e) => setOp(e.target.value as FilterOp)}>
              {(Object.keys(OPS) as FilterOp[]).map((o) => <option key={o} value={o}>{OPS[o]}</option>)}
            </Select>
          </Field>
          {takesValue(op) && (
            <Field id="filter-value" label="Text">
              <Input id="filter-value" value={value} onChange={(e) => setValue(e.target.value)} autoComplete="off" spellCheck={false} />
            </Field>
          )}
        <Button size="sm" type="submit" variant="dark" disabled={op === 'contains' && value === ''}>Apply</Button>
        {active && <Button size="sm" variant="ghost" onClick={() => { setValue(''); onApply(null); }}>Clear</Button>}
      </Inline>
    </form>
  );
}
