package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/profile"
)

// W-MSG-CHAT: the compose half of the messaging surface (DESIGN §7). ONE shared
// form driver parameterized by kind — chat is a single textarea, feedback is a
// rating select + experience textarea + optional rec scope — built over the
// SAME field machinery the authoring form uses (qwidgets.go), not a duplicate
// widget set. While a compose form is open it owns the keyboard through the
// model.go short-circuit (the exact viewAuthoring guarantee), and the consent
// lifecycle rides it: the FIRST compose raises the one-time opt-in prompt
// (CHAT-013 — consent defaults OFF, no dead settings toggle), a revoked scope
// blocks new sends and renders the honest "messaging disabled" empty state
// (CHAT-020).

// msgComposeDraft accumulates the raw form answers before submit.
type msgComposeDraft struct {
	text       string // chat message body
	rating     string // feedback rating ("1".."5", selectField value)
	experience string // feedback experience text
	recScope   string // feedback rec scope ("" = general feedback)
}

// msgCompose is the compose form state. kind decides the field set and the
// SealedBody it submits; threadID is injected by the opener (the DI layer owns
// self-derivation — core and this form never compute identity, CHAT-005).
type msgCompose struct {
	kind     string // "chat" | "feedback"
	threadID string
	fields   []field
	focus    int
	draft    *msgComposeDraft

	// consentPrompt shows the one-time opt-in prompt INSTEAD of the form: the
	// first compose is the opt-in gesture (CHAT-013). y grants + proceeds to
	// the form; n/esc cancels the compose leaving the scope unset.
	consentPrompt bool
	errLine       string // inline validation/send error (form stays open)
}

// newMsgCompose builds the form for the kind. The draft is a pointer so the
// widget set closures survive bubbletea's model value-copies (the authoring
// idiom).
func newMsgCompose(kind, threadID string) *msgCompose {
	d := &msgComposeDraft{}
	c := &msgCompose{kind: kind, threadID: threadID, draft: d}
	switch kind {
	case "feedback":
		c.fields = []field{
			&selectField{
				prompt: "Rating — how is it working for you?",
				options: []option{
					{value: "1", label: "1 ★"},
					{value: "2", label: "2 ★★"},
					{value: "3", label: "3 ★★★"},
					{value: "4", label: "4 ★★★★"},
					{value: "5", label: "5 ★★★★★"},
				},
				cursor: 2, // default 3 — the neutral middle
				set:    func(_ *profile.Profile, v string) { d.rating = v },
			},
			&textareaField{prompt: "Experience — what happened, in your words", set: func(v string) { d.experience = v }},
			&textField{prompt: "Rec id this is about (optional — empty = general feedback)", set: func(v string) { d.recScope = v }},
		}
	default: // "chat"
		c.fields = []field{
			&textareaField{prompt: "Message", hint: "type · enter newline · ctrl+s sends", set: func(v string) { d.text = v }},
		}
	}
	return c
}

// refresh re-accumulates every field's answer into the draft (idempotent).
func (c *msgCompose) refresh() {
	var dummy profile.Profile
	for _, f := range c.fields {
		f.enter(&dummy)
		f.apply(&dummy)
	}
}

// buildBody validates the draft and assembles the SealedBody to send. The
// cheap-gate here is UX-level only (a friendly inline message); the store
// re-runs the authoritative Validate at Enqueue and again at Ingest
// (defense-in-depth, CHAT-003).
func (c *msgCompose) buildBody() (msg.SealedBody, error) {
	c.refresh()
	d := c.draft
	if c.kind == "feedback" {
		rating, err := strconv.Atoi(d.rating)
		if err != nil || rating < 1 || rating > 5 {
			return msg.SealedBody{}, fmt.Errorf("rating must be 1..5")
		}
		if strings.TrimSpace(d.experience) == "" {
			return msg.SealedBody{}, fmt.Errorf("experience text is required")
		}
		return msg.SealedBody{
			Rating:     &rating,
			Experience: strings.TrimSpace(d.experience),
			RecScope:   strings.TrimSpace(d.recScope),
		}, nil
	}
	if strings.TrimSpace(d.text) == "" {
		return msg.SealedBody{}, fmt.Errorf("message text is required")
	}
	return msg.SealedBody{Text: d.text}, nil
}

// msgChatWired reports whether the compose surface has its DI closures (nil ⇒
// inert, the AuthorSave idiom — read-only messaging still works without them).
func (m Model) msgChatWired() bool {
	return m.sendMessage != nil && m.chatConsent != nil
}

// startMsgCompose opens the compose form for kind into threadID, running the
// consent lifecycle first: revoked ⇒ no form, the disabled empty state renders
// instead (CHAT-020); never-decided ⇒ the form opens showing the one-time
// opt-in prompt (CHAT-013); granted ⇒ straight to the form.
func (m Model) startMsgCompose(kind, threadID string) (tea.Model, tea.Cmd) {
	if !m.msgChatWired() || threadID == "" {
		return m, nil // inert: not wired, or no self identity to address
	}
	granted, set := m.chatConsent()
	if set && !granted {
		// Revoked: new sends are blocked; render the honest empty state.
		m.msgDisabled = true
		return m, nil
	}
	c := newMsgCompose(kind, threadID)
	c.consentPrompt = !set // the first compose is the opt-in gesture
	m.msgCompose = c
	return m, nil
}

// updateMsgCompose owns every key while a compose form is open (routed FIRST
// via the model.go short-circuit, before any global shortcut).
func (m Model) updateMsgCompose(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	c := m.msgCompose
	if c == nil {
		return m, nil
	}
	if key.String() == "ctrl+c" {
		m.quitting = true
		return m, tea.Quit
	}

	// The one-time consent prompt (CHAT-013): y grants the enumerated chat
	// scope and proceeds into the form; anything else cancels the compose,
	// leaving the scope unset (still default-OFF — asked again next time).
	if c.consentPrompt {
		switch key.String() {
		case "y", "Y", "enter":
			if m.grantChatConsent != nil {
				if err := m.grantChatConsent(); err != nil {
					c.errLine = "could not record consent: " + err.Error()
					return m, nil
				}
			}
			c.consentPrompt = false
			m.msgDisabled = false
			return m, nil
		default:
			m.msgCompose = nil
			return m, tea.ClearScreen
		}
	}

	switch {
	case keyName(key) == "esc":
		m.msgCompose = nil
		return m, tea.ClearScreen
	case key.String() == "ctrl+s":
		return m.submitMsgCompose()
	case key.Code == tea.KeyTab:
		if key.Mod == tea.ModShift {
			c.focus = msgComposeFocusStep(c, -1)
		} else {
			c.focus = msgComposeFocusStep(c, +1)
		}
		return m, nil
	}
	if c.focus >= 0 && c.focus < len(c.fields) {
		c.fields[c.focus].update(key)
		c.errLine = "" // typing may fix the cause; drop the stale message
	}
	return m, nil
}

// msgComposeFocusStep moves focus across focusable fields, wrapping.
func msgComposeFocusStep(c *msgCompose, dir int) int {
	total := len(c.fields)
	i := c.focus
	for k := 0; k < total; k++ {
		i = (i + dir + total) % total
		if c.fields[i].focusable() {
			return i
		}
	}
	return c.focus
}

// submitMsgCompose sends the composed message through the injected DI closure
// (which stamps From = the dev's own dev_id and rides Store.Send — the
// consent-gated product path). The append is the O(1) local outbox write
// (<1 ms budget), so it runs synchronously like the authoring save; the toast
// and the thread re-read ride tea.Cmds.
func (m Model) submitMsgCompose() (tea.Model, tea.Cmd) {
	c := m.msgCompose
	sb, err := c.buildBody()
	if err != nil {
		c.errLine = err.Error()
		return m, nil
	}
	err = m.sendMessage(c.threadID, c.kind, sb)
	switch {
	case err == nil:
		m.msgCompose = nil
		m.msgToast = okStyle.Render("✓ message sent — syncs on next tick")
		cmds := []tea.Cmd{tea.ClearScreen}
		if m.view == viewThread && m.msgThreadID != "" {
			if cmd := m.loadThreadCmd(m.msgThreadID); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if cmd := m.scheduleMsgRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
		return m, tea.Batch(cmds...)
	case errors.Is(err, msg.ErrConsentRequired):
		// Raced an external consent reset: fall back to the opt-in prompt.
		c.consentPrompt = true
		return m, nil
	case errors.Is(err, msg.ErrMessagingDisabled):
		// Revoked (possibly externally, e.g. `msg consent revoke` while the
		// TUI is open): the send is blocked; show the honest disabled state.
		m.msgCompose = nil
		m.msgDisabled = true
		return m, tea.ClearScreen
	default:
		c.errLine = err.Error()
		return m, nil
	}
}

// msgComposeView renders the compose form (or its consent prompt) — pure
// formatting of the form state, framed by composeScreen like every view.
func (m Model) msgComposeView() string {
	c := m.msgCompose
	if c == nil {
		return ""
	}
	if c.consentPrompt {
		parts := []string{
			panelTitleStyle.Render("Enable secure messaging with your admin?"),
			"",
			labelStyle.Render("Sending requests, feedback, and suggestions to your org admin is OPT-IN."),
			labelStyle.Render("Message bodies are stored locally under the tool config dir and sync only"),
			labelStyle.Render("while consent stays granted. Revoking wipes local bodies and signals the"),
			labelStyle.Render("server to erase its copy (two-phase purge receipt)."),
			"",
			accentStyle.Render("y") + labelStyle.Render(" enable messaging  ·  ") + accentStyle.Render("n") + labelStyle.Render(" not now"),
		}
		if c.errLine != "" {
			parts = append(parts, "", warnStyle.Render(c.errLine))
		}
		return lipgloss.JoinVertical(lipgloss.Left, parts...)
	}

	title := "New message"
	if c.kind == "feedback" {
		title = "Send feedback"
	}
	parts := []string{
		panelTitleStyle.Render(title) + dimStyle.Render("  → "+c.threadID),
		subtitleStyle.Render("tab moves · ctrl+s sends · esc cancels"),
	}
	for i, f := range c.fields {
		live := i == c.focus && f.focusable()
		marker, ftitle := "  ", dimStyle.Render(f.title())
		if live {
			marker, ftitle = accentStyle.Render("▸ "), panelTitleStyle.Render(f.title())
		}
		parts = append(parts, lipgloss.JoinVertical(lipgloss.Left, marker+ftitle, f.view(live)))
	}
	if c.errLine != "" {
		parts = append(parts, warnStyle.Render("cannot send: "+c.errLine))
	}
	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

// msgDisabledLine is the honest "messaging disabled" empty state (CHAT-020,
// P13): rendered by the messaging views after a revoke instead of a broken or
// silent surface.
func msgDisabledLine() string {
	return warnStyle.Render("messaging disabled") + dimStyle.Render(" — chat consent was revoked; local bodies purged. Composing is off until re-enabled.")
}
