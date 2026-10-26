package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadFind(t *testing.T) {
	root := t.TempDir()
	id, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	dir := Dir(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, &State{ID: id, Name: "web", Status: StatusCreated}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "web" || got.Status != StatusCreated {
		t.Fatalf("unexpected state: %+v", got)
	}
	for _, ident := range []string{id, "web", id[:8]} {
		if _, err := Find(root, ident); err != nil {
			t.Fatalf("Find(%q): %v", ident, err)
		}
	}
	if _, err := Find(root, "missing"); err == nil {
		t.Fatal("expected not-found error")
	}
	list, err := List(root)
	if err != nil || len(list) != 1 {
		t.Fatalf("List: %v %v", list, err)
	}
}

func TestUpdate(t *testing.T) {
	root := t.TempDir()
	id, _ := NewID()
	dir := Dir(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, &State{ID: id, Status: StatusCreated}); err != nil {
		t.Fatal(err)
	}
	if err := Update(root, id, func(st *State) error {
		st.Status = StatusRunning
		st.InitPid = 123
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != StatusRunning || st.InitPid != 123 {
		t.Fatalf("unexpected state: %+v", st)
	}
}

func TestDelete(t *testing.T) {
	root := t.TempDir()
	id, _ := NewID()
	dir := Dir(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, &State{ID: id, Status: StatusStopped}); err != nil {
		t.Fatal(err)
	}
	if err := Delete(root, id); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, id); err == nil {
		t.Fatal("expected deleted state to be gone")
	}
	list, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("List after delete = %d entries", len(list))
	}
}

func TestLegacyMigration(t *testing.T) {
	root := t.TempDir()
	id := "legacy1234567890"
	dir := Dir(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"id":"legacy1234567890","name":"old","status":"stopped","initPid":42}`)
	if err := os.WriteFile(StatePath(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "old" || st.InitPid != 42 {
		t.Fatalf("migrated state = %+v", st)
	}
	if _, err := os.Stat(dbPath(root)); err != nil {
		t.Fatalf("state database not created: %v", err)
	}
}

func TestReconcileReadsExitFile(t *testing.T) {
	root := t.TempDir()
	id, _ := NewID()
	dir := Dir(root, id)
	if err := os.MkdirAll(ExitDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, &State{ID: id, Status: StatusRunning, MonitorPid: 99999999}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ExitDir(dir), id), []byte("7"), 0o600); err != nil {
		t.Fatal(err)
	}
	Reconcile(root)
	st, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != StatusStopped || st.ExitCode != 7 {
		t.Fatalf("reconciled state = %+v", st)
	}
}

func TestReconcileKeepsLiveMonitor(t *testing.T) {
	root := t.TempDir()
	id, _ := NewID()
	dir := Dir(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, &State{ID: id, Status: StatusRunning, MonitorPid: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	Reconcile(root)
	st, err := Load(root, id)
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != StatusRunning {
		t.Fatalf("live monitor was marked stopped: %+v", st)
	}
}
