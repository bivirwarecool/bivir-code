package tui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// ---------------------------------------------------------------------------
// Low-level text helpers
// ---------------------------------------------------------------------------

// sanitize strips control characters (including ESC) from untrusted text so
// model or tool output can never inject terminal escape sequences.
func sanitize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			// drop lone carriage returns
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			// drop other control characters
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var resetOrBgRe = regexp.MustCompile("\x1b\\[(?:0|00)?(?:;[0-9;]*)?m")

// paint renders s as one full-width line of exactly w cells on background bg,
// re-applying the background after any inner SGR resets.
func paint(s, bg string, w int) string {
	if w <= 0 {
		return ""
	}
	r, g, b := hexToRGB(bg)
	bgCode := fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
	s = resetOrBgRe.ReplaceAllStringFunc(s, func(m string) string { return m + bgCode })
	s = strings.ReplaceAll(s, "\x1b[49m", bgCode)
	width := ansi.StringWidth(s)
	if width > w {
		s = ansi.Truncate(s, w, "…")
		width = ansi.StringWidth(s)
	}
	if width < w {
		s += strings.Repeat(" ", w-width)
	}
	return bgCode + s + "\x1b[0m"
}

// pad truncates or right-pads s to exactly w visible cells.
func pad(s string, w int) string {
	width := ansi.StringWidth(s)
	if width > w {
		return ansi.Truncate(s, w, "…")
	}
	if width < w {
		return s + strings.Repeat(" ", w-width)
	}
	return s
}

// fg wraps s in a foreground color (and optional bold/italic), without
// resetting the background.
func fg(hex string, bold, italic bool, s string) string {
	if s == "" {
		return ""
	}
	return ansiTrueColor(hex, bold, italic) + s + "\x1b[22;23;39m"
}

// st builds a lipgloss style with optional foreground/background.
func st(f, b string) lipgloss.Style {
	s := lipgloss.NewStyle()
	if f != "" {
		s = s.Foreground(lipgloss.Color(f))
	}
	if b != "" {
		s = s.Background(lipgloss.Color(b))
	}
	return s
}

// wrapText word-wraps plain text to width, preserving explicit newlines.
func wrapText(s string, width int) []string {
	if width < 4 {
		width = 4
	}
	s = sanitize(strings.ReplaceAll(s, "\t", "  "))
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		wrapped := ansi.Wrap(para, width, "")
		out = append(out, strings.Split(wrapped, "\n")...)
	}
	return out
}

// truncate shortens s to w visible cells with an ellipsis.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	if w == 1 {
		return "…"
	}
	return ansi.Truncate(s, w, "…")
}

// hardWrap breaks s into chunks of at most width cells (ANSI-aware).
func hardWrap(s string, width int) []string {
	if width < 2 {
		width = 2
	}
	if ansi.StringWidth(s) <= width {
		return []string{s}
	}
	return strings.Split(ansi.Hardwrap(s, width, true), "\n")
}

// ---------------------------------------------------------------------------
// Inline markdown for short texts (user bubbles, reasoning, labels)
// ---------------------------------------------------------------------------

var (
	reInlineCode = regexp.MustCompile("`([^`\\n]+)`")
	reInlineBold = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	reInlineItal = regexp.MustCompile(`(^|[^*\w])\*([^*\s\n](?:[^*\n]*[^*\s\n])?)\*`)
)

func inlineFormat(s string, t *Theme) string {
	s = sanitize(s)
	s = reInlineCode.ReplaceAllStringFunc(s, func(m string) string {
		return fg(t.Accent, false, false, strings.Trim(m, "`"))
	})
	s = reInlineBold.ReplaceAllString(s, "\x1b[1m$1\x1b[22m")
	s = reInlineItal.ReplaceAllString(s, "$1\x1b[3m$2\x1b[23m")
	return s
}

// ---------------------------------------------------------------------------
// Code blocks with chroma highlighting
// ---------------------------------------------------------------------------

var langAliases = map[string]string{
	"js": "javascript", "jsx": "jsx", "ts": "typescript", "tsx": "tsx", "mjs": "javascript", "cjs": "javascript",
	"py": "python", "rb": "ruby", "rs": "rust", "sh": "bash", "shell": "bash", "zsh": "bash", "console": "bash",
	"ps": "powershell", "ps1": "powershell", "pwsh": "powershell", "yml": "yaml", "md": "markdown",
	"c++": "cpp", "cc": "cpp", "hpp": "cpp", "cs": "csharp", "kt": "kotlin", "html": "html", "htm": "html",
	"xml": "xml", "vue": "vue", "svelte": "svelte", "jsonc": "json", "toml": "toml", "ini": "ini", "env": "bash",
	"dockerfile": "dockerfile", "sql": "sql", "css": "css", "scss": "scss", "less": "less", "diff": "diff",
	"patch": "diff", "go": "go", "golang": "go", "rust": "rust", "java": "java", "kotlin": "kotlin", "swift": "swift",
	"php": "php", "lua": "lua", "r": "r", "perl": "perl", "dart": "dart", "zig": "zig", "elixir": "elixir",
	"graphql": "graphql", "makefile": "makefile", "make": "makefile", "text": "", "txt": "", "plain": "", "": "",
}

type hlRun struct {
	text       string
	color      string
	bold, ital bool
}

func chromaFg(entry chroma.StyleEntry, fallback string) string {
	if entry.Colour.IsSet() {
		return entry.Colour.String()
	}
	return fallback
}

// highlightLines turns source code into lines with truecolor foreground
// styling. The returned strings never reset the background.
func highlightLines(code, lang string, t *Theme) []string {
	raw := strings.ToLower(strings.TrimSpace(lang))
	alias, known := langAliases[raw]
	if !known {
		alias = raw
	}
	lexer := lexers.Get(alias)
	if lexer == nil {
		return plainLines(code, t)
	}
	lexer = chroma.Coalesce(lexer)
	it, err := lexer.Tokenise(nil, code)
	if err != nil {
		return plainLines(code, t)
	}
	var lines [][]hlRun
	var cur []hlRun
	for _, tok := range it.Tokens() {
		entry := t.SynStyle.Get(tok.Type)
		color := chromaFg(entry, t.Text)
		bold := entry.Bold == chroma.Yes
		ital := entry.Italic == chroma.Yes
		val := sanitize(tok.Value)
		parts := strings.Split(val, "\n")
		for pi, part := range parts {
			if pi > 0 {
				lines = append(lines, cur)
				cur = nil
			}
			if part != "" {
				cur = append(cur, hlRun{text: part, color: color, bold: bold, ital: ital})
			}
		}
	}
	lines = append(lines, cur)

	out := make([]string, 0, len(lines))
	for _, runs := range lines {
		var b strings.Builder
		for _, r := range runs {
			if r.color == "" {
				b.WriteString(r.text)
				continue
			}
			b.WriteString(ansiTrueColor(r.color, r.bold, r.ital))
			b.WriteString(r.text)
		}
		b.WriteString("\x1b[22;23;39m")
		out = append(out, b.String())
	}
	return out
}

func plainLines(code string, t *Theme) []string {
	lines := strings.Split(sanitize(code), "\n")
	for i := range lines {
		lines[i] = fg(t.Text, false, false, lines[i])
	}
	return lines
}

// renderCodeBlock draws fenced code inside a rounded frame, full chat width.
// Returned lines already carry the code background.
func renderCodeBlock(code, lang string, width int, t *Theme) []string {
	if width < 24 {
		width = 24
	}
	inner := width - 4 // "│ " + content + " │"
	code = strings.ReplaceAll(sanitize(code), "\t", "    ")
	code = strings.TrimRight(code, "\n")
	if code == "" {
		code = " "
	}
	hl := highlightLines(code, lang, t)
	var rows []string
	for _, ln := range hl {
		if ansi.StringWidth(ln) > inner {
			// Wrap long code lines at word/punctuation boundaries and indent
			// continuation rows so they read as part of the same statement.
			wrapW := inner - 4
			if wrapW < 8 {
				wrapW = 8
			}
			for wi, part := range wrapANSI(ln, wrapW) {
				if wi == 0 {
					rows = append(rows, part)
				} else {
					rows = append(rows, "  "+part)
				}
			}
		} else {
			rows = append(rows, ln)
		}
	}

	bg := t.CodeBG
	lineStyle := st(t.Text, bg)
	borderStyle := st(t.CodeBorder, bg)
	blank := lineStyle.Render(strings.Repeat(" ", inner))

	out := make([]string, 0, len(rows)+3)

	label := strings.TrimSpace(lang)
	if label != "" {
		label = sanitize(label)
		lab := " " + truncate(label, width-16) + " "
		lw := ansi.StringWidth(lab)
		fill := width - 3 - lw // "╭─" + lab + fill + "╮"
		if fill < 1 {
			fill = 1
		}
		top := borderStyle.Render("╭─") + st(t.Accent, bg).Bold(true).Render(lab) + borderStyle.Render(strings.Repeat("─", fill)+"╮")
		out = append(out, paint(top, bg, width))
	} else {
		out = append(out, paint(borderStyle.Render("╭"+strings.Repeat("─", width-2)+"╮"), bg, width))
	}

	for _, row := range rows {
		content := lineStyle.Width(inner).Render(row)
		if ansi.StringWidth(row) > inner {
			content = lineStyle.Render(truncate(row, inner))
		}
		line := borderStyle.Render("│ ") + content + borderStyle.Render(" │")
		out = append(out, paint(line, bg, width))
	}
	if len(rows) == 0 {
		out = append(out, paint(borderStyle.Render("│ ")+blank+borderStyle.Render(" │"), bg, width))
	}
	out = append(out, paint(borderStyle.Render("╰"+strings.Repeat("─", width-2)+"╯"), bg, width))
	return out
}
