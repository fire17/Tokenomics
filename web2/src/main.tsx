import { render } from 'preact';
import { effect } from '@preact/signals';
import { Shell } from './shell.js';
import { theme } from './store.js';
// Reuse the v1 supported-browser floor (VAL-UI-010) — same engine gate, no copy.
import { isSupported, upgradeNoticeHTML } from '../../web/src/browserfloor.js';
import './styles/tokens.css';
import './styles/app.css';

// Apply the chosen theme (or clear it to follow the OS) to <html data-theme>.
// A signal effect keeps it in sync when the user toggles it later.
effect(() => {
  const el = document.documentElement;
  if (theme.value) el.dataset.theme = theme.value;
  else delete el.dataset.theme;
});

const root = document.getElementById('app');
if (root) {
  if (!isSupported()) {
    root.innerHTML = upgradeNoticeHTML();
  } else {
    render(<Shell />, root);
  }
}
