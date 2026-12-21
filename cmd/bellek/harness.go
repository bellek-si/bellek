package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/bellek-si/bellek/api"
)

// harness is what differs between the coding agents that run the hooks. The
// capture, the redaction, the spool and the gate are the same for all of them.
type harness struct {
	kind        string
	label       string
	shellTool   string
	editTools   []string
	editedPaths func(input map[string]any) []string
	// mcpTool is the tool's own name inside the name the harness gives an MCP tool, else empty.
	mcpTool     func(name string) string
	openTools   []string
	gateReason  string
	sessionName func(transcriptPath string) string
}

var claudeCode = &harness{
	kind:        api.AgentClaudeCode,
	label:       "claude code",
	shellTool:   "Bash",
	editTools:   []string{"Edit", "Write", "MultiEdit", "NotebookEdit"},
	editedPaths: claudeEditedPaths,
	mcpTool:     claudeMCPTool,
	openTools:   []string{"ToolSearch", "Skill"},
	gateReason: gateReadFirst + "The tools are named mcp__<server>__memory_search and mcp__<server>__memory_get; load them with ToolSearch when they are deferred. " +
		"When no Bellek tool is available, tell the user.",
	sessionName: transcriptName,
}

var harnesses = []*harness{claudeCode}

func harnessKinds() string {
	kinds := make([]string, len(harnesses))
	for i, h := range harnesses {
		kinds[i] = h.kind
	}
	return strings.Join(kinds, ", ")
}

func harnessOf(kind string) (*harness, error) {
	if kind == "" {
		return nil, errors.New("bellek hook: --harness is required, one of: " + harnessKinds() +
			". A plugin that calls the hook without it is older than this bellek: update the Bellek plugin, then restart the session")
	}
	for _, h := range harnesses {
		if h.kind == kind {
			return h, nil
		}
	}
	return nil, fmt.Errorf("bellek hook: unknown harness %q, want one of: %s", kind, harnessKinds())
}

func (h *harness) bellekTool(name string) (string, bool) {
	tool := h.mcpTool(name)
	return tool, slices.ContainsFunc(api.Tools, func(t api.Tool) bool { return t.Name == tool })
}

func (h *harness) endSummary(reason string) string {
	if reason == "" {
		return "session ended by " + h.label
	}
	return "session ended by " + h.label + ": " + reason
}

func claudeMCPTool(name string) string {
	if !strings.HasPrefix(name, "mcp__") {
		return ""
	}
	return name[strings.LastIndex(name, "__")+2:]
}

func claudeEditedPaths(input map[string]any) []string {
	var out []string
	for _, key := range []string{"file_path", "notebook_path"} {
		if p, ok := input[key].(string); ok {
			out = append(out, p)
		}
	}
	edits, _ := input["edits"].([]any)
	for _, e := range edits {
		m, _ := e.(map[string]any)
		if p, ok := m["file_path"].(string); ok {
			out = append(out, p)
		}
	}
	return out
}
