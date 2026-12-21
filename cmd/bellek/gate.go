package main

import (
	"encoding/json"
	"slices"

	"github.com/bellek-si/bellek/api"
)

// A session whose Bellek tools never loaded cannot read, so the gate opens
// after this many refusals instead of holding it for good. A refusal that
// cannot be counted is not made, for the same reason.
const gateRefusals = 3

const gateReadFirst = "This session has not read Bellek yet, and the briefing lists titles only. " +
	"Bellek holds this project's recorded tasks, decisions and notes. " +
	"Call memory_search with one or two of the user's own words, or memory_get with a task id the user named, and read what it finds. "

var gateReadTools = []string{api.ToolSearch.Name, api.ToolGet.Name, api.ToolTaskClaim.Name, api.ToolTaskNext.Name}

func (r *hookRunner) gated(in hookInput) (recallMarker, bool) {
	if in.AgentID != "" || !r.cfg.Recalls("gate") {
		return recallMarker{}, false
	}
	if _, ok := r.state.Load(in.SessionID); !ok {
		return recallMarker{}, false
	}
	m := r.state.Recalled(in.SessionID)
	return m, m.Instructed && !m.Consulted && m.Refused < gateRefusals
}

func (r *hookRunner) saveRecall(event, harnessID string, m recallMarker) bool {
	err := r.state.SaveRecalled(harnessID, m)
	if err != nil {
		r.warn(event, "recall marker not written: %v", err)
	}
	return err == nil
}

// gateTool counts the attempt to read as the read: PostToolUse does not fire
// for a call that failed, and a failing server must not hold the session.
func (r *hookRunner) gateTool(in hookInput) (bool, error) {
	m, gated := r.gated(in)
	if !gated || slices.Contains(r.harness.openTools, in.ToolName) {
		return false, nil
	}
	if r.harness.runsBellek(in) {
		return false, nil
	}
	if tool, ok := r.harness.bellekTool(in.ToolName); ok {
		if slices.Contains(gateReadTools, tool) {
			m.Consulted = true
			r.saveRecall("pre-tool-use", in.SessionID, m)
		}
		return false, nil
	}
	m.Refused++
	if !r.saveRecall("pre-tool-use", in.SessionID, m) {
		return false, nil
	}
	out := map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": r.harness.gateReason}}
	return true, json.NewEncoder(r.out).Encode(out)
}

func (r *hookRunner) gateStop(in hookInput) error {
	if in.StopHookActive {
		return nil
	}
	m, gated := r.gated(in)
	if !gated {
		return nil
	}
	m.Refused++
	if !r.saveRecall("stop", in.SessionID, m) {
		return nil
	}
	return json.NewEncoder(r.out).Encode(map[string]any{"decision": "block", "reason": r.harness.gateReason})
}
