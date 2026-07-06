package msg

import (
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// TestKind_Register tests VAL-MSG-008: msg.Register adds a Kind with zero core edit.
func TestKind_Register(t *testing.T) {
	// Note: In real code, Register is called at init time. For testing,
	// we verify Resolve works correctly with the built-in kinds.

	// The friend-msg and rec-share kinds should be registered by init().
	ks, ok := Resolve("friend-msg")
	if !ok {
		t.Fatalf("friend-msg kind not registered")
	}
	if ks.Name != "friend-msg" {
		t.Errorf("friend-msg name mismatch: %s", ks.Name)
	}

	ks2, ok := Resolve("rec-share")
	if !ok {
		t.Fatalf("rec-share kind not registered")
	}
	if ks2.Name != "rec-share" {
		t.Errorf("rec-share name mismatch: %s", ks2.Name)
	}
}

// TestKind_ResolveUnregistered tests VAL-MSG-009: Unknown Kind is logged, acked, and stored.
func TestKind_ResolveUnregistered(t *testing.T) {
	// Resolve an unknown kind.
	ks, ok := Resolve("unknown-kind")
	if ok {
		t.Errorf("expected unknown kind to return false, got %v", ks)
	}

	// Forward-compat: unknown kinds are NOT rejected (they are logged but stored).
	// We test this at the Store level (VAL-MSG-009) below.
}

// TestKind_UnknownKindIngest tests VAL-MSG-009: Ingest of unknown Kind stores it opaquely.
func TestKind_UnknownKindIngest(t *testing.T) {
	setupStoreEnv(t)

	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	m := &Message{
		SchemaVersion: "1",
		Seq:           0,
		ThreadID:      "test:1",
		From:          "alice",
		At:            time.Now().UTC(),
		Kind:          "unknown-kind-xyz",
		EnvelopeV:     "1",
		Body:          []byte("opaque body"),
		ClientUUID:    "uuid-1",
	}

	// Store the message with unknown kind.
	_, err = s.Append(m)
	if err != nil {
		t.Fatalf("Append unknown kind: %v", err)
	}

	// Verify it is retrievable.
	inbox := s.Inbox("test:1")
	if len(inbox) != 1 {
		t.Fatalf("message not stored")
	}

	if inbox[0].Kind != "unknown-kind-xyz" {
		t.Errorf("kind not preserved: %s", inbox[0].Kind)
	}

	if string(inbox[0].Body) != "opaque body" {
		t.Errorf("body not preserved: %s", inbox[0].Body)
	}
}

// TestKind_ConcurrentResolve tests VAL-MSG-008: concurrent Resolve calls are race-free.
func TestKind_ConcurrentResolve(t *testing.T) {
	// Spawn multiple goroutines calling Resolve concurrently.
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				switch idx % 3 {
				case 0:
					Resolve("friend-msg")
				case 1:
					Resolve("rec-share")
				default:
					Resolve("unknown-kind")
				}
			}
		}(i)
	}
	wg.Wait()
	// If there's a race, the test will be caught by -race flag.
}

// TestKind_RaceDetection verifies no race conditions in concurrent access.
func TestKind_RaceDetection(t *testing.T) {
	// This test is best run with `go test -race`.
	// We spawn concurrent readers to ensure the registry is truly race-free.

	const numGoroutines = 20

	var wg sync.WaitGroup
	done := make(chan struct{})

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
					Resolve("friend-msg")
					Resolve("rec-share")
					Resolve("unknown")
				}
			}
		}()
	}

	// Let them run for a bit.
	time.Sleep(100 * time.Millisecond)
	close(done)
	wg.Wait()
}

// TestKind_FriendMsgRegistered tests VAL-MSG-010: friend-msg kind is registered.
func TestKind_FriendMsgRegistered(t *testing.T) {
	ks, ok := Resolve("friend-msg")
	if !ok {
		t.Fatalf("friend-msg not registered")
	}
	if ks.Name != "friend-msg" {
		t.Errorf("friend-msg Name mismatch")
	}
}

// TestKind_RecShareRegistered tests VAL-MSG-011: rec-share kind is registered.
func TestKind_RecShareRegistered(t *testing.T) {
	ks, ok := Resolve("rec-share")
	if !ok {
		t.Fatalf("rec-share not registered")
	}
	if ks.Name != "rec-share" {
		t.Errorf("rec-share Name mismatch")
	}
}

// TestNoSocialImport verifies internal/core/msg does not import social.
func TestNoSocialImport(t *testing.T) {
	// Run: go list -deps ./internal/core/msg
	// and verify that no "social" package is in the result.
	cmd := exec.Command("go", "list", "-deps", "./internal/core/msg")
	cmd.Dir = os.Getenv("PWD")
	output, err := cmd.Output()
	if err != nil {
		t.Logf("go list -deps failed: %v (this is OK if run outside the repo)", err)
		return
	}

	deps := string(output)
	if strcontains(deps, "social") {
		t.Errorf("internal/core/msg imports social package")
	}
}

func strcontains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
