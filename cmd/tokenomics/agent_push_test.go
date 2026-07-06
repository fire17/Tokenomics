package main

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pushCandidate is a fixed candidate field set spanning three consent outcomes:
// an inventory field (kept under the enrollment default), an economics field
// (stripped without an economics grant), and a NEVER-tier secret-shaped value
// that is not in the wire allowlist at all (must never cross the chokepoint —
// VAL-SAFETY-001 / CONSENT-002).
var pushCandidate = map[string]any{
	"inventory.system.os":    "linux",
	"economics.rating.score": 42.0,
	"secret.value":           "sk-ant-DEADBEEFDEADBEEFDEADBEEF0123",
}

// pushEnv pins HOME/XDG to empty temp dirs (a clean, secret-free harness) and the
// deterministic clock so generated_at is stable and non-zero.
func pushEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TOKENOMICS_NOW", "2026-07-05T00:00:00Z")
}

func writeFieldsFile(t *testing.T, m map[string]any) string {
	t.Helper()
	b, _ := json.MarshalIndent(m, "", "  ")
	p := filepath.Join(t.TempDir(), "fields.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// runPush drives `agent push` and returns (exit, stdout, stderr).
func runPush(t *testing.T, args []string) (int, []byte, []byte) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer errF.Close()
	code := runAgentPush(args, outF, errF)
	ob, _ := os.ReadFile(outF.Name())
	eb, _ := os.ReadFile(errF.Name())
	return code, ob, eb
}

// TestAgentPush_DryRunConsentFilters proves the dry-run builds a real cr2 report
// with a non-zero generated_at natural key, keeps only the consented allowlisted
// field, and never places the secret-shaped / non-allowlisted values on the wire —
// all WITHOUT any network call (no --server).
func TestAgentPush_DryRunConsentFilters(t *testing.T) {
	pushEnv(t)
	consentDir := t.TempDir() // no consents.json → enrollment default (inventory only)
	ff := writeFieldsFile(t, pushCandidate)

	code, out, errb := runPush(t, []string{"--dry-run", "--dir", consentDir, "--fields-file", ff})
	if code != 0 {
		t.Fatalf("dry-run exit=%d stderr=%s", code, errb)
	}
	if strings.Contains(string(out), "sk-ant-") {
		t.Fatalf("VAL-SAFETY-001: secret-shaped value leaked into dry-run output:\n%s", out)
	}

	var payload struct {
		ConsentsConsulted []string `json:"consents_consulted"`
		Submission        struct {
			Report json.RawMessage `json:"report"`
			Fields map[string]any  `json:"fields"`
		} `json:"submission"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("parse dry-run output: %v\n%s", err, out)
	}
	var cr map[string]any
	if err := json.Unmarshal(payload.Submission.Report, &cr); err != nil {
		t.Fatalf("parse embedded report: %v", err)
	}
	if cr["schema_version"] != "cr2" {
		t.Fatalf("report schema_version=%v, want cr2", cr["schema_version"])
	}
	if gen, _ := cr["generated_at"].(string); gen == "" {
		t.Fatal("report generated_at empty — the natural key POST /v1/report requires")
	}
	if _, ok := payload.Submission.Fields["inventory.system.os"]; !ok {
		t.Fatal("inventory field stripped under default consent (should be kept)")
	}
	if _, ok := payload.Submission.Fields["economics.rating.score"]; ok {
		t.Fatal("economics field survived without an economics grant")
	}
	if _, ok := payload.Submission.Fields["secret.value"]; ok {
		t.Fatal("non-allowlisted secret field crossed the consent chokepoint")
	}
}

// gunzipReportBody decodes the (gzip) POST /v1/report body captured server-side.
func gunzipReportBody(r *http.Request) ([]byte, error) {
	var rd io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		rd = zr
	}
	return io.ReadAll(rd)
}

// TestAgentPush_PostsGzip204 exercises the REAL wire path against a server that
// gunzips + validates the submission: Content-Encoding gzip, a cr2 report with a
// generated_at, and fields the consent chokepoint filtered correctly (no secret).
func TestAgentPush_PostsGzip204(t *testing.T) {
	pushEnv(t)
	consentDir := t.TempDir()
	ff := writeFieldsFile(t, pushCandidate)

	var (
		gotEncoding string
		gotSchema   any
		gotGenAt    string
		gotFields   map[string]any
		serverErr   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/report" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		gotEncoding = r.Header.Get("Content-Encoding")
		raw, err := gunzipReportBody(r)
		if err != nil {
			serverErr = "gunzip: " + err.Error()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var sub struct {
			Report json.RawMessage `json:"report"`
			Fields map[string]any  `json:"fields"`
		}
		if err := json.Unmarshal(raw, &sub); err != nil {
			serverErr = "unmarshal submission: " + err.Error()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var cr map[string]any
		_ = json.Unmarshal(sub.Report, &cr)
		gotSchema = cr["schema_version"]
		gotGenAt, _ = cr["generated_at"].(string)
		gotFields = sub.Fields
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// Non-enrolled --state dir → agentClient uses the --dev-auth seam (plain client
	// over the httptest server); --insecure keeps it dev/test-only.
	code, out, errb := runPush(t, []string{
		"--server", srv.URL, "--state", t.TempDir(), "--dir", consentDir,
		"--fields-file", ff, "--insecure",
	})
	if serverErr != "" {
		t.Fatalf("server rejected submission: %s", serverErr)
	}
	if code != 0 {
		t.Fatalf("push exit=%d stderr=%s out=%s", code, errb, out)
	}
	if gotEncoding != "gzip" {
		t.Fatalf("Content-Encoding=%q, want gzip", gotEncoding)
	}
	if gotSchema != "cr2" {
		t.Fatalf("server saw schema_version=%v, want cr2", gotSchema)
	}
	if gotGenAt == "" {
		t.Fatal("server saw empty generated_at (natural key)")
	}
	if _, ok := gotFields["inventory.system.os"]; !ok {
		t.Fatal("server missing the consented inventory field")
	}
	if _, ok := gotFields["economics.rating.score"]; ok {
		t.Fatal("server received an unconsented economics field")
	}
	if _, ok := gotFields["secret.value"]; ok {
		t.Fatal("server received a non-allowlisted secret field")
	}
	if strings.Contains(string(out), "sk-ant-") {
		t.Fatalf("VAL-SAFETY-001: secret leaked into stdout:\n%s", out)
	}

	var status map[string]any
	if err := json.Unmarshal(out, &status); err != nil {
		t.Fatalf("parse status: %v\n%s", err, out)
	}
	if status["code"] != "ok" || status["pushed"] != true {
		t.Fatalf("status=%v, want code=ok pushed=true", status)
	}
}

// TestAgentPush_Handles200MissingSkills covers the roster-present branch: a 200
// {"missing_skills":[...]} response is surfaced (the agent would then upload blobs).
func TestAgentPush_Handles200MissingSkills(t *testing.T) {
	pushEnv(t)
	ff := writeFieldsFile(t, pushCandidate)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSONTest(w, http.StatusOK, map[string]any{"missing_skills": []string{"abc123"}})
	}))
	defer srv.Close()

	code, out, errb := runPush(t, []string{
		"--server", srv.URL, "--state", t.TempDir(), "--dir", t.TempDir(),
		"--fields-file", ff, "--insecure",
	})
	if code != 0 {
		t.Fatalf("push exit=%d stderr=%s", code, errb)
	}
	var status map[string]any
	_ = json.Unmarshal(out, &status)
	if status["pushed"] != true {
		t.Fatalf("status=%v, want pushed=true", status)
	}
	ms, _ := status["missing_skills"].([]any)
	if len(ms) != 1 || ms[0] != "abc123" {
		t.Fatalf("missing_skills=%v, want [abc123]", status["missing_skills"])
	}
}

// TestAgentPush_ServerErrorNonZero: a 4xx surfaces as a non-zero exit + error code.
func TestAgentPush_ServerErrorNonZero(t *testing.T) {
	pushEnv(t)
	ff := writeFieldsFile(t, pushCandidate)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadRequest)
	}))
	defer srv.Close()

	code, out, _ := runPush(t, []string{
		"--server", srv.URL, "--state", t.TempDir(), "--dir", t.TempDir(),
		"--fields-file", ff, "--insecure",
	})
	if code != 1 {
		t.Fatalf("push exit=%d, want 1 on server error\n%s", code, out)
	}
	var status map[string]any
	_ = json.Unmarshal(out, &status)
	if status["code"] != "error" {
		t.Fatalf("status=%v, want code=error", status)
	}
}

// TestAgentPush_RequiresServer: a real (non-dry-run) push without --server is a
// usage error (exit 2), never a silent no-op.
func TestAgentPush_RequiresServer(t *testing.T) {
	pushEnv(t)
	code, _, _ := runPush(t, []string{"--dir", t.TempDir()})
	if code != 2 {
		t.Fatalf("push without --server exit=%d, want 2", code)
	}
}

func writeJSONTest(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
