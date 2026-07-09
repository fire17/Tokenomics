// Global render error boundary (W-SPA-LOADERR): a thrown error in any routed
// view is caught here and shown as a tokenized error card with a reload action,
// never a blank screen. This is what contains the null-crash class (e.g. the
// /usage roll-up crash). console.error is preserved for diagnostics.
import { Component, type ComponentChildren } from 'preact';
import { t } from '../i18n.js';

interface Props {
  children: ComponentChildren;
}
interface State {
  error: Error | null;
}

export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error): void {
    console.error('SPA render error:', error);
  }

  render() {
    if (this.state.error) {
      return (
        <div class="error-boundary card" role="alert" data-error-boundary="1">
          <h2>{t('error.boundary-title')}</h2>
          <p class="muted">{t('error.boundary-body')}</p>
          <button
            class="btn btn-primary"
            data-action="error-reload"
            onClick={() => window.location.reload()}
          >
            {t('error.reload')}
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}
