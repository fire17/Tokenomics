import { h, render } from 'preact';
import { App } from './app.jsx';

const root = document.getElementById('app');
if (root) {
  render(h(App, {}), root);
}
