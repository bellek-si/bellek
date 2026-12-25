package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/bellek-si/bellek/api"
	"github.com/google/uuid"
)

const (
	spoolDrainLimit   = 16
	spoolMaxAge       = 7 * 24 * time.Hour
	spoolStaleSending = time.Minute
	spoolLockWait     = 100 * time.Millisecond
)

type hookState struct {
	root       string
	harnessDir string
	now        func() time.Time
	seq        uint32
}

func defaultHookState(harnessDir string) *hookState {
	s := newHookState(stateRoot())
	s.harnessDir = harnessDir
	return s
}

func stateRoot() string {
	if d := os.Getenv("BELLEK_STATE_DIR"); d != "" {
		return d
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "bellek")
}

func newHookState(root string) *hookState {
	return &hookState{root: root, now: func() time.Time { return time.Now().UTC() }}
}

func (s *hookState) sessions() string { return filepath.Join(s.root, s.harnessDir, "sessions") }

func (s *hookState) spool() string { return filepath.Join(s.root, "spool") }

func (s *hookState) memory() string { return filepath.Join(s.root, "memory") }

func (s *hookState) recall() string { return filepath.Join(s.root, s.harnessDir, "recall") }

func (s *hookState) bash() string { return filepath.Join(s.root, s.harnessDir, "bash") }

func (s *hookState) path(harnessID string) (string, bool) {
	if harnessID == "" || strings.ContainsAny(harnessID, "/\\") || strings.Contains(harnessID, "..") {
		return "", false
	}
	return filepath.Join(s.sessions(), harnessID), true
}

// The name lives beside the mapping so the mapping file keeps its plain id format and a
// session that is live during an upgrade keeps working.
func (s *hookState) namePath(harnessID string) (string, bool) {
	p, ok := s.path(harnessID)
	return p + ".name", ok
}

func (s *hookState) LoadName(harnessID string) string {
	p, ok := s.namePath(harnessID)
	if !ok {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s *hookState) SaveName(harnessID, name string) error {
	p, ok := s.namePath(harnessID)
	if !ok {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(s.sessions(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(name), 0o600)
}

// A session started in a repository without a remote address leaves this mark,
// so only such a session looks for a remote on every prompt.
func (s *hookState) addresslessPath(harnessID string) (string, bool) {
	p, ok := s.path(harnessID)
	return p + ".addressless", ok
}

func (s *hookState) Addressless(harnessID string) bool {
	p, ok := s.addresslessPath(harnessID)
	if !ok {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func (s *hookState) SetAddressless(harnessID string, on bool) {
	p, ok := s.addresslessPath(harnessID)
	if !ok {
		return
	}
	if !on {
		_ = os.Remove(p)
		return
	}
	if err := os.MkdirAll(s.sessions(), 0o700); err == nil {
		_ = os.WriteFile(p, nil, 0o600)
	}
}

// The project tells whether two sessions write to the same note.
func (s *hookState) projectPath(harnessID string) (string, bool) {
	p, ok := s.path(harnessID)
	return p + ".project", ok
}

func (s *hookState) Project(harnessID string) uuid.UUID {
	p, ok := s.projectPath(harnessID)
	if !ok {
		return uuid.Nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return uuid.Nil
	}
	id, _ := uuid.ParseBytes(b)
	return id
}

func (s *hookState) SaveProject(harnessID string, id uuid.UUID) error {
	p, ok := s.projectPath(harnessID)
	if !ok {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(s.sessions(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(id.String()), 0o600)
}

func (s *hookState) Save(harnessID string, id uuid.UUID) error {
	p, ok := s.path(harnessID)
	if !ok {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(s.sessions(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(id.String()), 0o600)
}

func (s *hookState) Load(harnessID string) (uuid.UUID, bool) {
	p, ok := s.path(harnessID)
	if !ok {
		return uuid.Nil, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(strings.TrimSpace(string(b)))
	return id, err == nil
}

func (s *hookState) Delete(harnessID string) {
	if p, ok := s.path(harnessID); ok {
		_ = os.Remove(p)
		matches, _ := filepath.Glob(filepath.Join(s.bash(), harnessID+"-*.json"))
		for _, m := range matches {
			_ = os.Remove(m)
		}
	}
	if p, ok := s.namePath(harnessID); ok {
		_ = os.Remove(p)
	}
	if p, ok := s.projectPath(harnessID); ok {
		_ = os.Remove(p)
	}
	s.SetAddressless(harnessID, false)
	s.DeleteRecall(harnessID)
}

func (s *hookState) recallPath(harnessID string) (string, bool) {
	p, ok := s.path(harnessID)
	if !ok {
		return "", false
	}
	return filepath.Join(s.recall(), filepath.Base(p)+".json"), true
}

func (s *hookState) DeleteRecall(harnessID string) {
	if p, ok := s.recallPath(harnessID); ok {
		_ = os.Remove(p)
	}
}

type recallMarker struct {
	Instructed bool        `json:"instructed"`
	Files      []string    `json:"files"`
	Signals    []uuid.UUID `json:"signals"`
	Consulted  bool        `json:"consulted,omitempty"`
	Refused    int         `json:"refused,omitempty"`
}

func (s *hookState) Recalled(harnessID string) recallMarker {
	var out recallMarker
	p, ok := s.recallPath(harnessID)
	if !ok {
		return out
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *hookState) SaveRecalled(harnessID string, m recallMarker) error {
	p, ok := s.recallPath(harnessID)
	if !ok {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(s.recall(), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	// Hooks of parallel tool calls read the marker while another writes it.
	tmp, err := os.CreateTemp(s.recall(), filepath.Base(p)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

type spooled struct {
	Op        string         `json:"op"`
	SessionID uuid.UUID      `json:"sessionId"`
	ProjectID uuid.UUID      `json:"-"`
	Workspace string         `json:"-"`
	Message   string         `json:"message,omitempty"`
	Paths     []string       `json:"paths,omitempty"`
	Note      *api.NoteInput `json:"note,omitempty"`
	At        time.Time      `json:"at"`
}

// version ends the file name of a note that has a key. Entries with the same ending are versions
// of one note on the server, which keeps a note and a decision under one key apart.
func (item spooled) version() string {
	if item.Note == nil || item.Note.Key == "" {
		return ""
	}
	where := item.Note.ProjectKey + "\n" + item.Workspace
	if item.Note.ProjectKey == "" {
		where = cmp.Or(item.ProjectID, item.SessionID).String()
	}
	return "-" + shortHash(string(item.Note.Kind)+"\n"+where+"\n"+item.Note.Key)
}

type markerEntry struct {
	Modified    time.Time `json:"modified"`
	Description string    `json:"description"`
	Type        string    `json:"type"`
	// Scope is where the name was last sent: empty for the project, else global.
	Scope string `json:"scope,omitempty"`
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func (s *hookState) markerPath(dir string) string {
	return filepath.Join(s.memory(), shortHash(filepath.Clean(dir))+".json")
}

func (s *hookState) LoadMarker(dir string) map[string]markerEntry {
	out := map[string]markerEntry{}
	raw, err := os.ReadFile(s.markerPath(dir))
	if err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func (s *hookState) SaveMarker(dir string, m map[string]markerEntry) error {
	if err := os.MkdirAll(s.memory(), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(s.markerPath(dir), raw, 0o600)
}

func (s *hookState) Spool(item spooled) error {
	name, err := s.hold(item)
	if err != nil {
		return err
	}
	return s.release(name)
}

var (
	errOlderInFlight = errors.New("another hook is sending an older version of this note")
	errSpoolBusy     = errors.New("another hook keeps the spool locked")
)

// lock makes the steps on the files of the spool one at a time. It is never held during a send,
// and the kernel frees it when a hook is killed. A file system without locks counts as free.
func (s *hookState) lock() (unlock func(), free bool) {
	dir, err := os.Open(s.spool())
	if err != nil {
		return func() {}, true
	}
	unlock = func() { _ = dir.Close() }
	for end := time.Now().Add(spoolLockWait); errors.Is(syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK); {
		if time.Now().After(end) {
			return unlock, false
		}
		time.Sleep(time.Millisecond)
	}
	return unlock, true
}

// hold writes an entry that is already claimed. It writes without the lock when it cannot get it,
// because a capture out of order is better than a lost one.
func (s *hookState) hold(item spooled) (name string, err error) {
	if err := os.MkdirAll(s.spool(), 0o700); err != nil {
		return "", err
	}
	unlock, _ := s.lock()
	defer unlock()
	item.At = s.now()
	raw, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	// Drain replays in filename order, so the name comes from the same clock
	// the payload does. A counter breaks the tie, because a test clock does
	// not move between two spools in one run.
	s.seq++
	name = fmt.Sprintf("%020d-%06d%s.json", s.now().UnixNano(), s.seq, item.version())
	return name, os.WriteFile(filepath.Join(s.spool(), name+".sending"), raw, 0o600)
}

// deliver sends a claimed entry and settles it. It claims the older versions first, so none can
// land after it, and drops them only once this one is stored or waits in the spool. An entry
// that fails waits when keep is set, or when it took the place of an older one, because the
// server may have stored it although the answer was lost.
func (s *hookState) deliver(name string, item spooled, keep bool, send func(spooled) error) error {
	older, err := s.claimOlder(name)
	if err == nil {
		err = send(item)
	}
	unlock, _ := s.lock()
	defer unlock()
	switch {
	case err == nil:
		s.drop(older...)
		s.drop(name)
	case rejected(err):
		_ = s.release(older...)
		s.drop(name)
	case keep || len(older) > 0:
		s.drop(older...)
		_ = s.release(name)
	default:
		s.drop(name)
	}
	return err
}

func (s *hookState) claimOlder(name string) (claimed []string, err error) {
	parts := strings.SplitN(name, "-", 3)
	if len(parts) < 3 {
		return nil, nil
	}
	unlock, free := s.lock()
	defer unlock()
	if !free {
		return nil, errSpoolBusy
	}
	entries, err := os.ReadDir(s.spool())
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		old := strings.TrimSuffix(e.Name(), ".sending")
		if old >= name || !strings.HasSuffix(old, "-"+parts[2]) {
			continue
		}
		if !s.claim(old) {
			_ = s.release(claimed...)
			return nil, errOlderInFlight
		}
		claimed = append(claimed, old)
	}
	return claimed, nil
}

// claim needs the lock. The time of the file is the time of the claim, and an older one was left by
// a killed hook.
func (s *hookState) claim(name string) bool {
	p := filepath.Join(s.spool(), name)
	now := s.now()
	if info, err := os.Stat(p + ".sending"); err == nil {
		if now.Sub(info.ModTime()) < spoolStaleSending {
			return false
		}
	} else if os.Rename(p, p+".sending") != nil {
		return false
	}
	return os.Chtimes(p+".sending", now, now) == nil
}

func (s *hookState) release(names ...string) error {
	var errs []error
	for _, name := range names {
		p := filepath.Join(s.spool(), name)
		errs = append(errs, os.Rename(p+".sending", p))
	}
	return errors.Join(errs...)
}

func (s *hookState) drop(names ...string) {
	for _, name := range names {
		_ = os.Remove(filepath.Join(s.spool(), name+".sending"))
	}
}

// Spooled requests replay oldest first and stop at the first failure, so order is kept. An entry is
// renamed to .sending while it is in flight, so two hooks draining at once never send
// the same request; one left behind by a killed hook is taken back after spoolStaleSending.
func (s *hookState) Drain(send func(spooled) error) (sent int, err error) {
	entries, err := os.ReadDir(s.spool())
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	cutoff := s.now().Add(-spoolMaxAge)
	tried := 0
	for _, e := range entries {
		if tried >= spoolDrainLimit {
			break
		}
		name := strings.TrimSuffix(e.Name(), ".sending")
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		unlock, free := s.lock()
		claimed := free && s.claim(name)
		unlock()
		if !free {
			return sent, errSpoolBusy
		}
		if !claimed {
			continue
		}
		var item spooled
		raw, err := os.ReadFile(filepath.Join(s.spool(), name+".sending"))
		if err != nil || json.Unmarshal(raw, &item) != nil || item.At.Before(cutoff) {
			s.drop(name)
			continue
		}
		tried++
		err = s.deliver(name, item, true, send)
		switch {
		case err == nil:
			sent++
		case !rejected(err) && !errors.Is(err, errOlderInFlight):
			return sent, err
		}
	}
	return sent, nil
}

// PruneSpool drops the entries past spoolMaxAge, which Drain never reaches while the server is down.
func (s *hookState) PruneSpool() {
	entries, _ := os.ReadDir(s.spool())
	cutoff := fmt.Sprintf("%020d", s.now().Add(-spoolMaxAge).UnixNano())
	for _, e := range entries {
		if e.Name() < cutoff {
			_ = os.Remove(filepath.Join(s.spool(), e.Name()))
		}
	}
}
