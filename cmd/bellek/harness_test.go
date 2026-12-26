package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/bellek-si/bellek/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestHookCommandNeedsAKnownHarness(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("BELLEK_URL", "http://127.0.0.1:1")
	t.Setenv("BELLEK_STATE_DIR", t.TempDir())
	const start = `{"session_id":"claude-1","cwd":"/repo"}`

	out, err := runWithStdin(t, start, "hook", "session-start")
	require.ErrorContains(t, err, "--harness is required, one of: claudeCode")
	require.ErrorContains(t, err, "update the Bellek plugin", "an older plugin calls the hook without the flag")
	require.Empty(t, out)

	out, err = runWithStdin(t, start, "hook", "--harness", "vim", "session-start")
	require.ErrorContains(t, err, `unknown harness "vim", want one of: claudeCode`)
	require.Empty(t, out)

	t.Setenv("BELLEK_TOKEN", "")
	_, err = runWithStdin(t, start, "hook", "--harness", "vim", "session-start")
	require.ErrorContains(t, err, "unknown harness", "a broken config must not hide a malformed call")
}

func TestClaudeCodeGateReasonSaysWhatToCall(t *testing.T) {
	for _, want := range []string{
		"This session has not read Bellek yet",
		"mcp__<server>__memory_search",
		"mcp__<server>__memory_get",
		"load them with ToolSearch",
		"When no Bellek tool is available, tell the user.",
	} {
		require.Contains(t, claudeCode.gateReason, want)
	}
}

func TestHarnessKindsAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, h := range harnesses {
		require.False(t, seen[h.kind], h.kind)
		seen[h.kind] = true
		got, err := harnessOf(h.kind)
		require.NoError(t, err)
		require.Same(t, h, got)
	}
}

func TestOmpGateReasonSaysWhatToCall(t *testing.T) {
	for _, want := range []string{
		"This session has not read Bellek yet",
		"mcp__<server>_memory_search",
		"mcp__<server>_memory_get",
		"commands in bash",
		"When no Bellek tool is available, tell the user.",
	} {
		require.Contains(t, omp.gateReason, want)
	}
}

func TestOmpMCPTool(t *testing.T) {
	for name, want := range map[string]string{
		"mcp__bellek_memory_search":        "memory_search",
		"mcp__bellek_bellek_memory_search": "memory_search",
		"mcp__my_server_task_claim":        "task_claim",
		"mcp__other_memory_lookup":         "",
		"mcp__other_submemory_search":      "",
		"memory_search":                    "",
		"other_memory_search":              "",
		"bash":                             "",
	} {
		require.Equal(t, want, ompMCPTool(name), name)
	}
}

func TestOmpShellMCPTool(t *testing.T) {
	for command, want := range map[string]string{
		"mcp__bellek_memory_search --q auth": "memory_search",
		"  mcp__bellek_memory_get --help":    "memory_get",
		"mcp-bellek memory_search --q auth":  "memory_search",
		"mcp-bellek memory search --q auth":  "memory_search",
		"mcp-bellek":                         "",
		"mcp-bellek --help":                  "",
		"mcp__other_lookup --q auth":         "",
		"echo mcp__bellek_memory_search":     "",
		"grep memory_search docs":            "",
		"":                                   "",
	} {
		require.Equal(t, want, ompShellMCPTool(command), command)
	}
}

func newOmpFixture(t *testing.T) (*hookFixture, hookInput) {
	t.Helper()
	f := newHookFixture(t)
	f.r.harness = omp
	f.r.cfg.Recall = []string{"prompt", "gate"}
	in := hookInput{SessionID: "0199a1b2-0000-7000-8000-000000000001", Cwd: t.TempDir()}
	f.run(t, "session-start", in)
	f.out.Reset()
	return f, in
}

func TestOmpGateLetsABellekCommandInBashThrough(t *testing.T) {
	f, in := newOmpFixture(t)
	f.prompt(t, in, "where does the log work stand")
	call := func(tool, command string) string {
		c := in
		c.ToolName, c.ToolUseID = tool, "call_1"
		c.ToolInput, _ = json.Marshal(map[string]string{"command": command})
		f.run(t, "pre-tool-use", c)
		defer f.out.Reset()
		return f.out.String()
	}
	require.Contains(t, call("bash", "ls"), "They are commands in bash")
	require.Empty(t, call("bash", "mcp__bellek_memory_search --q log"))
	require.NotEmpty(t, call("bash", "ls"), "the shell line alone is not the read, the call it makes is")
	require.Empty(t, call("mcp__bellek_memory_search", ""))
	require.Empty(t, call("bash", "ls"))
}

func TestOmpSessionIsRecordedAsOmp(t *testing.T) {
	f, in := newOmpFixture(t)
	s := f.session(t, in.SessionID)
	require.Equal(t, api.AgentOmp, s.Start.AgentKind)
	require.Equal(t, in.SessionID, s.Start.HarnessSessionID)

	edit := in
	edit.ToolName, edit.ToolUseID = "edit", "call_1"
	edit.ToolInput, _ = json.Marshal(map[string][]string{"paths": {filepath.Join(in.Cwd, "a.go"), filepath.Join(in.Cwd, "b.go")}})
	f.run(t, "tool-use", edit)
	require.Equal(t, [][]string{{"a.go", "b.go"}}, s.Artifacts)

	stop := in
	stop.LastAssistantMessage, stop.SessionName, stop.StopHookActive = "Done.", "Fix the log", true
	f.run(t, "stop", stop)
	require.Equal(t, "Fix the log", f.state.LoadName(in.SessionID))

	end := in
	end.Reason = "exit"
	f.run(t, "session-end", end)
	require.Equal(t, "session ended by omp: exit", s.EndReason)
}

func TestOmpHookCommandReadsItsOwnStateAndTheSessionName(t *testing.T) {
	setConfigEnv(t)
	dir := t.TempDir()
	t.Setenv("BELLEK_STATE_DIR", dir)
	var got api.ProgressInput
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	t.Setenv("BELLEK_URL", srv.URL)
	require.NoError(t, newHookState(filepath.Join(dir, "omp")).Save("omp-1", uuid.New()))

	_, err := runWithStdin(t, `{"session_id":"omp-1","cwd":"/repo","session_name":"Fix the log","last_assistant_message":"Done.","stop_hook_active":true}`, "hook", "--harness", "omp", "stop")
	require.NoError(t, err)
	require.NotEqual(t, uuid.Nil, got.RequestID)
	got.RequestID = uuid.Nil
	require.Equal(t, api.ProgressInput{Message: "Done.", Name: "Fix the log"}, got)
}

func TestOmpSessionLeavesClaudeCodeMemoryAlone(t *testing.T) {
	f := newHookFixture(t)
	p := writeMemory(t, f.memoryDir(t), "tone", "d", "project", "2026-12-01T10:00:00Z", "Be brief.")
	in := hookInput{SessionID: "o", Cwd: "/repo"}

	f.r.harness = omp
	f.run(t, "session-start", in)
	edit := in
	edit.ToolName, edit.ToolInput = "write", json.RawMessage(`{"paths":[`+mustJSON(t, p)+`]}`)
	f.run(t, "tool-use", edit)
	require.Empty(t, f.api.noteLog)

	f.r.harness = claudeCode
	in.SessionID = "c"
	f.run(t, "session-start", in)
	require.NotEmpty(t, f.api.noteLog, "the same folder is synced for Claude Code")
}

func TestHarnessesKeepTheirSessionsApart(t *testing.T) {
	root := t.TempDir()
	t.Setenv("BELLEK_STATE_DIR", root)
	claude, other := defaultHookState(claudeCode.stateDir), defaultHookState(omp.stateDir)
	require.Equal(t, filepath.Join(root, "sessions"), claude.sessions(), "a session live during an upgrade keeps its file")
	id := uuid.New()
	require.NoError(t, other.Save("same", id))
	_, ok := claude.Load("same")
	require.False(t, ok)
	require.NoError(t, other.SaveRecalled("same", recallMarker{Consulted: true}))
	require.False(t, claude.Recalled("same").Consulted)
	require.NoError(t, other.SaveSnapshot("same", "call_1", bashSnapshot{}))
	_, ok = claude.TakeSnapshot("same", "call_1")
	require.False(t, ok)
	require.Equal(t, claude.spool(), other.spool(), "either agent sends what the other could not")
}
