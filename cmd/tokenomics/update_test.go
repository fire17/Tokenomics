package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"tokenomics/internal/selfupdate"
)

// fakeUpdater is an in-memory selfupdate.Updater for the CLI tests (no network).
type fakeUpdater struct {
	rel      *selfupdate.Release
	checkErr error
	applyErr error
	applied  bool
}

func (f *fakeUpdater) Check(ctx context.Context) (*selfupdate.Release, error) {
	return f.rel, f.checkErr
}

func (f *fakeUpdater) Apply(ctx context.Context, rel *selfupdate.Release) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.applied = true
	return nil
}

// captureUpdate runs runUpdate with an injected updater and temp-file streams.
func captureUpdate(t *testing.T, u selfupdate.Updater, args ...string) (int, string, string) {
	t.Helper()
	orig := newUpdater
	newUpdater = func() selfupdate.Updater { return u }
	t.Cleanup(func() { newUpdater = orig })

	outF, _ := os.CreateTemp(t.TempDir(), "out")
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer outF.Close()
	defer errF.Close()
	code := runUpdate(args, outF, errF)
	read := func(f *os.File) string {
		f.Seek(0, 0)
		b, _ := os.ReadFile(f.Name())
		return string(b)
	}
	return code, read(outF), read(errF)
}

func TestUpdate_CheckOnly_Available(t *testing.T) {
	u := &fakeUpdater{rel: &selfupdate.Release{Version: "9.9.9"}}
	code, out, _ := captureUpdate(t, u, "--json")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("bad JSON: %v\n%s", err, out)
	}
	if d["update_available"] != true || d["latest"] != "9.9.9" {
		t.Errorf("payload = %v", d)
	}
	if u.applied {
		t.Error("check-only must not apply")
	}
}

func TestUpdate_CheckOnly_UpToDate(t *testing.T) {
	u := &fakeUpdater{rel: nil}
	code, out, _ := captureUpdate(t, u)
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "up to date") {
		t.Errorf("out = %q", out)
	}
}

func TestUpdate_Apply_PerformsSwap(t *testing.T) {
	u := &fakeUpdater{rel: &selfupdate.Release{Version: "9.9.9"}}
	code, out, errOut := captureUpdate(t, u, "--apply")
	if code != 0 {
		t.Fatalf("exit %d, stderr=%s", code, errOut)
	}
	if !u.applied {
		t.Error("--apply must call Apply")
	}
	if !strings.Contains(out, "updated") {
		t.Errorf("out = %q", out)
	}
}

func TestUpdate_Apply_UpToDate_NoOp(t *testing.T) {
	u := &fakeUpdater{rel: nil}
	code, _, _ := captureUpdate(t, u, "--apply")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if u.applied {
		t.Error("nothing newer: must not apply")
	}
}

func TestUpdate_CheckError_Exit1(t *testing.T) {
	u := &fakeUpdater{checkErr: context.DeadlineExceeded}
	code, _, errOut := captureUpdate(t, u)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(errOut, "update check") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestUpdate_ApplyError_Exit1(t *testing.T) {
	u := &fakeUpdater{rel: &selfupdate.Release{Version: "9.9.9"}, applyErr: context.DeadlineExceeded}
	code, _, errOut := captureUpdate(t, u, "--apply")
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(errOut, "update apply") {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestUpdate_BadFlag_Exit2(t *testing.T) {
	u := &fakeUpdater{}
	code, _, _ := captureUpdate(t, u, "--nonsense")
	if code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

// VAL-SAFETY-001: no secret-shaped string may appear in any output.
func TestUpdate_NoSecretShapedOutput(t *testing.T) {
	u := &fakeUpdater{rel: &selfupdate.Release{Version: "9.9.9"}}
	_, out, errOut := captureUpdate(t, u, "--json")
	for _, needle := range []string{"sk-ant-", "sk-proj-", "-----BEGIN"} {
		if strings.Contains(out+errOut, needle) {
			t.Errorf("secret-shaped %q in output", needle)
		}
	}
}
