import { Checkbox, describedBy, Field, Input } from '@enclavestack/ui';
import type { ContainerLimits } from '../api/types';
import { RULES } from '../api/generated';

// What a container may use and do (CON-95): the CPU limit and Docker's default permissions.

export interface Limits {
  cpus: string;
  dockerPermissions: boolean;
}

export function limitsFrom(l: ContainerLimits): Limits {
  return { cpus: l.cpus ? String(l.cpus) : '', dockerPermissions: l.dockerPermissions ?? false };
}

/** Text that isn't a number becomes -1, which the rules refuse. */
export function limitsOf(l: Limits): ContainerLimits {
  const cpus = Number(l.cpus.trim().replace(',', '.') || 0);
  return { ...(cpus === 0 ? {} : { cpus: Number.isNaN(cpus) ? -1 : cpus }), ...(l.dockerPermissions ? { dockerPermissions: true } : {}) };
}

interface Props {
  value: Limits;
  onChange: (l: Limits) => void;
}

export function CPUField({ value, onChange, onBlur, error }: Props & { onBlur?: () => void; error?: string | undefined }) {
  return (
    <Field id="f-cpus" label="CPU limit" hint={`Processors, ${RULES.cpusMin}–${RULES.cpusMax}. Empty: no limit.`} error={error}>
      <Input id="f-cpus" inputMode="decimal" value={value.cpus} onChange={(e) => onChange({ ...value, cpus: e.target.value })} onBlur={onBlur}
        aria-invalid={Boolean(error)} aria-describedby={describedBy('f-cpus', error, true)} />
    </Field>
  );
}

export function PermissionsField({ value, onChange }: Props) {
  return (
    <Checkbox label="Keep Docker's default permissions (only for an image that uses sudo)" checked={value.dockerPermissions}
      onChange={(e) => onChange({ ...value, dockerPermissions: e.target.checked })} />
  );
}
