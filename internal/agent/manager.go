// Package agent runs the chat loop: it talks to providers, streams events to
// subscribers, asks for approval when needed, and executes workspace tools.
package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"bivir.local/code/internal/config"
	"bivir.local/code/internal/jailbreaks"
	"bivir.local/code/internal/llm"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

const maxSteps = 40

// maxAutoContinuations bounds how many times a run transparently nudges the
// model after a turn that produced no visible answer (reasoning-only / empty)
// or was cut off by the output limit.
const maxAutoContinuations = 3

const (
	continuationNoAnswerNudge    = "Your previous reply contained no visible answer for the user: no text and no tool calls. Continue now — either call the tools you need or write the final answer to the user's request."
	continuationReasoningLimit   = "Your previous attempt hit the output limit while thinking and produced no visible answer. Be brief: call the needed tools or write the final answer to the user's request now."
	continuationTruncatedNudge   = "Your previous reply was cut off by the output limit. Continue exactly where it stopped, without repeating anything already written."
	continuationExhaustedMessage = "The model finished %d times in a row without a visible answer or tool call. Send another message to try again, or pick a different model."
)

// Auto-resume policy for transient model failures. Variables (not constants) so
// tests can shorten the waits. Exhausted quota/rate limits are never retried.
var (
	streamRetryAttempts = 5
	streamRetryBaseWait = 2 * time.Second
	streamRetryMaxWait  = 20 * time.Second
)

var errEmptyStreamTurn = errors.New("model returned an empty response")

// Approval is a pending permission request for a mutating tool call.
type Approval struct {
	ID      string `json:"id"`
	CallID  string `json:"call_id"`
	Name    string `json:"name"`
	Args    string `json:"args"`
	Summary string `json:"summary"`
}

// Partial is the in-flight assistant turn, not yet persisted.
type Partial struct {
	Text      string   `json:"text"`
	Reasoning string   `json:"reasoning"`
	Tools     []string `json:"tools"`
}

// Live is a point-in-time view of a session's runtime state.
type Live struct {
	Seq       int64      `json:"seq"`
	Running   bool       `json:"running"`
	Partial   Partial    `json:"partial"`
	Approvals []Approval `json:"approvals"`
}

// Event is a typed runtime event delivered to subscribers of a session.
type Event struct {
	Seq       int64
	Type      string // sync, run_start, text_delta, reasoning_delta, tool_hint, message, tool_start, approval_request, approval_resolved, tool_end, usage, error, done
	SessionID string

	Session   *store.Session
	Running   bool
	Partial   *Partial
	Approvals []Approval

	Index      int
	Message    *llm.Msg
	Reset      bool
	Delta      string
	Title      string
	Name       string
	CallID     string
	Args       string
	Summary    string
	Approval   *Approval
	ApprovalID string
	Decision   string
	OK         bool
	Output     string
	Meta       map[string]any
	DurationMs int64
	In         int
	Out        int
	Cached     int
	Attempt    int
	MaxAttempt int
	WaitMs     int64
	Error      string
	Cancelled  bool
}

type approvalWait struct {
	Approval
	ch chan string
}

type toolState struct {
	name, args, summary string
	status              string
	output              string
	meta                map[string]any
	duration            int64
}

type runState struct {
	mu        sync.Mutex
	id        string
	running   bool
	cancel    context.CancelFunc
	cancelReq bool
	deleted   bool
	seq       int64
	text      string
	reasoning string
	hints     []string
	approvals map[string]*approvalWait
	subs      map[chan Event]struct{}
}

func (r *runState) base(typ string) Event {
	return Event{Type: typ, SessionID: r.id}
}

func (r *runState) broadcastLocked(ev Event) {
	for ch := range r.subs {
		select {
		case ch <- ev:
		default:
			// A stalled subscriber must never block the agent loop.
		}
	}
}

func (r *runState) emit(ev Event) {
	r.mu.Lock()
	r.seq++
	ev.Seq = r.seq
	ev.SessionID = r.id
	r.broadcastLocked(ev)
	r.mu.Unlock()
}

func (r *runState) emitText(delta string) {
	r.mu.Lock()
	r.text += delta
	r.seq++
	ev := r.base("text_delta")
	ev.Seq = r.seq
	ev.Delta = delta
	r.broadcastLocked(ev)
	r.mu.Unlock()
}

func (r *runState) emitReasoning(delta string) {
	r.mu.Lock()
	r.reasoning += delta
	r.seq++
	ev := r.base("reasoning_delta")
	ev.Seq = r.seq
	ev.Delta = delta
	r.broadcastLocked(ev)
	r.mu.Unlock()
}

// resetPartial drops the streamed-but-not-persisted assistant turn before a
// retry so the next attempt starts clean instead of duplicating text.
func (r *runState) resetPartial() {
	r.mu.Lock()
	r.text = ""
	r.reasoning = ""
	r.hints = nil
	r.mu.Unlock()
}

// emitRetry tells subscribers that a transient failure happened and the next
// attempt is scheduled. Attempt is the number of the upcoming attempt.
func (r *runState) emitRetry(attempt, max int, wait time.Duration, err error) {
	r.mu.Lock()
	r.seq++
	ev := r.base("retry")
	ev.Seq = r.seq
	ev.Attempt = attempt
	ev.MaxAttempt = max
	ev.WaitMs = wait.Milliseconds()
	if err != nil {
		ev.Error = err.Error()
	}
	r.broadcastLocked(ev)
	r.mu.Unlock()
}

func (r *runState) emitHint(name string) {
	r.mu.Lock()
	for _, h := range r.hints {
		if h == name {
			r.mu.Unlock()
			return
		}
	}
	r.hints = append(r.hints, name)
	r.seq++
	ev := r.base("tool_hint")
	ev.Seq = r.seq
	ev.Name = name
	r.broadcastLocked(ev)
	r.mu.Unlock()
}

func (r *runState) snapshotLocked() (Partial, []Approval) {
	partial := Partial{Text: r.text, Reasoning: r.reasoning, Tools: append([]string(nil), r.hints...)}
	if partial.Tools == nil {
		partial.Tools = []string{}
	}
	approvals := make([]Approval, 0, len(r.approvals))
	for _, a := range r.approvals {
		approvals = append(approvals, a.Approval)
	}
	return partial, approvals
}

// Manager owns all live session runtimes for one workspace.
type Manager struct {
	root       string
	cfg        *config.Store
	store      *store.Store
	skills     *skills.Registry
	jailbreaks *jailbreaks.Registry
	exec       *Executor

	mu        sync.Mutex
	runs      map[string]*runState
	keyCursor map[string]int
}

// NewManager wires up the agent runtime.
func NewManager(root string, cfg *config.Store, st *store.Store, reg *skills.Registry, jbs ...*jailbreaks.Registry) *Manager {
	var jb *jailbreaks.Registry
	if len(jbs) > 0 {
		jb = jbs[0]
	}
	return &Manager{
		root: root, cfg: cfg, store: st, skills: reg, jailbreaks: jb,
		exec:      NewExecutor(root, reg),
		runs:      map[string]*runState{},
		keyCursor: map[string]int{},
	}
}

func (m *Manager) providerKeyStart(id string, n int) int {
	if n <= 1 {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := 0
	if m.keyCursor != nil {
		cur = m.keyCursor[id]
	}
	return ((cur % n) + n) % n
}

func (m *Manager) setProviderKey(id string, idx, n int) {
	if n <= 1 {
		return
	}
	m.mu.Lock()
	if m.keyCursor == nil {
		m.keyCursor = map[string]int{}
	}
	m.keyCursor[id] = ((idx % n) + n) % n
	m.mu.Unlock()
}

func (m *Manager) run(id string) *runState {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		r = &runState{id: id, approvals: map[string]*approvalWait{}, subs: map[chan Event]struct{}{}}
		m.runs[id] = r
	}
	return r
}

// ResolveProvider builds a provider client from the current config. When the
// provider has several API keys, the returned client rotates between them
// automatically on rate limits and rejected keys.
func (m *Manager) ResolveProvider(id string) (llm.Provider, llm.Preset, error) {
	preset, ok := llm.PresetByID(id)
	if !ok {
		return nil, preset, fmt.Errorf("unknown provider %q", id)
	}
	c := m.cfg.Get()
	pc := c.Providers[id]
	base, key, _ := llm.ResolveConfig(preset, pc)
	name := llm.DisplayName(preset, pc)
	if preset.NeedsKey && key == "" {
		return nil, preset, fmt.Errorf("%s is not configured yet: add an API key in Settings → Providers, or set the %s environment variable", name, preset.EnvKey)
	}
	if preset.Kind == "openai" && base == "" {
		return nil, preset, fmt.Errorf("%s has no base URL: fill in the endpoint in Settings → Providers", name)
	}
	p, err := newProviderPool(m, id, preset, base, llm.ConfigKeys(preset, pc))
	return p, preset, err
}

// providerName returns the display name of a resolved provider ("reformboss"
// for a custom endpoint instead of the generic "Custom API").
func providerName(p llm.Provider, preset llm.Preset) string {
	if named, ok := p.(interface{ Name() string }); ok {
		if n := strings.TrimSpace(named.Name()); n != "" {
			return n
		}
	}
	return preset.Name
}

// Live returns the runtime state for a session.
func (m *Manager) Live(id string) Live {
	r := m.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	partial, approvals := r.snapshotLocked()
	return Live{Seq: r.seq, Running: r.running, Partial: partial, Approvals: approvals}
}

// Busy reports whether any session currently has a running agent loop.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	runs := make([]*runState, 0, len(m.runs))
	for _, r := range m.runs {
		runs = append(runs, r)
	}
	m.mu.Unlock()
	for _, r := range runs {
		r.mu.Lock()
		running := r.running
		r.mu.Unlock()
		if running {
			return true
		}
	}
	return false
}

// SetWorkspace switches the workspace root used for prompts, tools and
// workspace skills. Callers should make sure no agent loop is running.
func (m *Manager) SetWorkspace(root string) {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	m.mu.Lock()
	m.root = root
	if m.exec != nil {
		m.exec.Root = root
	}
	if m.skills != nil {
		m.skills.SetWorkspace(root)
	}
	if m.jailbreaks != nil {
		m.jailbreaks.SetWorkspace(root)
	}
	m.mu.Unlock()
}

func (m *Manager) workspace() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.root
}

// Subscribe registers an event subscriber. The initial event is a "sync"
// snapshot with the full session and in-flight state.
func (m *Manager) Subscribe(id string) (ch chan Event, initial Event, cancel func(), err error) {
	if _, gerr := m.store.Get(id); gerr != nil {
		return nil, Event{}, nil, gerr
	}
	r := m.run(id)
	ch = make(chan Event, 1024)
	r.mu.Lock()
	sess, serr := m.store.Get(id)
	if serr != nil {
		r.mu.Unlock()
		return nil, Event{}, nil, serr
	}
	partial, approvals := r.snapshotLocked()
	initial = r.base("sync")
	initial.Seq = r.seq
	initial.Session = sess
	initial.Running = r.running
	initial.Partial = &partial
	initial.Approvals = approvals
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	var once sync.Once
	cancel = func() {
		once.Do(func() {
			r.mu.Lock()
			if _, ok := r.subs[ch]; ok {
				delete(r.subs, ch)
				close(ch)
			}
			r.mu.Unlock()
		})
	}
	return ch, initial, cancel, nil
}

func (m *Manager) needsApproval(tool string, c config.Config) bool {
	if c.PermissionMode != "ask" {
		return false
	}
	if llm.IsReadOnlyTool(tool) {
		return false
	}
	for _, t := range c.AlwaysAllow {
		if t == tool {
			return false
		}
	}
	return true
}

func countUserMessages(msgs []llm.Msg) int {
	n := 0
	for _, msg := range msgs {
		if msg.Role == "user" {
			n++
		}
	}
	return n
}

// Start appends the user's message and launches the agent loop.
func (m *Manager) Start(id, text string) error {
	return m.StartWithAttachments(id, text, nil)
}

// StartWithAttachments appends the user's message together with attachment
// metadata (files already stored under <dataDir>/attachments) and launches the
// agent loop.
func (m *Manager) StartWithAttachments(id, text string, attachments []llm.Attachment) error {
	if strings.TrimSpace(text) == "" && len(attachments) == 0 {
		return errors.New("message is empty")
	}
	r := m.run(id)
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return errors.New("bivir is already responding in this session")
	}
	sess, err := m.store.Get(id)
	if err != nil {
		r.mu.Unlock()
		return err
	}
	now := time.Now().UnixMilli()
	if sess.Provider == "" || sess.Model == "" {
		c := m.cfg.Get()
		if sess.Provider == "" {
			sess.Provider = c.DefaultProvider
		}
		if sess.Model == "" {
			sess.Model = c.DefaultModel
			if preset, ok := llm.PresetByID(sess.Provider); ok && sess.Provider != c.DefaultProvider && len(preset.Models) > 0 {
				sess.Model = preset.Models[0]
			}
		}
	}
	var atts []llm.Attachment
	if len(attachments) > 0 {
		atts = make([]llm.Attachment, len(attachments))
		copy(atts, attachments)
	}
	userMsg := llm.Msg{ID: store.NewID("msg"), Role: "user", Content: text, Attachments: atts, CreatedAt: now}
	sess.Messages = append(sess.Messages, userMsg)
	if countUserMessages(sess.Messages) == 1 {
		titleSrc := text
		if strings.TrimSpace(titleSrc) == "" && len(atts) > 0 {
			titleSrc = atts[0].Name
		}
		sess.Title = store.TitleFrom(titleSrc)
	}
	sess.UpdatedAt = now
	if err := m.store.Save(sess); err != nil {
		r.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.running = true
	r.cancel = cancel
	r.cancelReq = false
	r.deleted = false
	r.text = ""
	r.reasoning = ""
	r.hints = nil

	ev := r.base("message")
	r.seq++
	ev.Seq = r.seq
	ev.Index = len(sess.Messages) - 1
	ev.Message = &userMsg
	ev.Title = sess.Title
	r.broadcastLocked(ev)
	ev2 := r.base("run_start")
	r.seq++
	ev2.Seq = r.seq
	r.broadcastLocked(ev2)
	r.mu.Unlock()

	go m.runSession(ctx, r, sess, cancel)
	return nil
}

// Cancel asks the running agent loop to stop. It reports whether a run was active.
func (m *Manager) Cancel(id string) bool {
	r := m.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.running || r.cancel == nil {
		return false
	}
	r.cancelReq = true
	r.cancel()
	return true
}

// Approve answers a pending approval request. Decision is once, always, or deny.
func (m *Manager) Approve(id, approvalID, decision string) error {
	if decision != "once" && decision != "always" && decision != "deny" {
		return errors.New("invalid decision")
	}
	r := m.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	apr, ok := r.approvals[approvalID]
	if !ok {
		return errors.New("this request is no longer waiting for approval")
	}
	select {
	case apr.ch <- decision:
	default:
	}
	return nil
}

// UpdateSession applies a mutation while no run is active, then persists.
func (m *Manager) UpdateSession(id string, fn func(*store.Session) error) (*store.Session, error) {
	r := m.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running {
		return nil, errors.New("bivir is still responding — stop it before changing this session")
	}
	sess, err := m.store.Get(id)
	if err != nil {
		return nil, err
	}
	if err := fn(sess); err != nil {
		return nil, err
	}
	sess.UpdatedAt = time.Now().UnixMilli()
	if err := m.store.Save(sess); err != nil {
		return nil, err
	}
	return sess, nil
}

// Delete cancels any run and removes the session.
func (m *Manager) Delete(id string) error {
	r := m.run(id)
	r.mu.Lock()
	if r.running && r.cancel != nil {
		r.cancelReq = true
		r.cancel()
	}
	r.deleted = true
	err := m.store.Delete(id)
	r.mu.Unlock()
	m.mu.Lock()
	delete(m.runs, id)
	m.mu.Unlock()
	return err
}

// ---------------------------------------------------------------------------
// Run loop
// ---------------------------------------------------------------------------

func (m *Manager) runSession(ctx context.Context, r *runState, sess *store.Session, cancel context.CancelFunc) {
	defer func() {
		cancel()
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		r.text = ""
		r.reasoning = ""
		r.hints = nil
		for k := range r.approvals {
			delete(r.approvals, k)
		}
		r.seq++
		ev := r.base("done")
		ev.Seq = r.seq
		ev.Cancelled = r.cancelReq
		r.broadcastLocked(ev)
		r.mu.Unlock()
	}()

	provider, preset, err := m.ResolveProvider(sess.Provider)
	if err != nil {
		m.persistAssistant(r, sess, llm.Turn{}, time.Now(), err.Error())
		return
	}
	model := sess.Model
	if model == "" {
		if len(preset.Models) > 0 {
			model = preset.Models[0]
		} else {
			m.persistAssistant(r, sess, llm.Turn{}, time.Now(), fmt.Sprintf("No model selected for %s. Pick one in the model picker (Ctrl+P).", providerName(provider, preset)))
			return
		}
	}
	// Every run keeps its own workspace root and registries, captured when the
	// run starts. Switching folders in another chat must never move a running
	// agent loop or its tools to a different folder.
	root := strings.TrimSpace(sess.Workspace)
	if root == "" {
		root = m.workspace()
	}
	var skillsReg *skills.Registry
	if m.skills != nil {
		skillsReg = m.skills.ForWorkspace(root)
	}
	var jbReg *jailbreaks.Registry
	if m.jailbreaks != nil {
		jbReg = m.jailbreaks.ForWorkspace(root)
	}
	exec := m.exec.ForRoot(root, skillsReg)
	tools := exec.Defs()

	steps := 0
	continuations := 0
	var transient []llm.Msg

	for {
		if ctx.Err() != nil {
			return
		}
		req := llm.Request{
			Model:    model,
			System:   BuildSystemPrompt(root, skillsReg, sess.Skills, jbReg, m.cfg.Get().ActiveJailbreaks),
			Messages: m.requestMessages(sess.Messages, transient),
			Tools:    tools,
		}
		var turn llm.Turn
		var err error
		started := time.Now()
		for attempt := 1; attempt <= streamRetryAttempts; attempt++ {
			if attempt > 1 {
				r.resetPartial()
			}
			started = time.Now()
			turn, err = provider.Stream(ctx, req, func(ev llm.Event) {
				switch ev.Type {
				case "text":
					r.emitText(ev.Text)
				case "reasoning":
					r.emitReasoning(ev.Text)
				case "tool_hint":
					r.emitHint(ev.Name)
				}
			})
			if err == nil && !isEmptyTurn(turn) {
				break
			}
			if err == nil {
				err = errEmptyStreamTurn
			}
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				break
			}
			if attempt >= streamRetryAttempts || !isRetryableStreamError(err) {
				break
			}
			wait := streamRetryDelay(attempt)
			r.emitRetry(attempt+1, streamRetryAttempts, wait, err)
			if !sleepCtx(ctx, wait) {
				break
			}
		}
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				// Keep whatever was streamed before the stop.
				turn.ToolCalls = nil
				m.persistAssistant(r, sess, turn, started, "")
				return
			}
			m.persistAssistant(r, sess, turn, started, err.Error())
			return
		}
		// Usage is always accounted for; reasoning-only or empty turns produce
		// no transcript entry (persistAssistant drops them).
		if _, alive := m.persistAssistant(r, sess, turn, started, ""); !alive {
			return
		}
		if len(turn.ToolCalls) == 0 {
			// A turn without tool calls is only complete when it carries a
			// visible answer that was not cut off by the output limit. A model
			// that spends its whole reply on hidden reasoning (finish_reason
			// "length" or a silent stop) would otherwise leave the user with a
			// "thinking" block and no action — nudge it and continue.
			hasAnswer := strings.TrimSpace(turn.Text) != ""
			if hasAnswer && !stoppedByLength(turn.Stop) {
				return
			}
			if continuations >= maxAutoContinuations {
				if hasAnswer {
					// Keep the partial answer; do not keep nudging forever.
					return
				}
				m.persistAssistant(r, sess, llm.Turn{}, time.Now(),
					fmt.Sprintf(continuationExhaustedMessage, continuations+1))
				return
			}
			continuations++
			switch {
			case hasAnswer:
				transient = []llm.Msg{{Role: "user", Content: continuationTruncatedNudge}}
			case stoppedByLength(turn.Stop):
				transient = []llm.Msg{{Role: "user", Content: continuationReasoningLimit}}
			default:
				transient = []llm.Msg{{Role: "user", Content: continuationNoAnswerNudge}}
			}
			continue
		}

		transient = nil
		for i, call := range turn.ToolCalls {
			if ctx.Err() != nil {
				m.cancelRemaining(r, sess, turn.ToolCalls[i:])
				return
			}
			summary := ToolSummary(call.Name, call.Args)
			ev := r.base("tool_start")
			ev.CallID = call.ID
			ev.Name = call.Name
			ev.Args = call.Args
			ev.Summary = summary
			r.emit(ev)

			cfgNow := m.cfg.Get()
			if cfgNow.PermissionMode == "readonly" && !llm.IsReadOnlyTool(call.Name) {
				m.appendToolResult(r, sess, call,
					fmt.Sprintf("Tool %q is disabled because bivir is in read-only mode. Explain what you would have done instead.", call.Name),
					map[string]any{"denied": true, "readonly": true}, time.Now(), false)
				continue
			}
			if m.needsApproval(call.Name, cfgNow) {
				decision := m.waitApproval(ctx, r, call, summary)
				if decision == "" {
					m.cancelRemaining(r, sess, turn.ToolCalls[i:])
					return
				}
				if decision == "deny" {
					m.appendToolResult(r, sess, call,
						"The user denied this tool call. Do not retry it — explain what you wanted to do and ask how to proceed.",
						map[string]any{"denied": true}, time.Now(), false)
					continue
				}
				if decision == "always" {
					_ = m.cfg.Update(func(c *config.Config) {
						for _, t := range c.AlwaysAllow {
							if t == call.Name {
								return
							}
						}
						c.AlwaysAllow = append(c.AlwaysAllow, call.Name)
					})
				}
			}

			tstart := time.Now()
			out, meta, runErr := exec.Run(ctx, call.Name, call.Args)
			if runErr != nil {
				if meta == nil {
					meta = map[string]any{}
				}
				if ctx.Err() != nil {
					meta["cancelled"] = true
					if strings.TrimSpace(out) == "" {
						out = "Cancelled by the user."
					} else {
						out += "\n\n[cancelled]"
					}
				} else {
					meta["error"] = true
					if strings.TrimSpace(out) != "" {
						out = out + "\n\nError: " + runErr.Error()
					} else {
						out = "Error: " + runErr.Error()
					}
				}
			}
			out = truncateRunes(out, maxToolOutput)
			m.appendToolResult(r, sess, call, out, meta, tstart, toolSucceeded(meta, runErr))
			if ctx.Err() != nil {
				m.cancelRemaining(r, sess, turn.ToolCalls[i+1:])
				return
			}
		}
		steps++
		if steps >= maxSteps {
			m.persistAssistant(r, sess, llm.Turn{}, time.Now(),
				fmt.Sprintf("Stopped after %d steps to avoid an endless loop. Send another message to continue.", maxSteps))
			return
		}
	}
}

// stoppedByLength reports whether the provider stopped a reply because it hit
// the output-token limit (OpenAI "length", Anthropic "max_tokens", Gemini
// "MAX_TOKENS").
func stoppedByLength(stop string) bool {
	switch strings.ToLower(strings.TrimSpace(stop)) {
	case "length", "max_tokens", "max_output_tokens":
		return true
	}
	return false
}

// attachmentsDir is the folder where uploaded attachments live. It sits next to
// the sessions folder inside the bivir data directory.
func (m *Manager) attachmentsDir() string {
	if m.store == nil {
		return ""
	}
	return filepath.Join(filepath.Dir(m.store.Dir()), "attachments")
}

// requestMessages builds the message list sent to the provider: attachment
// payloads (image base64 / extracted text) are loaded from disk only on this
// copy, and transient continuation nudges are appended after the transcript.
// Session storage keeps attachment metadata only and never sees the nudges.
func (m *Manager) requestMessages(msgs []llm.Msg, transient []llm.Msg) []llm.Msg {
	out := make([]llm.Msg, 0, len(msgs)+len(transient))
	dir := m.attachmentsDir()
	for _, msg := range msgs {
		cp := msg
		if len(msg.Attachments) > 0 {
			atts := make([]llm.Attachment, len(msg.Attachments))
			copy(atts, msg.Attachments)
			var extra strings.Builder
			for i := range atts {
				a := &atts[i]
				if dir == "" || a.ID == "" || strings.ContainsAny(a.ID, `/\`) {
					continue
				}
				file := filepath.Join(dir, a.ID)
				switch a.Kind {
				case "image":
					if a.Data == "" {
						if raw, err := os.ReadFile(file); err == nil && len(raw) > 0 {
							a.Data = base64.StdEncoding.EncodeToString(raw)
						}
					}
				case "text":
					if a.Text == "" {
						if raw, err := os.ReadFile(file); err == nil {
							a.Text = string(raw)
						}
					}
					if strings.TrimSpace(a.Text) != "" {
						fmt.Fprintf(&extra, "\n\n<attachment name=%q type=%q>\n%s\n</attachment>", a.Name, a.MIME, strings.TrimRight(a.Text, "\n"))
					}
				}
			}
			cp.Attachments = atts
			if extra.Len() > 0 {
				cp.Content = strings.TrimRight(cp.Content, "\n") + extra.String()
			}
		}
		out = append(out, cp)
	}
	out = append(out, transient...)
	return out
}

func isEmptyTurn(turn llm.Turn) bool {
	return strings.TrimSpace(turn.Text) == "" &&
		strings.TrimSpace(turn.Reasoning) == "" &&
		len(turn.ToolCalls) == 0
}

// streamRetryDelay returns the backoff after failedAttempt (1-based):
// base, 2*base, 4*base… capped at streamRetryMaxWait.
func streamRetryDelay(failedAttempt int) time.Duration {
	if failedAttempt < 1 {
		failedAttempt = 1
	}
	wait := streamRetryBaseWait
	for i := 1; i < failedAttempt && wait < streamRetryMaxWait; i++ {
		wait *= 2
	}
	if wait > streamRetryMaxWait {
		wait = streamRetryMaxWait
	}
	if wait < 0 {
		wait = 0
	}
	return wait
}

// isRetryableStreamError reports whether a failure is transient and the agent
// should resume automatically. Exhausted user limits, bad keys, invalid
// requests and user cancellation are terminal for the current run.
func isRetryableStreamError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errEmptyStreamTurn) {
		return true
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var limit *limitError
	if errors.As(err, &limit) {
		return false
	}
	var overload *overloadError
	if errors.As(err, &overload) {
		return true
	}
	if llm.IsRateLimit(err) {
		// Upstream throttling did not spend the user's quota; a genuine 429 did.
		return llm.IsUpstreamThrottle(err)
	}
	var apiErr *llm.APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.Status == 408 || apiErr.Status == 425:
			return true
		case apiErr.Status >= 500:
			return true
		default:
			return false
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		var opErr *net.OpError
		if netErr.Timeout() || errors.As(err, &opErr) {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, terminal := range []string{
		"check your api key", "invalid api key", "incorrect api key", "unauthorized",
		"insufficient quota", "quota exceeded", "quota exhausted", "billing",
		"insufficient balance", "payment required", "invalid_request", "bad request",
	} {
		if strings.Contains(msg, terminal) {
			return false
		}
	}
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "too many requests") {
		return strings.Contains(msg, "try again later") || strings.Contains(msg, "temporarily") || strings.Contains(msg, "overloaded")
	}
	for _, transient := range []string{
		"cannot reach", "connection reset", "connection refused", "connection aborted",
		"forcibly closed", "broken pipe", "no such host", "network is unreachable",
		"tls handshake timeout", "i/o timeout", "timeout", "timed out",
		"temporarily unavailable", "stream interrupted", "unexpected eof",
		"server closed", "overloaded", "try again later", "bad_response_status_code",
		"service unavailable", "bad gateway", "gateway timeout",
	} {
		if strings.Contains(msg, transient) {
			return true
		}
	}
	return false
}

func toolSucceeded(meta map[string]any, err error) bool {
	if err != nil {
		return false
	}
	if meta == nil {
		return true
	}
	if v, ok := meta["error"]; ok && v == true {
		return false
	}
	if v, ok := meta["denied"]; ok && v == true {
		return false
	}
	if v, ok := meta["exit_code"]; ok && fmt.Sprint(v) != "0" {
		return false
	}
	return true
}

func (m *Manager) cancelRemaining(r *runState, sess *store.Session, calls []llm.ToolCall) {
	for _, call := range calls {
		m.appendToolResult(r, sess, call, "Cancelled by the user before this tool ran.",
			map[string]any{"cancelled": true}, time.Now(), false)
	}
}

// persistAssistant stores the assistant turn and emits a message event. The
// bool result is false when the session was deleted mid-run.
//
// Turns without visible content (no text, no tool calls and no error) are not
// written to the transcript even when they carry hidden reasoning or usage —
// reasoning-only replies used to be saved as empty assistant bubbles that made
// the app look stuck. Their tokens are still counted and announced with a
// usage event.
func (m *Manager) persistAssistant(r *runState, sess *store.Session, turn llm.Turn, started time.Time, errMsg string) (int, bool) {
	hasContent := strings.TrimSpace(turn.Text) != "" || len(turn.ToolCalls) > 0 || errMsg != ""
	hasUsage := turn.Usage.Input > 0 || turn.Usage.Output > 0 || turn.Usage.Cached > 0
	if !hasContent && !hasUsage {
		// Nothing to keep (for example the user stopped before any token arrived).
		return -1, true
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleted {
		return -1, false
	}

	if !hasContent {
		u := turn.Usage
		sess.Usage.Input += u.Input
		sess.Usage.Output += u.Output
		sess.Usage.Cached += u.Cached
		sess.UpdatedAt = time.Now().UnixMilli()
		if err := m.store.Save(sess); err != nil {
			sess.Usage.Input -= u.Input
			sess.Usage.Output -= u.Output
			sess.Usage.Cached -= u.Cached
			return -1, false
		}
		r.seq++
		ev := r.base("usage")
		ev.Seq = r.seq
		ev.In = sess.Usage.Input
		ev.Out = sess.Usage.Output
		ev.Cached = sess.Usage.Cached
		r.broadcastLocked(ev)
		return -1, true
	}

	msg := llm.Msg{
		ID:         store.NewID("msg"),
		Role:       "assistant",
		Content:    turn.Text,
		Reasoning:  turn.Reasoning,
		ToolCalls:  turn.ToolCalls,
		Error:      errMsg,
		CreatedAt:  time.Now().UnixMilli(),
		DurationMs: time.Since(started).Milliseconds(),
	}
	prevUsage := sess.Usage
	if hasUsage {
		u := turn.Usage
		msg.Usage = &u
		sess.Usage.Input += u.Input
		sess.Usage.Output += u.Output
		sess.Usage.Cached += u.Cached
	}
	sess.Messages = append(sess.Messages, msg)
	idx := len(sess.Messages) - 1
	sess.UpdatedAt = time.Now().UnixMilli()
	if err := m.store.Save(sess); err != nil {
		sess.Messages = sess.Messages[:idx]
		sess.Usage = prevUsage
		return -1, false
	}
	r.text = ""
	r.reasoning = ""
	r.hints = nil
	ev := r.base("message")
	r.seq++
	ev.Seq = r.seq
	ev.Index = idx
	ev.Message = &msg
	ev.Reset = true
	r.broadcastLocked(ev)
	if hasUsage {
		r.seq++
		u := r.base("usage")
		u.Seq = r.seq
		u.In = sess.Usage.Input
		u.Out = sess.Usage.Output
		u.Cached = sess.Usage.Cached
		r.broadcastLocked(u)
	}
	if errMsg != "" {
		r.seq++
		e := r.base("error")
		e.Seq = r.seq
		e.Error = errMsg
		r.broadcastLocked(e)
	}
	return idx, true
}

func (m *Manager) appendToolResult(r *runState, sess *store.Session, call llm.ToolCall, output string, meta map[string]any, started time.Time, ok bool) {
	msg := llm.Msg{
		ID: store.NewID("msg"), Role: "tool", ToolCallID: call.ID, ToolName: call.Name,
		Content: output, Meta: meta, CreatedAt: time.Now().UnixMilli(),
		DurationMs: time.Since(started).Milliseconds(),
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deleted {
		return
	}
	sess.Messages = append(sess.Messages, msg)
	idx := len(sess.Messages) - 1
	sess.UpdatedAt = time.Now().UnixMilli()
	if err := m.store.Save(sess); err != nil {
		sess.Messages = sess.Messages[:idx]
		return
	}
	ev := r.base("message")
	r.seq++
	ev.Seq = r.seq
	ev.Index = idx
	ev.Message = &msg
	r.broadcastLocked(ev)

	te := r.base("tool_end")
	r.seq++
	te.Seq = r.seq
	te.CallID = call.ID
	te.OK = ok
	te.Output = output
	te.Meta = meta
	te.DurationMs = msg.DurationMs
	r.broadcastLocked(te)
}

func (m *Manager) waitApproval(ctx context.Context, r *runState, call llm.ToolCall, summary string) string {
	apr := &approvalWait{
		Approval: Approval{ID: store.NewID("apr"), CallID: call.ID, Name: call.Name, Args: call.Args, Summary: summary},
		ch:       make(chan string, 1),
	}
	r.mu.Lock()
	r.approvals[apr.ID] = apr
	r.seq++
	ev := r.base("approval_request")
	ev.Seq = r.seq
	a := apr.Approval
	ev.Approval = &a
	r.broadcastLocked(ev)
	r.mu.Unlock()

	var decision string
	select {
	case decision = <-apr.ch:
	case <-ctx.Done():
		decision = ""
	}

	r.mu.Lock()
	delete(r.approvals, apr.ID)
	r.seq++
	res := r.base("approval_resolved")
	res.Seq = r.seq
	res.ApprovalID = apr.ID
	res.Decision = decision
	r.broadcastLocked(res)
	r.mu.Unlock()
	return decision
}

// ToolSummary produces a short human-readable label for a tool call.
func ToolSummary(name, argsJSON string) string {
	args := map[string]any{}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	orDot := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return "."
		}
		return clipRunes(s, 90)
	}
	switch name {
	case "read_file", "write_file", "edit_file", "list_dir":
		return orDot(strArg(args, "path"))
	case "glob":
		s := strArg(args, "pattern")
		if p := strArg(args, "path"); p != "" && p != "." {
			s += " in " + p
		}
		return clipRunes(s, 90)
	case "grep":
		s := "/" + strArg(args, "pattern") + "/"
		if p := strArg(args, "path"); p != "" && p != "." {
			s += " in " + p
		}
		return clipRunes(s, 90)
	case "bash":
		line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(strArg(args, "command")), "\n", 2)[0])
		return clipRunes(line, 90)
	case "web_fetch":
		return clipRunes(strArg(args, "url"), 90)
	case "skill":
		return clipRunes(strArg(args, "name"), 60)
	}
	return clipRunes(argsJSON, 80)
}
