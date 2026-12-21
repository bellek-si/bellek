package main

import (
	"testing"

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
