package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/bellek-si/bellek/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func (f *hookFixture) editMemory(t *testing.T, session, dir, memoryType, modified, body string) {
	t.Helper()
	p := writeMemory(t, dir, "a", "A", memoryType, "2026-09-17T"+modified+":00.000Z", body)
	f.run(t, "tool-use", hookInput{SessionID: session, Cwd: "/repo", ToolName: "Write", ToolInput: json.RawMessage(`{"file_path":"` + p + `"}`)})
}

func (f *hookFixture) replay(t *testing.T) {
	t.Helper()
	f.run(t, "stop", hookInput{SessionID: "c", Cwd: "/repo", LastAssistantMessage: "done"})
	entries, err := os.ReadDir(f.state.spool())
	require.NoError(t, err)
	require.Empty(t, entries)
}

func bodies(notes []api.NoteInput) []string {
	var out []string
	for _, n := range notes {
		out = append(out, n.Body)
	}
	return out
}

func newSupersedeFixture(t *testing.T) (*hookFixture, string) {
	t.Helper()
	f := newHookFixture(t)
	dir := f.memoryDir(t)
	for _, session := range []string{"c", "d"} {
		f.run(t, "session-start", hookInput{SessionID: session, Cwd: "/repo"})
	}
	return f, dir
}

func TestHookNeverSendsAnOlderMemoryAfterANewerOne(t *testing.T) {
	for _, session := range []string{"c", "d"} {
		t.Run("queued by session "+session, func(t *testing.T) {
			f, dir := newSupersedeFixture(t)
			f.api.down = true
			f.editMemory(t, session, dir, "project", "10:00", "old")
			f.api.down = false
			f.editMemory(t, "c", dir, "project", "11:00", "new")
			f.replay(t)
			require.Equal(t, []string{"new"}, bodies(f.notes(t, api.KindNote, "a")))
		})
	}
}

func TestHookSessionStartWalkReplacesAQueuedMemory(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.api.down = true
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.api.down = false
	writeMemory(t, dir, "a", "A", "project", "2026-09-17T11:00:00.000Z", "new")

	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(context.Background(), drainMinLeft/2)
	defer cancel()
	f.run(t, "session-start", hookInput{SessionID: "e", Cwd: "/repo"})
	f.ctx = context.Background()
	f.replay(t)
	require.Equal(t, []string{"new"}, bodies(f.notes(t, api.KindNote, "a")))
}

func TestHookDropsAQueuedMoveWhenTheMemoryMovesBack(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.editMemory(t, "c", dir, "project", "10:00", "first")
	moves := &failMoves{hookAPI: f.r.api, err: errUnreachable}
	f.r.api = moves
	f.editMemory(t, "c", dir, "user", "11:00", "global")
	moves.err = nil
	f.editMemory(t, "c", dir, "project", "12:00", "back")
	f.replay(t)

	latest := latestOf(f.notes(t, api.KindNote, "a"))
	require.Equal(t, "back", latest.Body)
	require.NotContains(t, latest.Tags, api.TagRemoved)
	require.Contains(t, latestOf(f.globalNotes(t, api.KindNote, "a")).Tags, api.TagRemoved)
}

func TestHookQueuesAMemoryWhileAnotherHookSendsAnOlderOne(t *testing.T) {
	for name, failure := range map[string]error{"sent": nil, "failed": errUnreachable} {
		t.Run(name, func(t *testing.T) {
			f, dir := newSupersedeFixture(t)
			f.api.down = true
			f.editMemory(t, "c", dir, "project", "10:00", "old")
			f.api.down = false

			_, err := newHookState(f.state.root).Drain(func(item spooled) error {
				f.editMemory(t, "d", dir, "project", "11:00", "new")
				if failure != nil {
					return failure
				}
				return f.r.send(f.ctx, item)
			})
			require.ErrorIs(t, err, failure)
			f.replay(t)
			require.Equal(t, []string{"old", "new"}, bodies(f.notes(t, api.KindNote, "a")))
		})
	}
}

func TestSpoolDrainHoldsANoteWhileAnotherHookSendsAnOlderOne(t *testing.T) {
	state := newHookState(t.TempDir())
	session := uuid.New()
	for _, body := range []string{"old", "new"} {
		note := api.NoteInput{Kind: api.KindNote, Key: "a", Body: body}
		require.NoError(t, state.Spool(spooled{Op: "note", SessionID: session, Note: &note}))
	}
	var sent []string
	_, err := state.Drain(func(item spooled) error {
		if item.Note.Body == "old" {
			n, err := newHookState(state.root).Drain(func(spooled) error { return errors.New("sent too early") })
			require.NoError(t, err)
			require.Zero(t, n)
		}
		sent = append(sent, item.Note.Body)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{"old", "new"}, sent)
}

type lostAnswer struct {
	hookAPI
	err error
}

func (a *lostAnswer) Note(ctx context.Context, in api.NoteInput) (*api.Node, error) {
	n, err := a.hookAPI.Note(ctx, in)
	if a.err != nil {
		return nil, a.err
	}
	return n, err
}

func TestHookDropsAnOlderMemoryWhenTheAnswerToTheNewerOneIsLost(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.api.down = true
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.api.down = false
	lost := &lostAnswer{hookAPI: f.r.api, err: errUnreachable}
	f.r.api = lost
	f.editMemory(t, "c", dir, "project", "11:00", "new")
	lost.err = nil
	f.replay(t)
	require.Equal(t, []string{"new", "new"}, bodies(f.notes(t, api.KindNote, "a")))
}

func TestHookKeepsAQueuedMemoryWhenTheServerRefusesTheNewerOne(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.api.down = true
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.api.down = false
	f.api.refused["a"] = errInvalid("refused")
	f.editMemory(t, "c", dir, "project", "11:00", "new")
	delete(f.api.refused, "a")
	f.replay(t)
	require.Equal(t, []string{"old"}, bodies(f.notes(t, api.KindNote, "a")))
}

func TestHookReplacesOnlyTheSameNoteInTheQueue(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.r.gitOps.remote = func(context.Context, string) string { return "github.com/acme/other" }
	f.run(t, "session-start", hookInput{SessionID: "other", Cwd: "/other"})
	id, other := f.session(t, "c").ID, f.session(t, "other").ID

	f.api.down = true
	f.run(t, "prompt", hookInput{SessionID: "c", Cwd: "/repo", Prompt: "a"})
	f.run(t, "stop", hookInput{SessionID: "c", Cwd: "/repo", LastAssistantMessage: "a"})
	f.run(t, "tool-use", hookInput{SessionID: "c", Cwd: "/repo", ToolName: "Write", ToolInput: json.RawMessage(`{"file_path":"/repo/a"}`)})
	f.run(t, "pre-compact", hookInput{SessionID: "c", Cwd: "/repo", Trigger: "auto"})
	f.editMemory(t, "other", dir, "project", "10:00", "other project")
	f.api.down = false
	for _, note := range []api.NoteInput{
		{SessionID: id, Kind: api.KindNote, Key: "b", Body: "other key"},
		{SessionID: id, Kind: api.KindDecision, Key: "a", Body: "other kind"},
		{SessionID: id, Kind: api.KindNote, Key: "a", ProjectKey: api.GlobalProjectKey, Body: "other scope"},
	} {
		require.NoError(t, f.state.Spool(spooled{Op: "note", SessionID: id, ProjectID: f.state.Project("c"), Note: &note}))
	}

	f.editMemory(t, "c", dir, "project", "11:00", "new")
	f.replay(t)
	require.Equal(t, []string{"note:a", "prompt:a", "progress:a", "artifacts:a", "note:", "note:a", "note:b", "note:a", "note:a", "progress:done"}, f.api.sent)
	require.Equal(t, []string{"other project"}, bodies(f.api.byID(other).Notes))
}

func TestHookKeepsAQueuedMemoryOfAnotherSessionWhenTheProjectIsUnknown(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.r.gitOps.remote = func(context.Context, string) string { return "github.com/acme/other" }
	f.run(t, "session-start", hookInput{SessionID: "other", Cwd: "/other"})
	for _, session := range []string{"c", "other"} {
		p, _ := f.state.projectPath(session)
		require.NoError(t, os.Remove(p))
	}
	f.api.down = true
	f.editMemory(t, "other", dir, "project", "10:00", "other project")
	f.api.down = false
	f.editMemory(t, "c", dir, "project", "11:00", "new")
	f.replay(t)
	require.Equal(t, []string{"other project"}, bodies(f.session(t, "other").Notes))
}

func TestHookSessionStartWalkQueuesAMemoryThatReplacedAnOlderOne(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	f.api.down = true
	f.editMemory(t, "c", dir, "project", "10:00", "old")
	f.api.down = false
	writeMemory(t, dir, "a", "A", "project", "2026-09-17T11:00:00.000Z", "new")
	lost := &lostAnswer{hookAPI: f.r.api, err: errUnreachable}
	f.r.api = lost

	var cancel context.CancelFunc
	f.ctx, cancel = context.WithTimeout(context.Background(), drainMinLeft/2)
	defer cancel()
	f.run(t, "session-start", hookInput{SessionID: "e", Cwd: "/repo"})
	f.ctx = context.Background()
	lost.err = nil
	f.replay(t)
	require.Equal(t, []string{"new", "new"}, bodies(f.notes(t, api.KindNote, "a")))
}

func TestSpoolPutsBackEveryOlderNoteWhenOneIsInFlight(t *testing.T) {
	state := newHookState(t.TempDir())
	session := uuid.New()
	version := func(body string) spooled {
		return spooled{Op: "note", SessionID: session, Note: &api.NoteInput{Kind: api.KindNote, Key: "a", Body: body}}
	}
	require.NoError(t, state.Spool(version("first")))
	second, err := state.hold(version("second"))
	require.NoError(t, err)
	third, err := state.hold(version("third"))
	require.NoError(t, err)
	err = state.deliver(third, version("third"), true, func(spooled) error { return errors.New("sent too early") })
	require.ErrorIs(t, err, errOlderInFlight)
	require.NoError(t, state.release(second))

	var sent []string
	_, err = state.Drain(func(item spooled) error { sent = append(sent, item.Note.Body); return nil })
	require.NoError(t, err)
	require.Equal(t, []string{"first", "second", "third"}, sent)
}

func TestHookSendsAMemoryTheSpoolCannotHold(t *testing.T) {
	f, dir := newSupersedeFixture(t)
	require.NoError(t, os.RemoveAll(f.state.spool()))
	require.NoError(t, os.WriteFile(f.state.spool(), []byte("not a directory"), 0o600))
	f.editMemory(t, "c", dir, "project", "10:00", "body")
	require.Equal(t, []string{"body"}, bodies(f.notes(t, api.KindNote, "a")))
	require.Contains(t, f.logs[0], "a has no copy in the spool")

	f.api.down, f.logs = true, nil
	f.editMemory(t, "c", dir, "project", "11:00", "lost")
	require.Contains(t, f.logs[len(f.logs)-1], "a not sent")
	require.Contains(t, f.logs[len(f.logs)-1], "connection refused")
}

func TestOmpNeverSendsAnOlderMemoryAfterANewerOne(t *testing.T) {
	const lesson = "Run make first"
	t.Run("learned again", func(t *testing.T) {
		f, in := newOmpFixture(t)
		in.Memories = []ompMemory{{Content: lesson, Context: "old"}}
		f.api.down = true
		f.sync(t, in)
		f.api.down = false
		in.Memories[0].Context = "new"
		f.sync(t, in)
		f.sync(t, hookInput{SessionID: in.SessionID, Cwd: in.Cwd})
		require.Equal(t, []string{lesson + "\n\nContext: new"}, bodies(f.api.noteLog))
	})
	t.Run("removed from the file", func(t *testing.T) {
		f, in, sync := newOmpMemory(t, "learned.md")
		sync("- " + lesson + "\n- two\n")
		f.api.down = true
		f.sync(t, hookInput{SessionID: in.SessionID, Cwd: in.Cwd, Memories: []ompMemory{{Content: lesson}}})
		f.api.down = false
		sync("- two\n")
		f.sync(t, hookInput{SessionID: in.SessionID, Cwd: in.Cwd})
		require.Contains(t, latestOf(f.api.noteLog).Body, "Removed from Omp memory on "+time.Now().UTC().Format(time.DateOnly))
	})
}
