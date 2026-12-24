package api

import "github.com/google/uuid"

type SessionStartInput struct {
	ProjectKey string `json:"projectKey,omitempty"`
	RepoRemote string `json:"repoRemote,omitempty"`
	// RepoID names a repository that has no remote address, and RepoName keys
	// the project made for it.
	RepoID    string `json:"repoId,omitempty"`
	RepoName  string `json:"repoName,omitempty"`
	AgentKind string `json:"agentKind"`
	AgentID   string `json:"agentId,omitempty"`
	Branch    string `json:"branch,omitempty"`
	MaxTokens int    `json:"maxTokens,omitempty"`
	// HarnessSessionID resumes the session in the harness that started it.
	HarnessSessionID string `json:"harnessSessionId,omitempty"`
}

type Session struct {
	ID        uuid.UUID      `json:"id"`
	Key       string         `json:"key"`
	ProjectID uuid.UUID      `json:"projectId"`
	Status    SessionStatus  `json:"status"`
	Props     map[string]any `json:"props"`
}

type Briefing struct {
	Markdown  string `json:"markdown"`
	Truncated bool   `json:"truncated"`
	// Notice is one line the server adds while the workspace's free plan is full.
	Notice string `json:"notice,omitempty"`
}

type SessionStartResult struct {
	Session  Session  `json:"session"`
	Briefing Briefing `json:"briefing"`
}

type SessionEndInput struct {
	Summary string `json:"summary,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type SessionLocationInput struct {
	RepoRemote string `json:"repoRemote"`
	RepoID     string `json:"repoId,omitempty"`
	Branch     string `json:"branch,omitempty"`
}

type PromptInput struct {
	Message    string      `json:"message"`
	AckSignals []uuid.UUID `json:"ackSignals,omitempty"`
	// RequestID is made once per capture and sent again on every resend, so
	// the server stores the capture once per session. An older server ignores it.
	RequestID uuid.UUID `json:"requestId,omitzero"`
}

type SignalKind string

const (
	SignalInfo     SignalKind = "info"
	SignalRequest  SignalKind = "request"
	SignalResponse SignalKind = "response"
	SignalAlert    SignalKind = "alert"
)

func (k SignalKind) Valid() bool {
	switch k {
	case SignalInfo, SignalRequest, SignalResponse, SignalAlert:
		return true
	}
	return false
}

type Signal struct {
	ID             uuid.UUID  `json:"id"`
	FromSessionKey string     `json:"fromSessionKey"`
	FromFocusKey   string     `json:"fromFocusKey"`
	FromFocus      string     `json:"fromFocus,omitempty"`
	Kind           SignalKind `json:"kind"`
	ThreadID       string     `json:"threadId"`
	Message        string     `json:"message"`
}

type PromptResult struct {
	Turn              int      `json:"turn"`
	PreviousTurnFiles int      `json:"previousTurnFiles"`
	PreviousTurnNoted bool     `json:"previousTurnNoted"`
	Related           []Ref    `json:"related"`
	Signals           []Signal `json:"signals"`
	Focus             *Ref     `json:"focus,omitempty"`
	FocusTurn         int      `json:"focusTurn,omitempty"`
}

type ArtifactsInput struct {
	Paths     []string  `json:"paths"`
	RequestID uuid.UUID `json:"requestId,omitzero"`
}

type SessionRef struct {
	Key        string `json:"key"`
	FocusKey   string `json:"focusKey"`
	Focus      string `json:"focus,omitempty"`
	AgentID    string `json:"agentId"`
	Branch     string `json:"branch"`
	AgoSeconds int    `json:"agoSeconds"`
}

type Artifact struct {
	Key      string       `json:"key"`
	Title    string       `json:"title"`
	Links    []Ref        `json:"links"`
	Sessions []SessionRef `json:"sessions"`
}

type ArtifactsResult struct {
	Items []Artifact `json:"items"`
}

// ProgressInput carries a turn's closing message and, when it changed, the name the
// harness gave the session.
type ProgressInput struct {
	Message   string    `json:"message"`
	Name      string    `json:"name,omitempty"`
	RequestID uuid.UUID `json:"requestId,omitzero"`
}
