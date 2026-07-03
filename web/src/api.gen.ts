// Auto-generated API types from OpenAPI schema
// DO NOT EDIT - run go generate to regenerate

// Session info after auth
export interface Session {
  subject: string;
  role: 'admin' | 'viewer';
  four_eyes: boolean;
  csrf: string;
}

// Device state from fleet API
export interface DevState {
  dev_id: string;
  name: string;
  hostname?: string;
  status: 'active' | 'revoked' | 'deprovisioned';
  consents: {
    scopes: string[];
    status: 'granted' | 'revoked' | 'pending' | 'purged';
  };
  multiplier_effective: number;
  version: string;
  build_id?: string;
  harnesses: { name: string; version: string; present: boolean }[];
  active_recs: string[];
  applied_rev?: string;
  desired_rev?: string;
  drift: boolean;
  apply_errors?: { rec_id: string; msg: string }[];
  tokens_30d?: number;
  last_report_at: string;
  last_error?: { rec_id: string; msg: string };
  snapshot?: Record<string, any>;
}

// Fleet page response
export interface FleetPage {
  devs: DevState[];
  next?: string;
  etag: string;
  generated_at: string;
}

// Config revision
export interface ConfigRev {
  id: string;
  rev: string;
  name: string;
  policy: Record<string, any>;
  created_by: string;
  created_at: string;
  is_org_default: boolean;
}

// Typed API client
class APIClient {
  private baseURL = '/v1';
  private csrf = '';
  private sessionPromise: Promise<Session | null> | null = null;

  constructor() {
    this.csrf = this.extractCSRFToken();
  }

  private extractCSRFToken(): string {
    const meta = document.querySelector('meta[name="csrf-token"]');
    return meta?.getAttribute('content') || '';
  }

  async getSession(): Promise<Session | null> {
    if (!this.sessionPromise) {
      this.sessionPromise = this.fetchSession();
    }
    return this.sessionPromise;
  }

  private async fetchSession(): Promise<Session | null> {
    try {
      const resp = await this.fetch('/me');
      if (resp.status === 401) return null;
      if (!resp.ok) throw new Error(resp.status + ': ' + resp.statusText);
      const session = await resp.json();
      this.csrf = session.csrf || this.csrf;
      return session;
    } catch (e) {
      console.error('Failed to fetch session:', e);
      return null;
    }
  }

  async getFleet(cursor?: string): Promise<FleetPage> {
    const params = new URLSearchParams();
    if (cursor) params.append('cursor', cursor);
    const url = '/fleet?' + params.toString();
    const resp = await this.fetch(url);
    if (!resp.ok) throw new Error(String(resp.status));
    return resp.json();
  }

  async getVersions() {
    const resp = await this.fetch('/fleet/versions');
    if (!resp.ok) throw new Error(String(resp.status));
    return resp.json();
  }

  async getConfigs(): Promise<ConfigRev[]> {
    const resp = await this.fetch('/configs');
    if (!resp.ok) throw new Error(String(resp.status));
    const data = await resp.json();
    return Array.isArray(data.configs) ? data.configs : [];
  }

  async getAudit(cursor?: string) {
    const params = new URLSearchParams();
    if (cursor) params.append('cursor', cursor);
    const url = '/audit?' + params.toString();
    const resp = await this.fetch(url);
    if (!resp.ok) throw new Error(String(resp.status));
    return resp.json();
  }

  private async fetch(path: string, options: RequestInit = {}): Promise<Response> {
    const url = this.baseURL + path;
    const headers = new Headers(options.headers);
    headers.set('Accept', 'application/json');

    if (options.method && ['POST', 'PUT', 'DELETE'].includes(options.method)) {
      headers.set('X-CSRF-Token', this.csrf);
      if (!headers.has('Idempotency-Key')) {
        headers.set('Idempotency-Key', this.generateULID());
      }
    }

    const resp = await fetch(url, {
      ...options,
      credentials: 'include',
      headers,
    });

    if (resp.status === 401) {
      window.location.href = '/';
      throw new Error('Unauthorized');
    }

    return resp;
  }

  private generateULID(): string {
    const now = Date.now();
    const timestamp = now.toString(36).padStart(10, '0');
    const random = Math.random().toString(36).substring(2, 18).padStart(12, '0');
    return (timestamp + random).toUpperCase();
  }
}

export const api = new APIClient();
