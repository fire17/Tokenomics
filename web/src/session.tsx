import { h, createContext } from 'preact';
import { signal } from '@preact/signals';

export interface Session {
  subject: string;
  role: 'admin' | 'viewer';
  four_eyes: boolean;
  csrf: string;
}

export const sessionState = signal<Session | null>(null);

export function SessionProvider({ children }: { children: any }) {
  return (
    <div>
      {children}
    </div>
  );
}
