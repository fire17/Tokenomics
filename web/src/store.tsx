import { h } from 'preact';
import { signal, computed } from '@preact/signals';

export interface DevState {
  dev_id: string;
  name: string;
  hostname?: string;
  status: 'active' | 'revoked' | 'deprovisioned';
  multiplier_effective: number;
  version: string;
  build_id?: string;
}

export const devs = signal<Map<string, any>>(new Map());
export const aggregate = computed(() => ({
  multiplier: null,
  online: 0,
  drift: 0,
  pending: 0,
}));
export const freeze = signal({ active: false });

export function StoreProvider({ children }: { children: any }) {
  return (
    <div>
      {children}
    </div>
  );
}
