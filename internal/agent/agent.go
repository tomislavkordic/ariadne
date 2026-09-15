// Package agent defines the CLI-agent abstraction. Each adapter shells
// out to an installed coding agent (Claude Code, Codex, ...) which
// explores the repository itself; the app only supplies a prompt, a
// tool policy, and a working directory.
package agent

import (
	"context"
	"errors"
)

// ErrUsageLimit marks an attempt the provider refused because the account's
// usage allowance is exhausted (e.g. Claude's session limit). It is part of
// the Agent contract, not one adapter's detail: the engine pauses the queue on
// it — one refusal means every queued run would burn its slot against the same
// wall — so any adapter that can distinguish this refusal should wrap it
// (errors.Is). The refusal costs nothing, so an attempt that returns it billed
// $0 and produced no report.
var ErrUsageLimit = errors.New("agent usage limit reached")

// ErrMaxTurns marks an attempt that exhausted its turn budget before producing
// output. Also part of the Agent contract rather than one adapter's detail,
// because the engine's response to it is specific: a plain retry would re-run
// the whole module against the same repository with the same budget and hit the
// same ceiling — billing twice for nothing. A run whose adapter reports a
// resumable SessionID instead PARKS at the ceiling and waits for the user's
// Resume, which continues the same session under a fresh budget; only a
// session-less attempt falls back to one escalated restart, and the retry-once
// is skipped either way. Unlike ErrUsageLimit this attempt WAS billed: the work
// happened, it just had nowhere to land.
var ErrMaxTurns = errors.New("agent ran out of turns")

type EventType string

const (
	EventInit  EventType = "init" // session started
	EventText  EventType = "text" // assistant commentary (may be partial)
	EventTool  EventType = "tool" // agent used a tool
	EventError EventType = "error"
	// EventTurn reports turn consumption: Turn is the count of assistant turns
	// so far this invocation — what --max-turns meters. Emitted by the adapter
	// before the turn's content events, so the events that follow carry an
	// up-to-date count.
	EventTurn EventType = "turn"
	// EventProgress reports that the agent is composing a long message: Text is
	// the verb ("writing…"), Detail the size so far ("24 KB", empty under a
	// KB). Emitted at most once per KB of generated text, from the partial
	// message stream (--include-partial-messages), so a multi-minute final
	// write no longer looks like a stall. Like EventTurn it is STATE, not a log
	// line: the UI replaces the card's activity line and never logs it.
	EventProgress EventType = "progress"
	// EventPaused/EventResumed are ENGINE-origin (no adapter emits them): a
	// run parked at the turn ceiling awaiting the user's resume, and its
	// resumption. In the shared event vocabulary so the payload type is one.
	EventPaused  EventType = "paused"
	EventResumed EventType = "resumed"
)

// Event is a single progress item streamed to the UI activity feed.
type Event struct {
	Type   EventType `json:"type"`
	Text   string    `json:"text,omitempty"`
	Tool   string    `json:"tool,omitempty"`
	Detail string    `json:"detail,omitempty"`
	// Turn is EventTurn's payload: assistant turns consumed this invocation.
	Turn int `json:"turn,omitempty"`
}

// Request is one headless agent invocation.
type Request struct {
	Dir          string // working directory (the project)
	Prompt       string
	SystemPrompt string
	AllowedTools []string // e.g. Read, Grep, Glob — the safety layer
	MaxTurns     int
	// ResumeSessionID, when set, continues the named prior session instead of
	// starting a fresh one — Prompt is then the continuation message into that
	// conversation, not a whole task. The engine uses it after a turn
	// exhaustion: the transcript replays as cached input, so the exploration
	// the dead attempt paid for is not re-paid. MaxTurns is per-invocation, so
	// the continuation gets a fresh budget. An adapter with no resume support
	// ignores it (and reports no SessionID, so the engine never sets it).
	ResumeSessionID string
	// Model overrides the CLI's default model for this invocation; "" means
	// the CLI's own default. Set from the per-agent pin in Settings → Agents
	// (config `agent_models`, applied live through Engine.SetAgentModel and
	// read when each request is built). It lands on argv, so an adapter passes it only
	// when ValidModel holds — a malformed value is an error, never a silent
	// drop, and it fails before anything is billed.
	Model string
}

// Result is the agent's final output.
//
// On usage reporting: CostUSD is the least portable field here — Claude Code
// reports a dollar total, but other coding CLIs report only token counts (their
// dominant auth is a subscription or free tier, where a per-request dollar
// figure does not exist), so a second adapter is expected to leave it 0. Token
// counts ARE the common denominator, which is why they are broken out: usage
// stays measurable whichever agent ran. Treat 0 as "not reported", never as
// "free" — every display gates on a positive value.
type Result struct {
	Text       string
	CostUSD    float64 // 0 when the agent does not report money
	DurationMS int64
	Model      string // model that ran, as reported by the agent (may be empty)
	// TokensIn counts input the model processed fresh this run; TokensCached
	// counts input served from a prompt cache instead of reprocessed, so
	// TokensIn+TokensCached is the whole input. Cache *writes* count as fresh
	// input, since that text was processed. TokensOut counts generated tokens.
	TokensIn     int64
	TokensOut    int64
	TokensCached int64
	// SessionID names the agent's persisted session, when the adapter has one —
	// what Request.ResumeSessionID accepts to continue it. Populated even on a
	// failed run (it arrives at session start, before any outcome), which is
	// the point: a turn-exhausted attempt's session is the one worth resuming.
	// Empty means "this adapter cannot resume"; the engine then falls back to
	// restarting.
	SessionID string
}

// Agent is implemented once per CLI tool. Run blocks until the agent
// exits, streaming progress into events (it must not close the channel).
type Agent interface {
	Name() string
	Available() bool
	Run(ctx context.Context, req Request, events chan<- Event) (Result, error)
}
