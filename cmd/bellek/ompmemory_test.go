package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bellek-si/bellek/api"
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

func TestOmpMemoryIsKeptWhenTheServerIsAway(t *testing.T) {
	f, in, sync := newOmpMemory(t, "learned.md")
	f.api.failNotes = 1
	require.Empty(t, sync("- one\n- two\n"))
	require.Len(t, f.sync(t, in), 2, "the next sync sends what the last could not")

	in.MemoryFiles, in.Memories = nil, []ompMemory{{Content: "three"}}
	f.api.failNotes = 1
	require.Empty(t, f.sync(t, in))
	in.Memories = nil
	require.Len(t, f.sync(t, in), 1, "a memory with no file waits in the spool")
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
