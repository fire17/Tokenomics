import { render } from 'preact';
import { App } from './app.jsx';
import { isSupported, upgradeNoticeHTML } from './browserfloor.js';
import './styles.css';

const root = document.getElementById('app');
if (root) {
  // Supported-browser floor (VAL-UI-010): a below-floor engine gets ONLY the
  // upgrade notice — the app is never partially rendered behind it.
  if (!isSupported()) {
    root.innerHTML = upgradeNoticeHTML();
  } else {
    render(<App />, root);
  }
}
