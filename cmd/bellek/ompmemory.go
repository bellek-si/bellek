package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bellek-si/bellek/api"
	"github.com/bellek-si/bellek/client"
	"github.com/bellek-si/bellek/internal/markdown"
	"github.com/bellek-si/bellek/internal/redact"
	"github.com/google/uuid"
)

const (
	ompLessonsFile = "learned.md"
	ompLesson      = "lesson"
	// Omp drops the oldest lesson once the file holds this many.
	ompLessonCap    = 100
	ompFileMaxBytes = 1 << 20
	ompTitleMaxLen  = 200
	ompMemoryPrefix = "omp-"
)

var ompDocuments = []string{"architecture.md", "product.md", "style.md"}

// ompMemory is one memory a retain or learn call stored outside a file.
type ompMemory struct {
	Content string `json:"content"`
	Context string `json:"context"`
	Scope   string `json:"scope"`
}

var (
	ompLessonContext = regexp.MustCompile(`^(.*) _\(context: (.*)\)_$`)
	ompContextEnd    = regexp.MustCompile(`(?m)\)_$`)
)

func (r *hookRunner) syncOmpMemory(ctx context.Context, in hookInput) error {
	id, ok := r.state.Load(in.SessionID)
	if !ok || r.harness.claudeMemory || !r.cfg.Captures("memory") {
		return nil
	}
	failed := false
	for _, m := range in.Memories {
		note, ok := ompMemoryNote(id, m)
		if !ok {
			continue
		}
		if _, err := r.api.Note(ctx, note); err != nil {
			r.spool(spooled{Op: "note", SessionID: id, Note: &note}, err)
			failed = true
		}
	}
	for _, path := range in.MemoryFiles {
		if err := r.syncOmpFile(ctx, id, path); err != nil && !errors.Is(err, os.ErrNotExist) {
			r.warn("memory", "sync of %s stopped: %v", path, err)
			failed = true
		}
	}
	if !failed {
		r.drain(ctx)
	}
	return nil
}

func ompNote(id uuid.UUID, key, title, memoryType, body string) api.NoteInput {
	return api.NoteInput{
		SessionID: id, Key: key, Kind: api.KindNote, Title: title, Body: body,
		Tags: []string{"memory", memoryType}, Props: map[string]any{"source": api.OmpMemorySource, "memoryType": memoryType},
	}
}

// ompMemoryNote takes its key from the text, so a memory stored twice is one note.
func ompMemoryNote(id uuid.UUID, m ompMemory) (api.NoteInput, bool) {
	content := strings.TrimSpace(redact.Text(m.Content, api.MaxBodyBytes/2))
	if content == "" {
		return api.NoteInput{}, false
	}
	title := []rune(api.OneLine(content))
	if len(title) > ompTitleMaxLen {
		title = append(title[:ompTitleMaxLen-1], '…')
	}
	body := content
	if about := strings.TrimSpace(redact.Text(m.Context, api.MaxContextBytes)); about != "" {
		body += "\n\nContext: " + about
	}
	n := ompNote(id, ompMemoryPrefix+ompLesson+"-"+shortHash(content), string(title), ompLesson, body)
	if m.Scope == markdown.ScopeGlobal {
		n.ProjectKey = api.GlobalProjectKey
	}
	return n, true
}

func (r *hookRunner) syncOmpFile(ctx context.Context, id uuid.UUID, path string) error {
	lessons := filepath.Base(path) == ompLessonsFile
	if !lessons && !slices.Contains(ompDocuments, filepath.Base(path)) {
		return errors.New("not a memory file of Omp")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > ompFileMaxBytes {
		return errors.New("not a regular file of at most 1 MiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	marker := r.state.LoadMarker(path)
	if lessons {
		err = r.syncOmpLessons(ctx, id, marker, string(raw))
	} else {
		err = r.syncOmpDocument(ctx, id, marker, path, string(raw))
	}
	return errors.Join(err, r.state.SaveMarker(path, marker))
}

func ompLessons(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		if lesson, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok {
			out = append(out, lesson)
		}
	}
	return out
}

func (r *hookRunner) syncOmpLessons(ctx context.Context, id uuid.UUID, marker map[string]markerEntry, text string) error {
	seen := map[string]bool{}
	written := len(ompLessons(text))
	// The whole file is redacted before the split, because a private block can span lines.
	// The space keeps a secret that ends a context from taking the closing mark with it.
	lessons := ompLessons(redact.Text(ompContextEnd.ReplaceAllString(text, " )_"), 0))
	for _, content := range lessons {
		m := ompMemory{Content: content}
		if parts := ompLessonContext.FindStringSubmatch(content); parts != nil {
			m.Content, m.Context = parts[1], parts[2]
		}
		note, ok := ompMemoryNote(id, m)
		if !ok {
			continue
		}
		seen[note.Key] = true
		if _, sent := marker[note.Key]; sent {
			continue
		}
		if err := r.sendOmpNote(ctx, note); err != nil {
			return err
		}
		marker[note.Key] = markerEntry{Description: note.Title, Type: ompLesson}
	}
	// Omp may still be writing a file with no lessons, and a lesson that redaction hid is not removed.
	if written == 0 || len(lessons) < written {
		return nil
	}
	for key, e := range marker {
		if seen[key] {
			continue
		}
		// A full file drops its oldest lesson by itself, so there a missing one is still true.
		if written >= ompLessonCap {
			delete(marker, key)
			continue
		}
		note := ompNote(id, key, e.Description, e.Type, "Removed from Omp memory on "+r.state.now().UTC().Format(time.DateOnly)+".")
		note.Tags = append(note.Tags, api.TagRemoved)
		if err := r.sendOmpNote(ctx, note); err != nil {
			return err
		}
		delete(marker, key)
	}
	return nil
}

// syncOmpDocument puts the machine and the folder in the key, because Omp keeps
// one such file per checkout and they would overwrite each other in one project.
func (r *hookRunner) syncOmpDocument(ctx context.Context, id uuid.UUID, marker map[string]markerEntry, path, text string) error {
	body := strings.TrimSpace(redact.Text(text, api.MaxBodyBytes))
	if body == "" {
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(path), ".md")
	host, _ := os.Hostname()
	key := ompMemoryPrefix + name + "-" + shortHash(host+"\n"+filepath.Dir(path))
	version := shortHash(body)
	if marker[key].Description == version {
		return nil
	}
	if err := r.sendOmpNote(ctx, ompNote(id, key, "Omp memory: "+name, name, body)); err != nil {
		return err
	}
	marker[key] = markerEntry{Description: version, Type: name}
	return nil
}

func (r *hookRunner) sendOmpNote(ctx context.Context, note api.NoteInput) error {
	_, err := r.api.Note(ctx, note)
	if client.IsCode(err, api.CodeValidation) {
		r.warn("memory", "skipped %s: %v", note.Key, err)
		return nil
	}
	return err
}
