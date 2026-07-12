import { render } from 'preact';
import { effect } from '@preact/signals';
import { Shell } from './shell.js';
import { theme, density } from './store.js';
// Reuse the v1 supported-browser floor (VAL-UI-010) — same engine gate, no copy.
import { isSupported, upgradeNoticeHTML } from '../../web/src/browserfloor.js';
import './styles/tokens.css';
import './styles/app.css';

// Apply the chosen theme (or clear it to follow the OS) to <html data-theme>, and
// the chosen density to <html data-density>. Signal effects keep both in sync as
// the user toggles them from the chrome.
effect(() => {
  const el = document.documentElement;
  if (theme.value) el.dataset.theme = theme.value;
  else delete el.dataset.theme;
});
effect(() => {
  document.documentElement.dataset.density = density.value;
});

const root = document.getElementById('app');
if (root) {
  if (!isSupported()) {
    root.innerHTML = upgradeNoticeHTML();
  } else {
    render(<Shell />, root);
  }
}
