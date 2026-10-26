package state

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/sys/unix"
)

const (
	StatusCreated = "created"
	StatusRunning = "running"
	StatusStopped = "stopped"
)

const (
	dbFile     = "state.db"
	dbBucket   = "containers"
	dbFileMode = 0o600
)

// State is the mutable part of a container's metadata.
type State struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Status        string    `json:"status"`
	Runtime       string    `json:"runtime,omitempty"`
	RuntimeID     string    `json:"runtimeId,omitempty"`
	Bundle        string    `json:"bundle,omitempty"`
	PIDFile       string    `json:"pidFile,omitempty"`
	LogPath       string    `json:"logPath,omitempty"`
	InitPid       int       `json:"initPid"`
	WorkloadPid   int       `json:"workloadPid"`
	SupervisorPid int       `json:"supervisorPid"`
	MonitorPid    int       `json:"monitorPid,omitempty"`
	ExitCode      int       `json:"exitCode"`
	Signal        int       `json:"signal"`
	Error         string    `json:"error,omitempty"`
	CgroupPath    string    `json:"cgroupPath,omitempty"`
	Health        string    `json:"health,omitempty"`
	HealthFailing int       `json:"healthFailing,omitempty"`
	HealthLast    time.Time `json:"healthLast,omitempty"`
	HealthLog     string    `json:"healthLog,omitempty"`
	VethHost      string    `json:"vethHost,omitempty"`
	NetIP         string    `json:"netIP,omitempty"`
	NetNS         string    `json:"netNS,omitempty"`
	PastaPID      int       `json:"pastaPid,omitempty"`
	StorageDriver string    `json:"storageDriver,omitempty"`
	StorageRoot   string    `json:"storageRoot,omitempty"`
	UpperDir      string    `json:"upperDir,omitempty"`
	WorkDir       string    `json:"workDir,omitempty"`
	Merged        string    `json:"merged,omitempty"`
	LowerDirs     []string  `json:"lowerDirs,omitempty"`
	Snapshot      string    `json:"snapshot,omitempty"`
	MountPid      int       `json:"mountPid,omitempty"`
	Created       time.Time `json:"created"`
	Started       time.Time `json:"started"`
	Finished      time.Time `json:"finished"`
}

// DefaultRoot returns the runtime state directory for the current user.
func DefaultRoot() string {
	if x := os.Getenv("PIKA_ROOT"); x != "" {
		return x
	}
	if os.Geteuid() == 0 {
		return "/run/pika"
	}
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" {
		return filepath.Join(x, "pika")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("pika-%d", os.Geteuid()))
}

// NewID returns a random 16 character hex container ID.
func NewID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func Dir(root, id string) string          { return filepath.Join(root, id) }
func ConfigPath(dir string) string        { return filepath.Join(dir, "config.json") }
func StatePath(dir string) string         { return filepath.Join(dir, "state.json") }
func LogPath(dir string) string           { return filepath.Join(dir, "container.log") }
func SupervisorLogPath(dir string) string { return filepath.Join(dir, "supervisor.log") }
func NoRestartPath(dir string) string     { return filepath.Join(dir, "no-restart") }
func PIDPath(dir string) string           { return filepath.Join(dir, "pid") }
func ConmonPIDPath(dir string) string     { return filepath.Join(dir, "conmon.pid") }
func ExitDir(dir string) string           { return filepath.Join(dir, "exit") }
func SocketDir(dir string) string         { return filepath.Join(dir, "sockets") }

// NetNSDir returns the directory holding persistent network namespace handles.
func NetNSDir(root string) string { return filepath.Join(root, "netns") }

// NetNSPath returns the network namespace handle for a container.
func NetNSPath(root, id string) string { return filepath.Join(NetNSDir(root), id) }
func ReadyPath(dir string) string      { return filepath.Join(dir, "ready") }
func CgroupParent(root string) string  { return "pika" }

func dbPath(root string) string { return filepath.Join(root, dbFile) }

func open(root string) (*bolt.DB, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	path := dbPath(root)
	_, statErr := os.Stat(path)
	db, err := bolt.Open(path, dbFileMode, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte(dbBucket))
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	if os.IsNotExist(statErr) {
		if err := migrate(root, db); err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}

// migrate imports legacy per-container state.json files into bbolt. It is
// best-effort: unreadable files are skipped so a corrupt entry cannot block all
// container operations.
func migrate(root string, db *bolt.DB) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	return db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(dbBucket))
		for _, e := range entries {
			if !e.IsDir() || e.Name() == "images" || e.Name() == "crun" {
				continue
			}
			data, err := os.ReadFile(StatePath(Dir(root, e.Name())))
			if err != nil {
				continue
			}
			var st State
			if err := json.Unmarshal(data, &st); err != nil {
				continue
			}
			if st.ID == "" {
				st.ID = e.Name()
			}
			if b.Get([]byte(st.ID)) != nil {
				continue
			}
			raw, err := json.Marshal(&st)
			if err != nil {
				continue
			}
			if err := b.Put([]byte(st.ID), raw); err != nil {
				return err
			}
		}
		return nil
	})
}

// Save writes state for the container whose directory is dir.
func Save(dir string, st *State) error {
	dir = filepath.Clean(dir)
	if st.ID == "" {
		st.ID = filepath.Base(dir)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	root := filepath.Dir(dir)
	db, err := open(root)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(dbBucket)).Put([]byte(st.ID), raw)
	})
}

func Load(root, id string) (*State, error) {
	db, err := open(root)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var st *State
	if err := db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket([]byte(dbBucket)).Get([]byte(id))
		if raw == nil {
			return os.ErrNotExist
		}
		var out State
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		st = &out
		return nil
	}); err != nil {
		return nil, fmt.Errorf("load state for %s: %w", id, err)
	}
	return st, nil
}

// List returns all container states, sorted by creation time (newest first).
func List(root string) ([]*State, error) {
	db, err := open(root)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var out []*State
	if err := db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(dbBucket)).ForEach(func(_, raw []byte) error {
			var st State
			if err := json.Unmarshal(raw, &st); err != nil {
				return nil
			}
			out = append(out, &st)
			return nil
		})
	}); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

// Find resolves an ID, a unique ID prefix, or a container name.
func Find(root, ident string) (*State, error) {
	if st, err := Load(root, ident); err == nil {
		return st, nil
	}
	list, err := List(root)
	if err != nil {
		return nil, err
	}
	var matches []*State
	for _, st := range list {
		if st.Name == ident || len(ident) >= 4 && len(st.ID) >= len(ident) && st.ID[:len(ident)] == ident {
			matches = append(matches, st)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no container matching %q", ident)
	case 1:
		return matches[0], nil
	default:
		return nil, fmt.Errorf("ambiguous container %q", ident)
	}
}

// Update atomically applies fn to a container state.
func Update(root, id string, fn func(*State) error) error {
	db, err := open(root)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(dbBucket))
		raw := b.Get([]byte(id))
		if raw == nil {
			return os.ErrNotExist
		}
		var st State
		if err := json.Unmarshal(raw, &st); err != nil {
			return err
		}
		if err := fn(&st); err != nil {
			return err
		}
		out, err := json.Marshal(&st)
		if err != nil {
			return err
		}
		return b.Put([]byte(id), out)
	})
}

// Delete removes a container record from the state database.
func Delete(root, id string) error {
	db, err := open(root)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(dbBucket)).Delete([]byte(id))
	})
}

// Lock acquires the legacy container-directory lock. New code should rely on
// bbolt transactions instead.
func Lock(dir string) (func(), error) {
	lf, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(lf.Fd()), unix.LOCK_EX); err != nil {
		lf.Close()
		return nil, err
	}
	return func() {
		unix.Flock(int(lf.Fd()), unix.LOCK_UN)
		lf.Close()
	}, nil
}

// Alive reports whether pid exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return unix.Kill(pid, 0) == nil
}

// WaitStopped polls until the container is stopped or the timeout elapses.
func WaitStopped(root, id string, timeout time.Duration) (*State, error) {
	deadline := time.Now().Add(timeout)
	for {
		st, err := Load(root, id)
		if err != nil {
			return nil, err
		}
		if st.Status == StatusStopped {
			return st, nil
		}
		if time.Now().After(deadline) {
			return st, fmt.Errorf("timed out waiting for container %s to stop", id)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Reconcile marks running containers whose runtime processes are gone as stopped.
func Reconcile(root string) { _ = ReconcileTransitions(root) }

// ReconcileTransitions is Reconcile but returns the containers it stopped.
func ReconcileTransitions(root string) []State {
	var stopped []State
	list, err := List(root)
	if err != nil {
		return nil
	}
	for _, st := range list {
		if st.Status != StatusRunning {
			continue
		}
		if Alive(st.InitPid) || Alive(st.MonitorPid) {
			continue
		}
		err := Update(root, st.ID, func(s *State) error {
			s.Status = StatusStopped
			s.Finished = time.Now()
			if raw, err := os.ReadFile(filepath.Join(ExitDir(Dir(root, s.ID)), s.ID)); err == nil {
				if code, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
					s.ExitCode = code
					s.Error = ""
					return nil
				}
			}
			if s.ExitCode == 0 {
				s.ExitCode = 137
			}
			s.Error = "runtime process disappeared"
			return nil
		})
		if err == nil {
			if cur, loadErr := Load(root, st.ID); loadErr == nil {
				stopped = append(stopped, *cur)
			}
		}
	}
	return stopped
}

// PidFromFile reads a pid file, returning 0 when absent.
func PidFromFile(dir string) int {
	data, err := os.ReadFile(PIDPath(dir))
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(string(data))
	return pid
}
