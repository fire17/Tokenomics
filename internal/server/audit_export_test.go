package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"tokenomics/internal/audit"
)

// VAL-AUDIT-EXPORT-001: the audit trail is ONE unified chain (dossier
// .deify/revamp-A1-server-plane.md:31 verdict G "one audit chain + export" —
// middleware mutations and system emitters funnel through the single bus
// auditSink) and GET /v1/audit/export is a working download surface that
// returns those records in chain order.

// exportEntries drives GET /v1/audit/export as role/sub and decodes the NDJSON
// body — one audit.Entry per line, expected in chain order.
func exportEntries(t *testing.T, srv *Server, role, sub string) (*http.Response, []audit.Entry) {
	t.Helper()
	w := doAdmin(srv, "GET", "/v1/audit/export", role, sub, "")
	resp := w.Result()
	var entries []audit.Entry
	sc := bufio.NewScanner(w.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e audit.Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("export line %d not JSON: %v (%q)", len(entries)+1, err, line)
		}
		entries = append(entries, e)
	}
	return resp, entries
}

func TestAuditExport_UnifiedChainInOrder(t *testing.T) {
	srv, _ := newAdminSrv(t)

	// Several auditable admin-plane actions, plus one system emitter mid-sequence
	// — all four must land on the SAME chain, in this order.
	if w := doAdmin(srv, "POST", "/v1/admins/viewer-1/role", "Owner", "owner-1", `{"role":"Admin"}`); w.Code != http.StatusOK {
		t.Fatalf("promote = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if w := doAdmin(srv, "PUT", "/v1/admins/viewer-1/teams", "Owner", "owner-1", `{"teams":["red"]}`); w.Code != http.StatusOK {
		t.Fatalf("set teams = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	// A system-side audit event (the deploy_sched.go shape) — proves the export
	// serves ONE chain shared by middleware and system emitters, not two logs.
	srv.bus.publish(context.Background(), Event{
		Kind: "deploy.periodic", Actor: "scheduler", Role: "system", Target: "team:red",
		Audit: true,
	})
	if w := doAdmin(srv, "POST", "/v1/admins/viewer-1/role", "Owner", "owner-1", `{"role":"Viewer"}`); w.Code != http.StatusOK {
		t.Fatalf("demote = %d, want 200 (%s)", w.Code, w.Body.String())
	}

	resp, entries := exportEntries(t, srv, "Auditor", "aud-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("export = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("Content-Type = %q, want application/x-ndjson", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", cd)
	}

	// The four actions appear in the export in exactly the order performed.
	want := []string{
		"POST /v1/admins/viewer-1/role",
		"PUT /v1/admins/viewer-1/teams",
		"deploy.periodic",
		"POST /v1/admins/viewer-1/role",
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Action)
	}
	idx := 0
	for _, a := range got {
		if idx < len(want) && a == want[idx] {
			idx++
		}
	}
	if idx != len(want) {
		t.Fatalf("export order: matched %d/%d of %v in order; export actions = %v", idx, len(want), want, got)
	}

	// Single unified chain: seq is 1..n ascending with no gaps, the first entry
	// anchors on the genesis hash, every prev_hash links the prior entry, and the
	// exported bytes re-verify — one chain, not parallel logs.
	if len(entries) < len(want) {
		t.Fatalf("export rows = %d, want >= %d", len(entries), len(want))
	}
	for i, e := range entries {
		if e.Seq != int64(i+1) {
			t.Fatalf("entry %d seq = %d, want %d (single contiguous chain)", i, e.Seq, i+1)
		}
		if i == 0 && e.PrevHash != audit.GenesisHash {
			t.Fatalf("first prev_hash = %q, want genesis", e.PrevHash)
		}
		if i > 0 && e.PrevHash != entries[i-1].EntryHash {
			t.Fatalf("entry %d prev_hash does not link entry %d", i, i-1)
		}
	}
	if at, ok := audit.VerifyChain(entries); !ok {
		t.Fatalf("exported chain fails verification at %d", at)
	}

	// The export view and the /v1/audit read view are the same chain.
	w := doAdmin(srv, "GET", "/v1/audit", "Auditor", "aud-1", "")
	var read struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &read); err != nil {
		t.Fatalf("audit read body: %v", err)
	}
	if read.Count != len(entries) {
		t.Fatalf("read count = %d, export rows = %d — must be one chain", read.Count, len(entries))
	}
}

func TestAuditExport_RBAC(t *testing.T) {
	srv, _ := newAdminSrv(t)
	// Viewer lacks CapReadAudit → export refused.
	if w := doAdmin(srv, "GET", "/v1/audit/export", "Viewer", "viewer-1", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer export = %d, want 403", w.Code)
	}
	// Auditor holds CapReadAudit → export allowed even on an empty chain.
	resp, entries := exportEntries(t, srv, "Auditor", "aud-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auditor export = %d, want 200", resp.StatusCode)
	}
	if len(entries) != 0 {
		t.Fatalf("fresh chain export rows = %d, want 0", len(entries))
	}
}
