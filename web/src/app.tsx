import { h } from 'preact';
import { signal } from '@preact/signals';
import { Shell } from './shell.jsx';
import { Router } from './router.jsx';

// Global state signals
export const sessionState = signal(null);
export const loadingState = signal(true);
export const errorState = signal('');

export function App() {
  return (
    <Shell>
      <Router />
    </Shell>
  );
}
