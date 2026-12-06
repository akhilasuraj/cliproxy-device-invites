package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Device is an enrolled device. Only the hash of its key is stored.
type Device struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Command     string     `json:"command"`
	Platform    string     `json:"platform"`
	KeyHash     string     `json:"key_hash"`
	CreatedAt   time.Time  `json:"created_at"`
	FirstUsedAt *time.Time `json:"first_used_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
}

// Status returns "Revoked", "Waiting for first use" or "Active".
func (d Device) Status() string {
	switch {
	case d.RevokedAt != nil:
		return "Revoked"
	case d.FirstUsedAt == nil:
		return "Waiting for first use"
	default:
		return "Active"
	}
}

// Invite is a single-use enrolment link. DeviceID is set only for re-invites.
type Invite struct {
	ID         string     `json:"id"`
	TokenHash  string     `json:"token_hash"`
	Name       string     `json:"name"`
	Command    string     `json:"command"`
	DeviceID   string     `json:"device_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	UsedAt     *time.Time `json:"used_at,omitempty"`
	CanceledAt *time.Time `json:"canceled_at,omitempty"`
}

// DayUsage is one device's usage for one day; ByAuth counts requests per AuthID.
type DayUsage struct {
	Requests int64            `json:"requests"`
	Input    int64            `json:"input"`
	Output   int64            `json:"output"`
	Cached   int64            `json:"cached"`
	ByAuth   map[string]int64 `json:"by_auth,omitempty"`
}

// State is the full contents of devices.json.
type State struct {
	Devices []Device                        `json:"devices"`
	Invites []Invite                        `json:"invites"`
	Usage   map[string]map[string]*DayUsage `json:"usage"`  // deviceID -> "2006-01-02"
	Labels  map[string]string               `json:"labels"` // AuthID -> "A"
}

func (st *State) init() {
	if st.Usage == nil {
		st.Usage = map[string]map[string]*DayUsage{}
	}
	if st.Labels == nil {
		st.Labels = map[string]string{}
	}
}

// Store persists State to one JSON file, atomically, under a single mutex.
type Store struct {
	mu    sync.Mutex
	path  string
	state State
	dirty bool // in-memory changes (Touch) not yet saved
}

// OpenStore loads path. It never fails: a missing file gives an empty state and
// a corrupt one is renamed to <name>.corrupt-<unix seconds> and replaced by an
// empty state (a panic here would fuse the plugin and cut off every device).
func OpenStore(path string) *Store {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	if err == nil {
		var st State
		if jerr := json.Unmarshal(data, &st); jerr != nil {
			dst := filepath.Join(filepath.Dir(path), fmt.Sprintf("%s.corrupt-%d", filepath.Base(path), time.Now().Unix()))
			_ = os.Rename(path, dst)
		} else {
			s.state = st
		}
	}
	s.state.init()
	return s
}

// Path returns the data file path.
func (s *Store) Path() string { return s.path }

// Read runs fn with the state under the lock. fn must not retain or mutate it.
func (s *Store) Read(fn func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
}

// clone deep-copies the state via a JSON round-trip (pointers and maps included).
var cloneMarshal = json.Marshal

func (st *State) clone() (State, error) {
	var out State
	data, err := cloneMarshal(st)
	if err != nil {
		return State{}, fmt.Errorf("snapshot state: %w", err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return State{}, fmt.Errorf("snapshot state: %w", err)
	}
	out.init()
	return out, nil
}

// Update runs fn under the lock, then saves atomically. If fn returns an error
// or panics (reported as an error), the in-memory state is restored exactly as
// it was before fn ran. Only a failed save keeps the mutation in memory (the
// save error is returned; a later successful save persists it).
func (s *Store) Update(fn func(*State) error) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := s.state.clone()
	if err != nil {
		return err
	}
	defer func() {
		if r := recover(); r != nil {
			s.state = snap
			err = fmt.Errorf("store update panicked: %v", r)
		}
	}()
	if err = fn(&s.state); err != nil {
		s.state = snap
		return err
	}
	s.state.init()
	if err = s.save(); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

// Touch mutates the state in memory under the lock and marks it dirty without
// saving. For cheap, high-frequency updates (last-used times); fn must not fail.
func (s *Store) Touch(fn func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
	s.dirty = true
}

// Flush saves if there are unsaved Touch changes; the dirty mark clears on success.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	if err := s.save(); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

func (s *Store) save() error {
	data, err := json.MarshalIndent(&s.state, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	fail := func(e error) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return e
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
