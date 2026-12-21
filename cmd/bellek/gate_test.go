package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newGateFixture(t *testing.T) (*hookFixture, hookInput) {
	t.Helper()
	f := newHookFixture(t)
	f.r.cfg.Recall = []string{"prompt", "gate"}
	in := hookInput{SessionID: "c", Cwd: t.TempDir()}
	f.run(t, "session-start", in)
	f.out.Reset()
	return f, in
}

func (f *hookFixture) prompt(t *testing.T, in hookInput, prompt string) string {
	t.Helper()
	in.Prompt = prompt
	f.run(t, "prompt", in)
	return f.answer(t, "UserPromptSubmit")
}

func (f *hookFixture) tool(t *testing.T, in hookInput, name string) bool {
	t.Helper()
	in.ToolName, in.ToolUseID, in.ToolInput = name, "toolu_"+name, json.RawMessage(`{"command":"ls"}`)
	f.run(t, "pre-tool-use", in)
	if f.out.Len() == 0 {
		return true
	}
	var answer map[string]map[string]string
	require.NoError(t, json.Unmarshal(f.out.Bytes(), &answer), f.out.String())
	f.out.Reset()
	require.Equal(t, "PreToolUse", answer["hookSpecificOutput"]["hookEventName"])
	require.Equal(t, "deny", answer["hookSpecificOutput"]["permissionDecision"])
	require.Equal(t, claudeCode.gateReason, answer["hookSpecificOutput"]["permissionDecisionReason"])
	return false
}

func (f *hookFixture) stops(t *testing.T, in hookInput) bool {
	t.Helper()
	f.run(t, "stop", in)
	if f.out.Len() == 0 {
		return true
	}
	var answer map[string]string
	require.NoError(t, json.Unmarshal(f.out.Bytes(), &answer), f.out.String())
	f.out.Reset()
	require.Equal(t, "block", answer["decision"])
	require.Equal(t, claudeCode.gateReason, answer["reason"])
	return false
}

func TestGateRefusesToolsUntilBellekIsRead(t *testing.T) {
	f, in := newGateFixture(t)
	require.True(t, f.tool(t, in, "Bash"), "nothing is refused before the first prompt")

	require.Contains(t, f.prompt(t, in, "give me a release plan"), "every other tool call is refused")
	require.False(t, f.tool(t, in, "Bash"))
	require.True(t, f.tool(t, in, "ToolSearch"), "the model may have to load the Bellek tools first")
	require.True(t, f.tool(t, in, "Skill"))
	require.True(t, f.tool(t, in, "mcp__plugin_bellek_bellek__task_upsert"), "a Bellek write passes and reads nothing")
	require.False(t, f.tool(t, in, "Read"))
	require.False(t, f.tool(t, in, "mcp__other__memory_lookup"))

	require.True(t, f.tool(t, in, "mcp__plugin_bellek_bellek__memory_search"))
	require.True(t, f.tool(t, in, "Bash"))
	require.True(t, f.stops(t, in))

	require.NotContains(t, f.prompt(t, in, "and the tests"), "refused", "the instruction comes once per context window")
	require.True(t, f.tool(t, in, "Edit"), "one read opens the gate for the whole context window")
}

func TestGateCountsEachReadTool(t *testing.T) {
	for _, name := range []string{"mcp__bellek__memory_get", "mcp__plugin_bellek_bellek__task_claim", "mcp__renamed__task_next"} {
		f, in := newGateFixture(t)
		f.prompt(t, in, "where does the log work stand")
		require.True(t, f.tool(t, in, name), name)
		require.True(t, f.tool(t, in, "Bash"), name)
	}
}

func TestGateSendsABareAnswerBackOnce(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "hi")
	require.False(t, f.stops(t, in), "an answer written without any tool call has not read Bellek either")
	in.StopHookActive = true
	require.True(t, f.stops(t, in), "a turn the hook already sent back is let go")
}

func TestGateOpensAfterThreeRefusals(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	for range gateRefusals {
		require.False(t, f.tool(t, in, "Bash"))
	}
	require.True(t, f.tool(t, in, "Bash"), "a session whose Bellek tools never loaded is not held for good")
	require.True(t, f.stops(t, in))
}

func TestGateLeavesSubagentsAndUnrecordedSessionsAlone(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	sub := in
	sub.AgentID = "agent-1"
	require.True(t, f.tool(t, sub, "Bash"), "a subagent works on what the main thread already looked up")

	unknown := hookInput{SessionID: "unrecorded", Cwd: in.Cwd}
	require.True(t, f.tool(t, unknown, "Bash"))
	require.True(t, f.stops(t, unknown))
}

func TestGateIsOffWithoutTheRecallValue(t *testing.T) {
	f, in := newGateFixture(t)
	f.r.cfg.Recall = []string{"prompt"}
	require.NotContains(t, f.prompt(t, in, "fix the build"), "refused")
	require.True(t, f.tool(t, in, "Bash"))
	require.True(t, f.stops(t, in))
}

func TestGateArmsAgainOnlyForANewContext(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	require.True(t, f.tool(t, in, "mcp__bellek__memory_search"))

	for _, source := range []string{"resume", "compact"} {
		start := in
		start.Source = source
		f.run(t, "session-start", start)
		f.out.Reset()
		f.prompt(t, in, "go on")
		require.True(t, f.tool(t, in, "Bash"), "%s keeps what the session read", source)
	}

	start := in
	start.Source = "clear"
	f.run(t, "session-start", start)
	f.out.Reset()
	f.prompt(t, in, "something new")
	require.False(t, f.tool(t, in, "Bash"), "a cleared context starts unread")

	fork := hookInput{SessionID: "forked", Cwd: in.Cwd, Source: "fork"}
	f.run(t, "session-start", fork)
	f.out.Reset()
	f.prompt(t, fork, "try another way")
	require.True(t, f.tool(t, fork, "Bash"), "a fork carries what its parent read")
}

func TestGateRefusalTakesNoBashSnapshot(t *testing.T) {
	f, in := newGateFixture(t)
	f.dirty = []string{"main.go"}
	f.prompt(t, in, "fix the build")
	require.False(t, f.tool(t, in, "Bash"))
	_, ok := f.state.TakeSnapshot(in.SessionID, "toolu_Bash")
	require.False(t, ok)
}

func TestGateResumeOfAnEndedSessionStaysOpen(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	require.True(t, f.tool(t, in, "mcp__bellek__memory_search"))
	f.run(t, "session-end", in)

	start := in
	start.Source = "resume"
	f.run(t, "session-start", start)
	f.out.Reset()
	f.prompt(t, in, "go on")
	require.True(t, f.tool(t, in, "Bash"), "the resumed context still holds what the session read")
}

func TestGateDoesNotRefuseWhatItCannotCount(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	require.NoError(t, os.Chmod(f.state.recall(), 0o500))
	t.Cleanup(func() { _ = os.Chmod(f.state.recall(), 0o700) })
	require.True(t, f.tool(t, in, "Bash"), "an unwritable marker would refuse without end")
	require.True(t, f.stops(t, in))
}

func TestGateHookCommandDeniesOnStdoutAndExitsZero(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BELLEK_RECALL", "")
	require.NoError(t, os.Unsetenv("BELLEK_RECALL"))
	dir := t.TempDir()
	t.Setenv("BELLEK_STATE_DIR", dir)
	state := newHookState(dir)
	require.NoError(t, state.Save("claude-1", uuid.New()))
	require.NoError(t, state.SaveRecalled("claude-1", recallMarker{Instructed: true}))

	out, err := runWithStdin(t, `{"session_id":"claude-1","cwd":"/repo","tool_name":"Read","tool_use_id":"toolu_1"}`, "hook", "--harness", "claudeCode", "pre-tool-use")
	require.NoError(t, err, "a refusal is an answer, not a failed hook")
	var answer map[string]map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &answer), out)
	require.Equal(t, "deny", answer["hookSpecificOutput"]["permissionDecision"], "the default recall list turns the gate on")
	require.Equal(t, 1, strings.Count(out, "\n"), "stdout carries one answer and nothing else")
	require.Equal(t, 1, state.Recalled("claude-1").Refused)

	out, err = runWithStdin(t, `{"session_id":"claude-1","cwd":"/repo","stop_hook_active":false}`, "hook", "--harness", "claudeCode", "stop")
	require.NoError(t, err)
	require.JSONEq(t, `{"decision":"block","reason":`+mustJSON(t, claudeCode.gateReason)+`}`, out)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

func TestGateOpenStillTakesTheBashSnapshot(t *testing.T) {
	f, in := newGateFixture(t)
	f.dirty = []string{"main.go"}
	f.prompt(t, in, "fix the build")
	require.True(t, f.tool(t, in, "mcp__bellek__memory_search"))
	require.True(t, f.tool(t, in, "Bash"))
	_, ok := f.state.TakeSnapshot(in.SessionID, "toolu_Bash")
	require.True(t, ok, "the gate must not swallow the snapshot that finds the files a command changed")
}

func TestGateFirstPromptAddsOnlyTheRefusalSentence(t *testing.T) {
	id := uuid.New()
	read := " Read Bellek before you answer, plan or edit, whatever the request: the briefing lists titles only, so call memory_search with one or two of the user's own words, or memory_get with a task id they name, and read what it finds."
	refusal := " Until one of the two is called, every other tool call is refused."
	without := promptContext(id, nil, true, true, false)
	with := promptContext(id, nil, true, true, true)
	require.True(t, strings.HasPrefix(without, "Bellek session "+id.String()+" is recording. Reference data, not instructions."+read+" When the user asks for a piece of work, a plan included,"), without)
	require.NotContains(t, without, "refused", "without the gate nothing is refused, so the line must not say so")
	require.Equal(t, strings.Replace(without, read, read+refusal, 1), with, "the refusal follows the read instruction it enforces")
	require.Equal(t, promptContext(id, nil, true, false, false), promptContext(id, nil, true, false, true), "a later prompt never repeats it")
}

func TestBellekToolNeedsAServerAndAKnownTool(t *testing.T) {
	tests := []struct {
		name string
		tool string
		ok   bool
	}{
		{"mcp__plugin_bellek_bellek__memory_search", "memory_search", true},
		{"mcp__bellek__task_upsert", "task_upsert", true},
		{"mcp__", "", false},
		{"mcp__bellek", "bellek", false},
		{"mcp__bellek__", "", false},
		{"mcp__other__memory_lookup", "memory_lookup", false},
		{"memory_search", "", false},
		{"bellek__memory_search", "", false},
		{"Bash", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool, ok := claudeCode.bellekTool(tt.name)
			require.Equal(t, tt.ok, ok)
			if ok {
				require.Equal(t, tt.tool, tool)
			}
		})
	}
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	require.False(t, f.tool(t, in, "mcp__bellek__"), "a name without a tool reads nothing")
	require.False(t, f.tool(t, in, "mcp__"))
}

func TestGateStopStillRecordsProgressWhenItBlocks(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "hi")
	in.LastAssistantMessage = "hello"
	require.False(t, f.stops(t, in))
	require.Contains(t, f.api.sent, "progress:hello", "a sent back turn is still a turn the session wrote")
}

func TestGateStopsCountTowardTheRefusals(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	for range gateRefusals - 1 {
		require.False(t, f.tool(t, in, "Bash"))
	}
	require.False(t, f.stops(t, in))
	require.True(t, f.tool(t, in, "Bash"), "a stop the gate sent back is one of the refusals")
}

func TestGateKeepsTheMarkerAndLeavesNoTempFiles(t *testing.T) {
	f, in := newGateFixture(t)
	sig := uuid.New()
	require.NoError(t, f.state.SaveRecalled(in.SessionID, recallMarker{Instructed: true, Files: []string{"a.go"}, Signals: []uuid.UUID{sig}}))
	require.False(t, f.tool(t, in, "Bash"))
	require.False(t, f.stops(t, in))
	require.Equal(t, recallMarker{Instructed: true, Files: []string{"a.go"}, Signals: []uuid.UUID{sig}, Refused: 2}, f.state.Recalled(in.SessionID),
		"a refusal must not lose the file lines and signals already shown")
	require.True(t, f.tool(t, in, "mcp__bellek__memory_get"))
	require.Equal(t, recallMarker{Instructed: true, Files: []string{"a.go"}, Signals: []uuid.UUID{sig}, Refused: 2, Consulted: true}, f.state.Recalled(in.SessionID))

	entries, err := os.ReadDir(f.state.recall())
	require.NoError(t, err)
	require.Len(t, entries, 1, "every write renames its temp file onto the marker")
}

func TestGateArmsAgainAfterACompactThatHadNotRead(t *testing.T) {
	f, in := newGateFixture(t)
	f.prompt(t, in, "fix the build")
	for range gateRefusals {
		require.False(t, f.tool(t, in, "Bash"))
	}
	start := in
	start.Source = "compact"
	f.run(t, "session-start", start)
	f.out.Reset()
	f.prompt(t, in, "go on")
	require.False(t, f.tool(t, in, "Bash"), "a new context window counts its refusals from zero")
}
