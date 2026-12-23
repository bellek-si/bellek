package main

import (
	"encoding/json"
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
	mcpTool func(name string) string
	// shellMCPTool is the tool a shell command runs, for a harness that offers MCP tools as commands.
	shellMCPTool func(command string) string
	openTools    []string
	gateReason   string
	sessionName  func(in hookInput) string
	// stateDir keeps the sessions of a harness apart from the others, whose ids it does not know.
	stateDir     string
	claudeMemory bool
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
	sessionName:  func(in hookInput) string { return transcriptName(in.TranscriptPath) },
	claudeMemory: true,
}

var omp = &harness{
	kind:         api.AgentOmp,
	label:        "omp",
	shellTool:    "bash",
	editTools:    []string{"edit", "write", "apply_patch"},
	editedPaths:  ompEditedPaths,
	mcpTool:      ompMCPTool,
	shellMCPTool: ompShellMCPTool,
	gateReason: gateReadFirst + "They are commands in bash, named mcp__<server>_memory_search and mcp__<server>_memory_get; --help shows the flags of one. " +
		"Call them as tools when they are in your tool list instead. When no Bellek tool is available, tell the user.",
	sessionName: func(in hookInput) string { return in.SessionName },
	stateDir:    "omp",
}

var harnesses = []*harness{claudeCode, omp}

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
	return tool, isBellekTool(tool)
}

func isBellekTool(name string) bool {
	return slices.ContainsFunc(api.Tools, func(t api.Tool) bool { return t.Name == name })
}

// runsBellek is true for a shell call that starts with a Bellek tool. The harness
// reports the tool it runs as a call of its own, which is the one that opens the gate.
func (h *harness) runsBellek(in hookInput) bool {
	if h.shellMCPTool == nil || in.ToolName != h.shellTool {
		return false
	}
	var input struct {
		Command string `json:"command"`
	}
	return json.Unmarshal(in.ToolInput, &input) == nil && h.shellMCPTool(input.Command) != ""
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

// ompMCPTool reads mcp__<server>_<tool>, where nothing marks the end of the server's name.
func ompMCPTool(name string) string {
	if !strings.HasPrefix(name, "mcp__") {
		return ""
	}
	for _, t := range api.Tools {
		if strings.HasSuffix(name, "_"+t.Name) {
			return t.Name
		}
	}
	return ""
}

// ompShellMCPTool also reads mcp-<server> <tool>, the one command Omp makes of a server
// with many tools, whose tool name may come split at its first underscore.
func ompShellMCPTool(command string) string {
	words := strings.Fields(command)
	if len(words) == 0 {
		return ""
	}
	if tool := ompMCPTool(words[0]); tool != "" {
		return tool
	}
	if !strings.HasPrefix(words[0], "mcp-") {
		return ""
	}
	for n := 2; n <= min(3, len(words)); n++ {
		if tool := strings.Join(words[1:n], "_"); isBellekTool(tool) {
			return tool
		}
	}
	return ""
}

func ompEditedPaths(input map[string]any) []string {
	paths, _ := input["paths"].([]any)
	var out []string
	for _, p := range paths {
		if s, ok := p.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
