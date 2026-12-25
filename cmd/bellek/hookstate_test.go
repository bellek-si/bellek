package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bellek-si/bellek/api"
	"github.com/bellek-si/bellek/internal/config"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestHookStateWritersReportADirectoryTheyCannotCreate(t *testing.T) {
	tests := []struct {
		name  string
		block func(s *hookState) string
		write func(s *hookState) error
	}{
		{"session mapping", func(s *hookState) string { return s.sessions() }, func(s *hookState) error {
			return s.Save("c", uuid.New())
		}},
		{"session name", func(s *hookState) string { return s.sessions() }, func(s *hookState) error {
			return s.SaveName("c", "calm-heron")
		}},
		{"memory marker", func(s *hookState) string { return s.memory() }, func(s *hookState) error {
			return s.SaveMarker("/repo", map[string]markerEntry{"a": {Description: "A"}})
		}},
		{"recall marker", func(s *hookState) string { return s.recall() }, func(s *hookState) error {
			return s.SaveRecalled("c", recallMarker{Files: []string{"a.go"}})
		}},
		{"spool", func(s *hookState) string { return s.spool() }, func(s *hookState) error {
			return s.Spool(spooled{Op: "progress", Message: "did it"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newHookState(t.TempDir())
			require.NoError(t, os.WriteFile(tt.block(s), []byte("not a directory"), 0o600))
			require.Error(t, tt.write(s), "a state directory that cannot be made is reported, not swallowed")
		})
	}
}

func TestSpoolRefusesACaptureItCannotSerialise(t *testing.T) {
	s := newHookState(t.TempDir())
	note := api.NoteInput{Key: "open-channel", Props: map[string]any{"handle": make(chan int)}}

	require.Error(t, s.Spool(spooled{Op: "note", SessionID: uuid.New(), Note: &note}))
	entries, err := os.ReadDir(s.spool())
	require.NoError(t, err)
	require.Empty(t, entries, "nothing half written is left for the next drain")
}

func TestDrainReportsASpoolItCannotRead(t *testing.T) {
	s := newHookState(t.TempDir())
	require.NoError(t, os.WriteFile(s.spool(), []byte("not a directory"), 0o600))

	sent, err := s.Drain(func(spooled) error { return errors.New("nothing should be sent") })
	require.Error(t, err, "a missing spool is not a failure, a broken one is")
	require.Zero(t, sent)
}

func TestDrainSendsNoMoreThanTheLimit(t *testing.T) {
	s := newHookState(t.TempDir())
	for i := 0; i < spoolDrainLimit+2; i++ {
		require.NoError(t, s.Spool(spooled{Op: "progress", Message: fmt.Sprint(i)}))
	}

	var seen []string
	sent, err := s.Drain(func(item spooled) error { seen = append(seen, item.Message); return nil })
	require.NoError(t, err)
	require.Equal(t, spoolDrainLimit, sent)
	require.Equal(t, "0", seen[0], "the oldest go first")
	entries, err := os.ReadDir(s.spool())
	require.NoError(t, err)
	require.Len(t, entries, 2, "the rest wait for the next hook")
}

func TestDrainLeavesEntriesItCannotClaim(t *testing.T) {
	clock := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		setup func(t *testing.T, s *hookState)
	}{
		{
			name: "another hook holds the claim name",
			setup: func(t *testing.T, s *hookState) {
				require.NoError(t, os.WriteFile(filepath.Join(s.spool(), "a.json"), []byte(`{"op":"progress"}`), 0o600))
				require.NoError(t, os.Mkdir(filepath.Join(s.spool(), "a.json.sending"), 0o700))
			},
		},
		{
			name: "a directory the hook did not put there",
			setup: func(t *testing.T, s *hookState) {
				require.NoError(t, os.Mkdir(filepath.Join(s.spool(), "c.json"), 0o700))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newHookState(t.TempDir())
			s.now = func() time.Time { return clock }
			require.NoError(t, os.MkdirAll(s.spool(), 0o700))
			tt.setup(t, s)
			before := names(t, s.spool())

			sent, err := s.Drain(func(spooled) error { return errors.New("nothing should be sent") })
			require.NoError(t, err)
			require.Zero(t, sent)
			require.Equal(t, before, names(t, s.spool()), "the drain leaves what it cannot claim exactly as it found it")
		})
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

type noteHook struct {
	hookAPI
	note func(api.NoteInput) (*api.Node, error)
}

func (a noteHook) Note(_ context.Context, in api.NoteInput) (*api.Node, error) { return a.note(in) }

func TestHookKilledAfterTheServerStoredAMemoryNeverReplaysAnOlderOneLast(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.api.down = true
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.api.down = false
	f.r.api = noteHook{f.api, func(in api.NoteInput) (*api.Node, error) {
		_, err := f.api.Note(f.ctx, in)
		require.NoError(t, err)
		panic("killed")
	}}
	require.Panics(t, func() { f.editMemory(t, "c", dir, "project", "11:00", "new") })

	f.r.api = f.api
	f.state.now = func() time.Time { return time.Now().Add(2 * spoolStaleSending) }
	f.replay(t)
	require.Equal(t, "new", latestOf(f.notes(t, api.KindNote, "a")).Body)
}

func TestHookNeverQueuesAMemoryBehindANewerOneSentMeanwhile(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.r.api = noteHook{f.api, func(api.NoteInput) (*api.Node, error) {
		f.r.api = f.api
		f.editMemory(t, "d", dir, "project", "11:00", "new")
		return nil, errUnreachable
	}}
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.replay(t)
	require.Equal(t, "new", latestOf(f.notes(t, api.KindNote, "a")).Body)
}

func TestHookKeepsAQueuedGlobalMemoryOfAnotherWorkspace(t *testing.T) {
	for name, change := range map[string]func(*config.Config){
		"another server": func(c *config.Config) { c.ServerURL = "https://other.example" },
		"another key":    func(c *config.Config) { c.Token = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f, dir := newSupersedeFixture(t)
			f.r.cfg.ServerURL, f.r.cfg.Token = "https://one.example", "one"
			f.api.down = true
			f.editMemory(t, "c", dir, "user", "10:00", "first workspace")
			f.api.down = false
			change(f.r.cfg)
			f.editMemory(t, "c", dir, "user", "11:00", "second workspace")
			f.replay(t)
			require.ElementsMatch(t, []string{"first workspace", "second workspace"}, bodies(f.globalNotes(t, api.KindNote, "a")))
		})
	}
}

func TestHookPrunesTheSpoolWhileTheServerIsDown(t *testing.T) {
	for event, in := range map[string]hookInput{
		"session-start": {SessionID: "new", Cwd: "/repo"},
		"prompt":        {SessionID: "c", Cwd: "/repo", Prompt: "hi"},
	} {
		t.Run(event, func(t *testing.T) {
			f := newHookFixture(t)
			f.run(t, "session-start", hookInput{SessionID: "c", Cwd: "/repo"})
			for _, age := range []time.Duration{spoolMaxAge + 2*time.Hour, spoolMaxAge + time.Hour, spoolMaxAge - time.Hour} {
				f.state.now = func() time.Time { return time.Now().Add(-age) }
				require.NoError(t, f.state.Spool(spooled{Op: "progress", Message: "queued"}))
			}
			f.state.now = time.Now
			queued := names(t, f.state.spool())
			killed := filepath.Join(f.state.spool(), queued[0])
			require.NoError(t, os.Rename(killed, killed+".sending"))

			f.api.down = true
			_ = f.r.run(f.ctx, event, in)
			left := names(t, f.state.spool())
			require.Contains(t, left, queued[2])
			require.NotContains(t, left, queued[1])
			require.NotContains(t, left, queued[0]+".sending")
		})
	}
}

func TestHookReplacesAMemoryAKilledHookLeftBehind(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.api.down = true
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.api.down = false
	left := filepath.Join(f.state.spool(), names(t, f.state.spool())[0])
	stale := time.Now().Add(-2 * spoolStaleSending)
	require.NoError(t, os.Rename(left, left+".sending"))
	require.NoError(t, os.Chtimes(left+".sending", stale, stale))

	f.editMemory(t, "c", dir, "project", "11:00", "new")
	require.Equal(t, []string{"new"}, bodies(f.notes(t, api.KindNote, "a")))
	require.Empty(t, names(t, f.state.spool()))
}

func noteVersion(session uuid.UUID, body string) spooled {
	return spooled{Op: "note", SessionID: session, Note: &api.NoteInput{Kind: api.KindNote, Key: "a", Body: body}}
}

func TestSpoolStaleClaimIsTakenBackByOneHookOnly(t *testing.T) {
	a := newHookState(t.TempDir())
	b, c := newHookState(a.root), newHookState(a.root)
	session := uuid.New()
	left, err := a.hold(noteVersion(session, "old"))
	require.NoError(t, err)
	stale := time.Now().Add(-2 * spoolStaleSending)
	require.NoError(t, os.Chtimes(filepath.Join(a.spool(), left+".sending"), stale, stale))

	var stored []string
	store := func(item spooled) error { stored = append(stored, item.Note.Body); return nil }
	a.now = func() time.Time {
		// The claim reads the clock before it looks at the file, and no other hook may claim meanwhile.
		sent, err := b.Drain(store)
		require.ErrorIs(t, err, errSpoolBusy)
		require.Zero(t, sent)
		return time.Now()
	}
	unlock, free := a.lock()
	require.True(t, free)
	require.True(t, a.claim(left))
	unlock()
	a.now = time.Now

	sent, err := b.Drain(store)
	require.NoError(t, err)
	require.Zero(t, sent, "the claim is fresh again")
	item := noteVersion(session, "new")
	name, err := c.hold(item)
	require.NoError(t, err)
	require.ErrorIs(t, c.deliver(name, item, true, store), errOlderInFlight)
	require.NoError(t, a.deliver(left, noteVersion(session, "old"), true, store))
	_, err = b.Drain(store)
	require.NoError(t, err)
	require.Equal(t, []string{"old", "new"}, stored)
}

func TestSpoolNeverStoresANoteNamedEarlierAfterANewerOne(t *testing.T) {
	a := newHookState(t.TempDir())
	b := newHookState(a.root)
	session := uuid.New()
	var stored []string
	store := func(item spooled) error { stored = append(stored, item.Note.Body); return nil }
	calls := 0
	a.now = func() time.Time {
		now := time.Now()
		// The second read of the clock names the file, which is written only afterwards.
		if calls++; calls == 2 {
			item := noteVersion(session, "new")
			name, err := b.hold(item)
			require.NoError(t, err)
			require.ErrorIs(t, b.deliver(name, item, true, store), errSpoolBusy)
		}
		return now
	}
	item := noteVersion(session, "old")
	name, err := a.hold(item)
	require.NoError(t, err)
	require.NoError(t, a.deliver(name, item, true, store))
	_, err = b.Drain(store)
	require.NoError(t, err)
	require.Equal(t, []string{"old", "new"}, stored)
}

func TestSpoolKeepsACaptureWhileAnotherHookHoldsTheLock(t *testing.T) {
	a := newHookState(t.TempDir())
	b := newHookState(a.root)
	require.NoError(t, a.Spool(spooled{Op: "progress", Message: "first"}))
	unlock, free := a.lock()
	require.True(t, free)
	require.NoError(t, b.Spool(spooled{Op: "progress", Message: "second"}))
	_, err := b.Drain(func(spooled) error { return errors.New("sent too early") })
	require.ErrorIs(t, err, errSpoolBusy)
	unlock()

	var sent []string
	_, err = b.Drain(func(item spooled) error { sent = append(sent, item.Message); return nil })
	require.NoError(t, err)
	require.Equal(t, []string{"first", "second"}, sent)
}
