import { ON_DEMAND_KINDS, SERVICE_KINDS, type ServiceState } from '../api/generated';
import type { Kind, Resource } from '../api/types';

// What counts as running (L2-019 SVC-*, L3-002 §21.1): the same rule as pkg/api ServiceState.

const has = (kinds: readonly Kind[], k: Kind) => kinds.includes(k);

/** Has a program of its own that stays on; settings like secrets and networks don't. */
export const isService = (r: Pick<Resource, 'kind'>) => has(SERVICE_KINDS, r.kind);

/** Runs when something asks for it. */
export const isOnDemand = (r: Pick<Resource, 'kind'>) => has(ON_DEMAND_KINDS, r.kind);

export function serviceState(r: Pick<Resource, 'kind' | 'status' | 'outputs'>): ServiceState {
  switch (r.status.phase) {
    case 'failed': return 'failed';
    case 'stopped': return 'stopped';
    case 'ready': return r.kind === 'vm' && typeof r.outputs.power === 'string' && r.outputs.power !== 'running' ? 'stopped' : 'running';
    default: return 'changing';
  }
}

export function countServices(resources: Resource[]): Record<ServiceState, number> & { total: number } {
  const n = { running: 0, stopped: 0, changing: 0, failed: 0, total: 0 };
  for (const r of resources) {
    if (!isService(r)) continue;
    n[serviceState(r)]++;
    n.total++;
  }
  return n;
}
