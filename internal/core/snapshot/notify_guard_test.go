package snapshot

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// VAL-NOTIFY-001: messaging adds NO notification/unread field to the snapshot
// and does not bump SchemaVersion — unread lives in the msg store and reaches
// surfaces via the sidecar Badge closure / `msg inbox --json`, never the core
// snapshot contract (ADR-M2 protecting VAL-ARCH-002/RES-9).
func TestNotify_SnapshotSchemaVersionStaysOne(t *testing.T) {
	if SchemaVersion != "1" {
		t.Fatalf("snapshot.SchemaVersion = %q, want %q (ADR-M2: messaging must not bump the core contract)", SchemaVersion, "1")
	}
}

// VAL-NOTIFY-001: the marshaled snapshot JSON carries no unread/notification
// key. Checked two ways: (a) every json tag reachable from the Snapshot type
// (recursive, so a nested block can't hide one), and (b) the marshaled bytes
// of a fully-populated snapshot.
func TestNotify_SnapshotCarriesNoUnreadOrNotificationKey(t *testing.T) {
	forbidden := []string{"unread", "notif", "badge"}

	var walk func(t2 reflect.Type, path string)
	seen := map[reflect.Type]bool{}
	walk = func(t2 reflect.Type, path string) {
		for t2.Kind() == reflect.Pointer || t2.Kind() == reflect.Slice || t2.Kind() == reflect.Array || t2.Kind() == reflect.Map {
			t2 = t2.Elem()
		}
		if t2.Kind() != reflect.Struct || seen[t2] {
			return
		}
		seen[t2] = true
		for i := 0; i < t2.NumField(); i++ {
			f := t2.Field(i)
			tag := strings.ToLower(strings.Split(f.Tag.Get("json"), ",")[0])
			for _, bad := range forbidden {
				if strings.Contains(tag, bad) {
					t.Errorf("snapshot field %s.%s has json tag %q containing %q — messaging state must not enter the snapshot (ADR-M2)", path, f.Name, tag, bad)
				}
			}
			walk(f.Type, path+"."+f.Name)
		}
	}
	walk(reflect.TypeOf(Snapshot{}), "Snapshot")

	data, err := sample().JSON()
	if err != nil {
		t.Fatalf("JSON(): %v", err)
	}
	low := bytes.ToLower(data)
	for _, bad := range forbidden {
		if bytes.Contains(low, []byte(`"`+bad)) {
			t.Errorf("marshaled snapshot contains a %q-prefixed key — messaging state must not enter the snapshot (ADR-M2)", bad)
		}
	}
}
