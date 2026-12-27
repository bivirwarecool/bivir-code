package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/llm"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func (a *App) spinner() string { return spinnerFrames[a.frame%len(spinnerFrames)] }

// chatCache memoizes rendered message blocks for one (theme, width, detail) epoch.
type chatCache struct {
	epoch  string
	blocks map[string][]string
}

func (a *App) invalidateChat() { a.chatCache = nil }

func (a *App) chatEpoch(cw int) string {
	return fmt.Sprintf("%s|%d|%v|%d", a.theme.ID, cw, a.verbose, int(a.profile))
}

func argString(args map[string]any, key string) string {
	if v, ok := args[key]; ok && v != nil {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return ""
}

func metaBool(meta map[string]any, key string) bool {
	if meta == nil {
		return false
	}
	v, ok := meta[key]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func metaInt(meta map[string]any, key string) (int, bool) {
	if meta == nil {
		return 0, false
	}
	v, ok := meta[key]
	if !ok {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	case int64:
		return int(n), true
	}
	return 0, false
}

func metaStr(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	if s, ok := meta[key].(string); ok {
		return s
	}
	return ""
}

func fmtMs(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 10000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	return fmt.Sprintf("%.0fs", float64(ms)/1000)
}

// gutterLine composes a 2-cell gutter (mark + space) with a line of at most
// inner cells, painted to width 2+inner on background bg.
func gutterLine(mark, line string, inner int, bg string) string {
	if inner < 4 {
		inner = 4
	}
	lw := ansi.StringWidth(line)
	if lw > inner {
		line = ansi.Truncate(line, inner, "…")
		lw = inner
	}
	return paint(mark+" ", bg, 2) + line + paint("", bg, inner-lw)
}

// lrLine places left and right text on one line of width w, styled.
func lrLine(left, right string, w int) string {
	rw := ansi.StringWidth(right)
	lw := ansi.StringWidth(left)
	if lw+rw+1 > w {
		left = truncate(left, w-rw-2)
		lw = ansi.StringWidth(left)
	}
	gap := w - lw - rw
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + right
}

// callout paints content lines as a full-width callout (colored bar + panel bg).
func callout(barColor, bg string, content []string, w int) []string {
	inner := w - 2
	if inner < 4 {
		inner = 4
	}
	out := make([]string, 0, len(content))
	for _, ln := range content {
		line := fg(barColor, false, false, "▎") + " " + pad(ln, inner)
		out = append(out, paint(line, bg, w))
	}
	return out
}

// ---------------------------------------------------------------------------
// User message
// ---------------------------------------------------------------------------

func (a *App) renderUser(m llm.Msg, cw int, t *Theme) []string {
	text := strings.TrimSpace(sanitize(m.Content))
	if text == "" {
		return nil
	}
	maxBubble := cw * 4 / 5
	if maxBubble > 78 {
		maxBubble = 78
	}
	if maxBubble < 16 {
		maxBubble = maxInt(16, cw-2)
	}
	innerMax := maxBubble - 4 // "│ " + text + " │"
	styled := inlineFormat(text, t)
	var wrapped []string
	for _, para := range strings.Split(styled, "\n") {
		if strings.TrimSpace(para) == "" {
			wrapped = append(wrapped, "")
			continue
		}
		wrapped = append(wrapped, strings.Split(ansi.Wrap(para, innerMax, ""), "\n")...)
	}
	innerW := 0
	for _, ln := range wrapped {
		if w := ansi.StringWidth(ln); w > innerW {
			innerW = w
		}
	}
	if innerW < 6 {
		innerW = 6
	}
	if innerW > innerMax {
		innerW = innerMax
	}
	boxW := innerW + 4
	border := blend(t.UserBubble, t.Accent, 0.38)
	top := fg(border, false, false, "╭"+strings.Repeat("─", innerW+2)+"╮")
	bot := fg(border, false, false, "╰"+strings.Repeat("─", innerW+2)+"╯")
	lines := []string{paint(top, t.UserBubble, boxW)}
	for _, ln := range wrapped {
		row := fg(border, false, false, "│") + " " + pad(ln, innerW) + " " + fg(border, false, false, "│")
		lines = append(lines, paint(row, t.UserBubble, boxW))
	}
	lines = append(lines, paint(bot, t.UserBubble, boxW))

	left := cw - boxW
	if left < 0 {
		left = 0
	}
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		out = append(out, paint("", t.BG, left)+ln)
	}
	return out
}

// ---------------------------------------------------------------------------
// Reasoning
// ---------------------------------------------------------------------------

// reasoningLines returns inner content lines (width <= inner) for a reasoning
// block: muted italic text, trimmed to four lines unless verbose details are on.
func (a *App) reasoningLines(text string, inner int, t *Theme) []string {
	wrapped := wrapText(strings.TrimSpace(text), inner)
	limit := len(wrapped)
	hidden := 0
	if !a.verbose && limit > 4 {
		hidden = limit - 4
		limit = 4
	}
	var out []string
	for i := 0; i < limit; i++ {
		out = append(out, fg(t.Muted, false, true, wrapped[i]))
	}
	if hidden > 0 {
		out = append(out, fg(t.Faint, false, true, fmt.Sprintf("… %d more lines · Ctrl+O", hidden)))
	}
	return out
}

// ---------------------------------------------------------------------------
// Assistant message
// ---------------------------------------------------------------------------

func (a *App) renderAssistant(m llm.Msg, cw int, t *Theme) []string {
	inner := cw - 2
	var body []string // lines of width inner (unpainted bg-less, or pre-painted callouts/boxes)

	if strings.TrimSpace(m.Reasoning) != "" {
		body = append(body, a.reasoningLines(m.Reasoning, inner, t)...)
		body = append(body, "")
	}
	if strings.TrimSpace(m.Content) != "" {
		md := a.renderMarkdown(m.Content, inner)
		body = append(body, md...)
	}
	if len(m.ToolCalls) > 0 {
		if len(body) > 0 && !(len(m.ToolCalls) > 0 && strings.TrimSpace(m.Content) == "" && strings.TrimSpace(m.Reasoning) == "") {
			body = append(body, "")
		}
		for i, tc := range m.ToolCalls {
			if i > 0 {
				body = append(body, "")
			}
			for _, ln := range a.toolLines(tc, inner, t) {
				body = append(body, "CALL:"+ln)
			}
		}
	}
	if m.Error != "" {
		if len(body) > 0 {
			body = append(body, "")
		}
		errLines := wrapText("Request failed — "+sanitize(m.Error), inner-2)
		var content []string
		for i, ln := range errLines {
			line := fg(t.Danger, true, false, "✗ "+ln)
			if i > 0 {
				line = fg(t.Danger, true, false, "  "+ln)
			}
			content = append(content, line)
		}
		for _, ln := range callout(t.Danger, t.DangerSoft, content, inner) {
			body = append(body, "CALL:"+ln)
		}
	}

	// prefix gutter: first line gets the mark
	out := make([]string, 0, len(body))
	marked := false
	for _, ln := range body {
		if strings.HasPrefix(ln, "CALL:") {
			// pre-painted full-width line of width inner: prefix 2 gutter cells
			if !marked {
				out = append(out, paint(fg(t.Accent, false, false, "◆"), t.BG, 2)+strings.TrimPrefix(ln, "CALL:"))
				marked = true
			} else {
				out = append(out, paint("", t.BG, 2)+strings.TrimPrefix(ln, "CALL:"))
			}
			continue
		}
		if !marked && strings.TrimSpace(ansi.Strip(ln)) != "" {
			out = append(out, gutterLine(fg(t.Accent, false, false, "◆"), ln, inner, t.BG))
			marked = true
		} else {
			out = append(out, gutterLine(" ", ln, inner, t.BG))
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Tool cards
// ---------------------------------------------------------------------------

func toolVerb(name string) string {
	switch name {
	case "read_file":
		return "Read"
	case "write_file":
		return "Create"
	case "edit_file":
		return "Edit"
	case "list_dir":
		return "List"
	case "glob":
		return "Find"
	case "grep":
		return "Search"
	case "bash":
		return "Run"
	case "web_fetch":
		return "Fetch"
	case "skill":
		return "Skill"
	}
	return name
}

func (a *App) toolMetaText(name string, st *toolState) string {
	if st == nil {
		return ""
	}
	m := st.meta
	var parts []string
	if d := fmtMs(st.duration); d != "" {
		parts = append(parts, d)
	}
	switch name {
	case "read_file":
		if n, ok := metaInt(m, "lines"); ok {
			parts = append(parts, fmt.Sprintf("%d lines", n))
		}
	case "write_file":
		if n, ok := metaInt(m, "lines"); ok {
			verb := "created"
			if !metaBool(m, "created") {
				verb = "overwrote"
			}
			parts = append(parts, fmt.Sprintf("%s %d lines", verb, n))
		}
	case "edit_file":
		if add, ok := metaInt(m, "added"); ok {
			parts = append(parts, fmt.Sprintf("+%d −%d", add, intOr(m, "removed", 0)))
		}
	case "list_dir":
		if n, ok := metaInt(m, "entries"); ok {
			parts = append(parts, fmt.Sprintf("%d entries", n))
		}
	case "glob":
		if n, ok := metaInt(m, "count"); ok {
			parts = append(parts, fmt.Sprintf("%d files", n))
		}
	case "grep":
		if n, ok := metaInt(m, "matches"); ok {
			parts = append(parts, fmt.Sprintf("%d matches", n))
		}
	case "bash":
		if code, ok := metaInt(m, "exit_code"); ok && code != 0 {
			parts = append(parts, fmt.Sprintf("exit %d", code))
		}
	case "web_fetch":
		if code, ok := metaInt(m, "status"); ok {
			parts = append(parts, fmt.Sprintf("HTTP %d", code))
		}
	}
	return strings.Join(parts, " · ")
}

func intOr(m map[string]any, key string, def int) int {
	if v, ok := metaInt(m, key); ok {
		return v
	}
	return def
}

func (a *App) toolLines(tc llm.ToolCall, w int, t *Theme) []string {
	st := a.tools[tc.ID]
	name := tc.Name
	argsJSON := tc.Args
	summary := ""
	status := "queued"
	if st != nil {
		if st.name != "" {
			name = st.name
		}
		if st.args != "" {
			argsJSON = st.args
		}
		if st.summary != "" {
			summary = st.summary
		}
		if st.status != "" {
			status = st.status
		}
	}
	if summary == "" {
		summary = agent.ToolSummary(name, argsJSON)
	}
	args := map[string]any{}
	_ = json.Unmarshal([]byte(argsJSON), &args)

	// Status glyph & bar color
	glyph := "○"
	glyphColor := t.Faint
	bar := t.BorderBright
	switch status {
	case "running", "queued":
		glyph = a.spinner()
		glyphColor = t.Accent
		bar = t.Accent
	case "done":
		glyph = "✓"
		glyphColor = t.OK
		bar = blend(t.Panel, t.OK, 0.55)
	case "error":
		glyph = "✗"
		glyphColor = t.Danger
		bar = t.Danger
	case "denied", "cancelled":
		glyph = "⊘"
		glyphColor = t.Muted
		bar = t.Muted
	case "approval":
		glyph = "⚑"
		glyphColor = t.Warn
		bar = t.Warn
	}

	inner := w - 2 // bar + space
	var content []string

	verb := fg(t.Text, true, false, toolVerb(name))
	target := fg(t.TextSub, false, false, truncate(summary, maxInt(8, inner-24)))
	left := verb + "  " + target
	metaText := ""
	right := ""
	if st != nil {
		metaText = a.toolMetaText(name, st)
	}
	if metaText != "" {
		right = fg(t.Muted, false, false, metaText) + " " + fg(glyphColor, false, false, glyph)
	} else {
		right = fg(glyphColor, false, false, glyph)
	}
	header := lrLine(left, right, inner)
	content = append(content, header)

	// Second line: approval / denied hint
	switch status {
	case "approval":
		content = append(content, fg(t.Warn, false, false, "Waiting for your approval…"))
	case "denied":
		if st == nil || st.meta == nil || !metaBool(st.meta, "readonly") {
			content = append(content, fg(t.Muted, false, false, "Denied — the model was told not to retry"))
		}
	}

	// Body details
	var body []string
	switch name {
	case "bash":
		cmd := sanitize(strings.ReplaceAll(argString(args, "command"), "\t", "  "))
		for i, cl := range wrapText(cmd, inner-3) {
			if i == 0 {
				body = append(body, fg(t.Accent, true, false, "$ ")+fg(t.Text, false, false, cl))
			} else {
				body = append(body, "  "+fg(t.Text, false, false, cl))
			}
		}
		if st != nil && (st.status == "done" || st.status == "error" || st.status == "cancelled") {
			body = append(body, a.outputLines(st, inner, t, 4, 24)...)
		}
	case "edit_file", "write_file":
		if st != nil && st.meta != nil {
			if diff, ok := st.meta["diff"].([]any); ok {
				body = append(body, a.diffLines(diff, metaBool(st.meta, "diff_truncated"), inner, t)...)
			}
		}
		if len(body) == 0 && st != nil && st.output != "" && st.status != "denied" {
			body = append(body, a.outputLines(st, inner, t, 3, 16)...)
		}
	case "read_file":
		if a.verbose && st != nil && st.output != "" {
			body = append(body, a.outputLines(st, inner, t, 0, 16)...)
		}
	case "list_dir", "glob", "grep", "web_fetch":
		if st != nil && st.output != "" && st.status != "denied" {
			body = append(body, a.outputLines(st, inner, t, 3, 20)...)
		}
	case "skill":
		if a.verbose && st != nil && st.output != "" {
			body = append(body, a.outputLines(st, inner, t, 0, 12)...)
		}
	default:
		if st != nil && st.output != "" && st.status != "denied" {
			body = append(body, a.outputLines(st, inner, t, 2, 16)...)
		}
	}

	if len(body) > 0 {
		content = append(content, separatorLine(inner, t)...)
		content = append(content, body...)
	}
	return callout(bar, t.Panel, content, w)
}

// separatorLine draws a subtle dotted rule inside a callout.
func separatorLine(inner int, t *Theme) []string {
	if inner < 4 {
		return nil
	}
	return []string{fg(t.Border, false, false, strings.Repeat("╌", inner))}
}

// outputLines formats tool output for a callout body.
func (a *App) outputLines(st *toolState, inner int, t *Theme, compact, verbose int) []string {
	out := st.output
	if out == "" {
		return nil
	}
	// The agent appends "[exit code N]" for failing commands; exit is summarized in the header.
	if code, ok := metaInt(st.meta, "exit_code"); ok && code != 0 {
		out = strings.TrimSuffix(out, fmt.Sprintf("\n\n[exit code %d]", code))
		out = strings.TrimSuffix(out, fmt.Sprintf("\n\nError: command timed out after %s", ""))
	}
	raw := wrapText(strings.TrimRight(out, "\n"), inner-2)
	limit := compact
	if a.verbose {
		limit = verbose
	}
	if limit <= 0 {
		return nil
	}
	hidden := 0
	if len(raw) > limit {
		hidden = len(raw) - limit
		raw = raw[:limit]
	}
	color := t.TextSub
	if st.status == "error" {
		color = blend(t.Text, t.Danger, 0.55)
	}
	var lines []string
	for _, ln := range raw {
		lines = append(lines, "  "+fg(color, false, false, ln))
	}
	if hidden > 0 {
		lines = append(lines, "  "+fg(t.Faint, false, true, fmt.Sprintf("… %d more lines · Ctrl+O", hidden)))
	}
	return lines
}

func (a *App) diffLines(diff []any, truncated bool, inner int, t *Theme) []string {
	limit := 8
	if a.verbose {
		limit = 50
	}
	var out []string
	count := 0
	for _, item := range diff {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind := fmt.Sprint(m["t"])
		text := sanitize(fmt.Sprint(m["s"]))
		if kind == "" || text == "<nil>" {
			continue
		}
		if count >= limit {
			break
		}
		wrapped := wrapText(strings.ReplaceAll(text, "\t", "  "), inner-4)
		for wi, wl := range wrapped {
			prefix := "  "
			color := t.Muted
			if wi == 0 {
				switch kind {
				case "+":
					prefix, color = "+ ", t.OK
				case "-":
					prefix, color = "- ", t.Danger
				}
			}
			out = append(out, fg(color, false, false, prefix+wl))
			count++
			if count >= limit {
				break
			}
		}
		if count >= limit {
			break
		}
	}
	if count >= limit || truncated {
		out = append(out, fg(t.Faint, false, true, "  … diff truncated · Ctrl+O shows more"))
	}
	return out
}

// ---------------------------------------------------------------------------
// Live (streaming) block
// ---------------------------------------------------------------------------

func (a *App) renderLive(cw int, t *Theme) []string {
	inner := cw - 2
	var out []string
	mark := fg(t.Accent, false, false, "◆")
	usedMark := false

	if strings.TrimSpace(a.live.Reasoning) != "" {
		for i, ln := range a.reasoningLines(a.live.Reasoning, inner, t) {
			if i == 0 && !usedMark {
				out = append(out, gutterLine(mark, ln, inner, t.BG))
				usedMark = true
			} else {
				out = append(out, gutterLine(" ", ln, inner, t.BG))
			}
		}
	} else if strings.TrimSpace(a.live.Text) == "" && len(a.live.Tools) == 0 {
		line := fg(t.Muted, false, false, a.spinner()+" Thinking…")
		out = append(out, gutterLine(mark, line, inner, t.BG))
		usedMark = true
	}

	if strings.TrimSpace(a.live.Text) != "" {
		md := a.renderMarkdown(a.live.Text, inner)
		for i, ln := range md {
			if i == 0 && !usedMark {
				out = append(out, gutterLine(mark, ln, inner, t.BG))
				usedMark = true
			} else {
				out = append(out, gutterLine(" ", ln, inner, t.BG))
			}
		}
	}

	for _, name := range a.live.Tools {
		label := fg(t.Muted, false, false, a.spinner()+" Preparing "+name+"…")
		if !usedMark {
			out = append(out, gutterLine(mark, label, inner, t.BG))
			usedMark = true
		} else {
			out = append(out, gutterLine(" ", label, inner, t.BG))
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Welcome hero
// ---------------------------------------------------------------------------

var heroPrompts = []struct{ title, prompt string }{
	{"Explain this codebase", "Give me a tour of this workspace: what the project does, how it's structured, and where the main entry points are."},
	{"Find and fix a bug", "Look through this project for a likely bug, explain what's wrong, and fix it."},
	{"Write tests", "Add tests for the most important untested code in this project, then run them."},
	{"Refactor safely", "Find the messiest part of this codebase and refactor it in small, safe steps."},
}

func (a *App) renderHero(cw, avail int, t *Theme) []string {
	center := func(s string) string {
		w := ansi.StringWidth(s)
		if w >= cw {
			return pad(s, cw)
		}
		left := (cw - w) / 2
		return strings.Repeat(" ", left) + s + strings.Repeat(" ", cw-w-left)
	}
	markStyle := fg(t.Accent, true, false, "◆")
	title := fg(t.Text, true, false, "bivir") + " " + fg(t.Muted, false, false, "code")
	sub := fg(t.Muted, false, false, "A fast, local coding agent for your workspace.")

	var rows []string
	rows = append(rows, "")
	rows = append(rows, center(markStyle))
	rows = append(rows, "")
	rows = append(rows, center(title))
	rows = append(rows, center(sub))
	rows = append(rows, "")

	// 2×2 prompt grid
	colW := (cw - 8) / 2
	if colW < 22 {
		colW = maxInt(18, cw-4)
	}
	gridW := colW*2 + 2
	if gridW > cw {
		gridW = cw
		colW = (gridW - 2) / 2
	}
	padLeft := (cw - gridW) / 2
	if padLeft < 0 {
		padLeft = 0
	}
	cell := func(title string) string {
		return fg(t.Accent, false, false, "› ") + fg(t.TextSub, false, false, truncate(title, colW-2))
	}
	for i := 0; i < len(heroPrompts); i += 2 {
		left := cell(heroPrompts[i].title)
		right := ""
		if i+1 < len(heroPrompts) {
			right = cell(heroPrompts[i+1].title)
		}
		row := strings.Repeat(" ", padLeft) + pad(left, colW) + "  " + right
		rows = append(rows, row)
	}
	rows = append(rows, "")

	// Provider hint
	prov := a.currentProviderInfo()
	if prov == nil {
		rows = append(rows, center(fg(t.Warn, false, false, "No model selected")+"  "+fg(t.Faint, false, false, "· Ctrl+P to pick a model · Ctrl+, to add a key")))
	} else if !prov.Configured {
		rows = append(rows, center(fg(t.Warn, false, false, prov.Name+" isn't connected yet")+"  "+fg(t.Faint, false, false, "· Ctrl+, to add an API key")))
	}

	if avail > len(rows)+2 {
		top := (avail - len(rows)) * 2 / 5
		if top < 1 {
			top = 1
		}
		pre := make([]string, top)
		rows = append(pre, rows...)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, paint(r, t.BG, cw))
	}
	return out
}

// ---------------------------------------------------------------------------
// Chat assembly & viewport
// ---------------------------------------------------------------------------

// chatBlocks returns every chat block (each a slice of painted lines).
func (a *App) chatBlocks(cw int) [][]string {
	epoch := a.chatEpoch(cw)
	if a.chatCache == nil || a.chatCache.epoch != epoch {
		a.chatCache = &chatCache{epoch: epoch, blocks: map[string][]string{}}
	}
	var blocks [][]string
	for _, m := range a.messages {
		switch m.Role {
		case "user":
			key := m.ID
			if key == "" || m.ID == "" {
				key = fmt.Sprintf("u%d|%d", m.CreatedAt, shortHash(m.Content))
			}
			lines, ok := a.chatCache.blocks[key]
			if !ok {
				lines = a.renderUser(m, cw, a.theme)
				a.chatCache.blocks[key] = lines
			}
			if len(lines) > 0 {
				blocks = append(blocks, lines)
			}
		case "assistant":
			key := m.ID
			if key == "" {
				key = fmt.Sprintf("a%d|%d|%d", m.CreatedAt, len(m.ToolCalls), shortHash(m.Content))
			}
			lines, ok := a.chatCache.blocks[key]
			if !ok {
				lines = a.renderAssistant(m, cw, a.theme)
				a.chatCache.blocks[key] = lines
			}
			if len(lines) > 0 {
				blocks = append(blocks, lines)
			}
		}
	}
	if a.running || strings.TrimSpace(a.live.Text) != "" || strings.TrimSpace(a.live.Reasoning) != "" || len(a.live.Tools) > 0 {
		if live := a.renderLive(cw, a.theme); len(live) > 0 {
			blocks = append(blocks, live)
		}
	}
	return blocks
}

func shortHash(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s) && i < 256; i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

// chatContentLines builds the full scrollback of painted lines (cw wide).
func (a *App) chatContentLines(cw int) []string {
	blocks := a.chatBlocks(cw)
	var all []string
	blank := paint("", a.theme.BG, cw)
	all = append(all, blank)
	for i, b := range blocks {
		if i > 0 {
			all = append(all, blank)
		}
		all = append(all, b...)
	}
	return all
}

// chatViewHeight is the number of rows available for the transcript.
func (a *App) chatViewHeight() int {
	h := a.height - a.topbarHeight() - a.composerHeight() - 1
	if h < 3 {
		h = 3
	}
	return h
}

// chatViewLines renders the visible transcript rows (each exactly mainW wide).
func (a *App) chatViewLines() []string {
	mw := a.mainW()
	cw := a.chatW()
	left := a.chatLeft()
	right := mw - cw - left
	viewH := a.chatViewHeight()
	bg := a.theme.BG

	leftPad := paint("", bg, left)
	rightPad := paint("", bg, right)
	wrapRow := func(s string) string { return leftPad + s + rightPad }

	empty := len(a.messages) == 0 && !a.running && strings.TrimSpace(a.live.Text) == "" && strings.TrimSpace(a.live.Reasoning) == ""
	if empty {
		hero := a.renderHero(cw, viewH, a.theme)
		rows := make([]string, 0, viewH)
		for i := 0; i < viewH; i++ {
			if i < len(hero) {
				rows = append(rows, wrapRow(hero[i]))
			} else {
				rows = append(rows, wrapRow(paint("", bg, cw)))
			}
		}
		return rows
	}

	all := a.chatContentLines(cw)
	total := len(all)
	maxScroll := total - viewH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if a.scrollFromBottom > maxScroll {
		a.scrollFromBottom = maxScroll
	}
	if a.scrollFromBottom < 0 {
		a.scrollFromBottom = 0
	}
	end := total - a.scrollFromBottom
	start := end - viewH
	if start < 0 {
		start = 0
	}
	rows := make([]string, 0, viewH)
	for i := start; i < end && i < total; i++ {
		rows = append(rows, wrapRow(all[i]))
	}
	for len(rows) < viewH {
		rows = append(rows, wrapRow(paint("", bg, cw)))
	}
	return rows
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
