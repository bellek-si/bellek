package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bellek-si/bellek/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newOmpMemory(t *testing.T, name string) (*hookFixture, hookInput, func(text string) []api.NoteInput) {
	t.Helper()
	f, in := newOmpFixture(t)
	path := filepath.Join(t.TempDir(), name)
	in.MemoryFiles = []string{path}
	return f, in, func(text string) []api.NoteInput {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return f.sync(t, in)
	}
}

func (f *hookFixture) sync(t *testing.T, in hookInput) []api.NoteInput {
	t.Helper()
	before := len(f.api.noteLog)
	f.run(t, "memory", in)
	require.Empty(t, f.out.String())
	return f.api.noteLog[before:]
}

func TestOmpLessonsBecomeOneNoteEach(t *testing.T) {
	_, _, sync := newOmpMemory(t, "learned.md")
	notes := sync("# Lessons\n\n- Run make web-install first _(context: CI failed without it)_\n- The key is token=sk-ant-api03-abcdefghijklmnopqrstuvwxyz\n\nprose\n")
	require.Len(t, notes, 2)
	first := notes[0]
	require.True(t, strings.HasPrefix(first.Key, "omp-lesson-"), first.Key)
	require.Equal(t, "Run make web-install first", first.Title)
	require.Equal(t, "Run make web-install first\n\nContext: CI failed without it", first.Body)
	require.Equal(t, []string{"memory", "lesson"}, first.Tags)
	require.True(t, api.SyncedMemory(first.Props))
	require.Empty(t, first.ProjectKey)
	require.Empty(t, first.Visibility, "the server starts a synced memory private")
	require.NotContains(t, notes[1].Title+notes[1].Body, "sk-ant")

	again := sync("- A new one\n- Run make web-install first _(context: CI failed without it)_\n- The key is token=sk-ant-api03-abcdefghijklmnopqrstuvwxyz\n")
	require.Len(t, again, 1, "a lesson is sent once")
	require.Equal(t, "A new one", again[0].Title)
}

func TestOmpLessonRemovedByHandIsRetired(t *testing.T) {
	f, in, sync := newOmpMemory(t, "learned.md")
	sent := sync("- one\n- two\n")
	gone := sync("- two\n")
	require.Len(t, gone, 1)
	require.Equal(t, sent[0].Key, gone[0].Key)
	require.Equal(t, "one", gone[0].Title)
	require.Contains(t, gone[0].Tags, api.TagRemoved)
	require.Contains(t, gone[0].Body, "Removed from Omp memory on ")
	require.True(t, api.SyncedMemory(gone[0].Props))

	require.Equal(t, sent[0].Key, sync("- one\n- two\n")[0].Key, "a lesson that comes back is sent again")

	require.NoError(t, os.Remove(in.MemoryFiles[0]))
	require.Empty(t, f.sync(t, in), "a file that is gone says nothing about its lessons")
	require.Empty(t, f.logs, "Omp writes the file with the first lesson, so a missing one is no error")
}

func TestOmpLessonDroppedByTheCapStays(t *testing.T) {
	_, _, sync := newOmpMemory(t, "learned.md")
	var lines []string
	for i := range ompLessonCap {
		lines = append(lines, fmt.Sprintf("- lesson %d", i))
	}
	require.Len(t, sync(strings.Join(lines, "\n")), ompLessonCap)
	notes := sync("- newest\n" + strings.Join(lines[:ompLessonCap-1], "\n"))
	require.Len(t, notes, 1)
	require.Equal(t, "newest", notes[0].Title)

	gone := sync("- newest\n" + strings.Join(lines[:ompLessonCap-2], "\n"))
	require.Len(t, gone, 1, "the lesson the cap dropped before is not retired")
	require.Equal(t, fmt.Sprintf("lesson %d", ompLessonCap-2), gone[0].Title)
}

func TestOmpPrivateBlockHidesEveryLessonInIt(t *testing.T) {
	_, _, sync := newOmpMemory(t, "learned.md")
	notes := sync("- open\n<private>\n- hidden one\n- hidden two\n</private>\n- also open\n<private>\n- hidden three\n")
	require.Len(t, notes, 2)
	require.Equal(t, "open", notes[0].Title)
	require.Equal(t, "also open", notes[1].Title)
}

func TestOmpLessonKeepsItsTitleWhenItsContextEndsInASecret(t *testing.T) {
	_, _, sync := newOmpMemory(t, "learned.md")
	notes := sync("- List every migration _(context: token=hunter2hunter2)_\n- Tag the release _(context: password=hunter2hunter2)_")
	require.Len(t, notes, 2)
	require.Equal(t, "List every migration", notes[0].Title)
	require.Equal(t, "List every migration\n\nContext: token=[redacted:env]", notes[0].Body)
	require.Equal(t, "Tag the release", notes[1].Title)
}

func TestOmpLessonHiddenByRedactionIsNotRetired(t *testing.T) {
	for name, hides := range map[string]string{
		"a key header":           "- never paste -----BEGIN PRIVATE KEY----- in a note\n",
		"an open private marker": "- three\n<private>\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, sync := newOmpMemory(t, "learned.md")
			require.Len(t, sync("- one\n- two\n"), 2)
			for _, note := range sync(hides + "- one\n- two\n") {
				require.NotContains(t, note.Tags, api.TagRemoved)
			}
			require.Len(t, sync("- two\n"), 2, "a lesson that is gone is still retired")
		})
	}
}

func TestOmpFileWithoutLessonsRetiresNone(t *testing.T) {
	_, _, sync := newOmpMemory(t, "learned.md")
	require.Len(t, sync("- one\n- two\n"), 2)
	require.Empty(t, sync(""))
	require.Len(t, sync("- two\n"), 1, "the next lesson list still retires the missing one")
}

func TestOmpSyncReadsOnlyMemoryFiles(t *testing.T) {
	f, in := newOmpFixture(t)
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		return path
	}
	other := write("report.md", "- not a memory")
	link := filepath.Join(dir, "learned.md")
	require.NoError(t, os.Symlink(other, link))
	in.MemoryFiles = []string{other, link, dir, write("style.md", strings.Repeat("x ", ompFileMaxBytes)), write("product.md", "sells widgets")}

	notes := f.sync(t, in)
	require.Len(t, notes, 1, "a refused file does not stop the rest")
	require.Equal(t, "Omp memory: product", notes[0].Title)
}

func TestOmpDocumentIsOneNotePerCheckout(t *testing.T) {
	f, in, sync := newOmpMemory(t, "architecture.md")
	notes := sync("# Architecture\n\n- Postgres only\n- password=hunter2hunter2\n")
	require.Len(t, notes, 1)
	require.Equal(t, "Omp memory: architecture", notes[0].Title)
	require.Equal(t, []string{"memory", "architecture"}, notes[0].Tags)
	require.Contains(t, notes[0].Body, "Postgres only")
	require.NotContains(t, notes[0].Body, "hunter2")

	require.Empty(t, f.sync(t, in), "an unchanged file is not sent")
	require.Empty(t, sync(" \n"), "an empty file is not a memory")
	changed := sync("# Architecture\n\n- Postgres and S3\n")
	require.Len(t, changed, 1)
	require.Equal(t, notes[0].Key, changed[0].Key)

	other := in
	other.MemoryFiles = []string{filepath.Join(t.TempDir(), "architecture.md")}
	require.NoError(t, os.WriteFile(other.MemoryFiles[0], []byte("- Postgres and S3"), 0o600))
	require.NotEqual(t, notes[0].Key, f.sync(t, other)[0].Key, "two checkouts of one project do not overwrite each other")
}

func TestOmpStoredMemories(t *testing.T) {
	f, in := newOmpFixture(t)
	long := strings.Repeat("ş", 300)
	in.Memories = []ompMemory{
		{Content: "Deploys go through\nthe release tag", Context: "told by the user", Scope: "project"},
		{Content: "Answer in English", Scope: "global"},
		{Content: "  "},
		{Content: "<private>nothing else</private>"},
		{Content: long},
	}
	notes := f.sync(t, in)
	require.Len(t, notes, 3)
	require.Equal(t, "Deploys go through the release tag", notes[0].Title)
	require.Equal(t, "Deploys go through\nthe release tag\n\nContext: told by the user", notes[0].Body)
	require.Empty(t, notes[0].ProjectKey)
	require.Equal(t, api.GlobalProjectKey, notes[1].ProjectKey)
	require.Equal(t, strings.Repeat("ş", ompTitleMaxLen-1)+"…", notes[2].Title)
	require.Equal(t, long, notes[2].Body)

	in.Memories = in.Memories[:1]
	require.Equal(t, notes[0].Key, f.sync(t, in)[0].Key, "the same memory stored twice is one note")
}

func TestOmpStoredMemoryIsRedactedAndFitsTheServer(t *testing.T) {
	f, in := newOmpFixture(t)
	in.Memories = []ompMemory{
		{Content: "Staging uses password=hunter2hunter2", Context: "seen in token=sk-ant-api03-abcdefghijklmnopqrstuvwxyz"},
		{Content: strings.Repeat("long ", api.MaxBodyBytes/5), Context: strings.Repeat("why ", api.MaxBodyBytes/4)},
	}
	notes := f.sync(t, in)
	require.Len(t, notes, 2)
	require.NotContains(t, notes[0].Title+notes[0].Body, "hunter2")
	require.Contains(t, notes[0].Body, "\n\nContext: seen in ")
	require.NotContains(t, notes[0].Body, "sk-ant")
	require.LessOrEqual(t, len(notes[1].Body), api.MaxBodyBytes)
	require.Contains(t, notes[1].Body, "\n\nContext: why ")
}

func TestOmpMemoryReadsWhatTheExtensionSends(t *testing.T) {
	f, in := newOmpFixture(t)
	path := filepath.Join(t.TempDir(), "learned.md")
	require.NoError(t, os.WriteFile(path, []byte("- from the file\n"), 0o600))
	raw := fmt.Sprintf(`{"session_id":%q,"cwd":%q,"memories":[{"content":"from the call","context":"why","scope":"global"}],"memory_files":[%q]}`, in.SessionID, in.Cwd, path)
	var sent hookInput
	require.NoError(t, json.Unmarshal([]byte(raw), &sent))

	notes := f.sync(t, sent)
	require.Len(t, notes, 2)
	require.Equal(t, "from the call\n\nContext: why", notes[0].Body)
	require.Equal(t, api.GlobalProjectKey, notes[0].ProjectKey)
	require.Equal(t, "from the file", notes[1].Body)
}

func TestOmpMemoryIsKeptWhenTheServerIsAway(t *testing.T) {
	f, in, sync := newOmpMemory(t, "learned.md")
	f.api.failNotes = 1
	require.Empty(t, sync("- one\n- two\n"))
	require.Len(t, f.sync(t, in), 2, "the next sync sends what the last could not")

	in.MemoryFiles, in.Memories = nil, []ompMemory{{Content: "three"}}
	f.api.failNotes = 1
	require.Empty(t, f.sync(t, in))
	first := f.api.requestIDs[len(f.api.requestIDs)-1]
	require.NotEqual(t, uuid.Nil, first)
	in.Memories = nil
	replayed := f.sync(t, in)
	require.Len(t, replayed, 1, "a memory with no file waits in the spool")
	require.Equal(t, first, replayed[0].RequestID)
}

func TestOmpMemoryReplaysTheSpoolAfterItsOwnNotes(t *testing.T) {
	f, in, sync := newOmpMemory(t, "style.md")
	require.NoError(t, f.state.Spool(spooled{Op: "progress", SessionID: f.session(t, in.SessionID).ID, Message: "queued"}))
	f.api.failNotes = 1
	require.Empty(t, sync("tabs"))
	require.Empty(t, f.api.sent, "a file that failed stops the replay")
	require.Len(t, names(t, f.state.spool()), 1, "the next sync reads the file again, so its note does not wait")

	notes := f.sync(t, in)
	require.Len(t, notes, 1)
	require.Equal(t, []string{"note:" + notes[0].Key, "progress:queued"}, f.api.sent)
}

func TestOmpSyncCutShortGoesOnWhereItStopped(t *testing.T) {
	f, in, sync := newOmpMemory(t, "learned.md")
	two, _ := ompMemoryNote(f.session(t, in.SessionID).ID, ompMemory{Content: "two"})
	f.api.refused[two.Key] = errUnreachable
	require.Len(t, sync("- one\n- two\n"), 1)
	delete(f.api.refused, two.Key)
	rest := f.sync(t, in)
	require.Len(t, rest, 1, "a lesson that arrived is not sent again")
	require.Equal(t, "two", rest[0].Title)

	f.api.failNotes = 1
	require.Empty(t, sync("- one\n"))
	gone := f.sync(t, in)
	require.Len(t, gone, 1, "a removal that failed is sent by the next sync")
	require.Contains(t, gone[0].Tags, api.TagRemoved)

	f, in, sync = newOmpMemory(t, "style.md")
	f.api.failNotes = 1
	require.Empty(t, sync("tabs"))
	require.Len(t, f.sync(t, in), 1, "a document that failed is sent by the next sync")
}

func TestOmpMemoryRefusedByTheServerDoesNotStopTheRest(t *testing.T) {
	f, _, sync := newOmpMemory(t, "learned.md")
	first, _ := ompMemoryNote(f.session(t, "0199a1b2-0000-7000-8000-000000000001").ID, ompMemory{Content: "one"})
	f.api.refused = map[string]error{first.Key: errInvalid("refused")}
	require.Len(t, sync("- one\n- two\n"), 1)
	require.Empty(t, sync("- one\n- two\n"))
}

func TestOmpMemoryRespectsTheSettingAndTheHarness(t *testing.T) {
	f, in := newOmpFixture(t)
	in.Memories = []ompMemory{{Content: "one"}}

	unrecorded := in
	unrecorded.SessionID = "other"
	require.Empty(t, f.sync(t, unrecorded))

	f.r.harness = claudeCode
	require.Empty(t, f.sync(t, in))
	f.r.harness = omp

	f.r.cfg.Capture = []string{"prompts"}
	require.Empty(t, f.sync(t, in))
}
