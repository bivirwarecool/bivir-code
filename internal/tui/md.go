package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

var (
	mdReFence    = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})\\s*([\\w+#.-]*)")
	mdReHeading  = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	mdReHR       = regexp.MustCompile(`^ {0,3}([-*_])(?:[ \t]*[-*_]){2,}[ \t]*$`)
	mdReQuote    = regexp.MustCompile(`^ {0,3}> ?`)
	mdReList     = regexp.MustCompile(`^(\s*)([-*+]|\d+[.)])\s+(.*)$`)
	mdReTask     = regexp.MustCompile(`^\[([ xX])\]\s+(.*)$`)
	mdReTableSep = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(?:\|\s*:?-{2,}:?\s*)*\|?\s*$`)

	mdReCode    = regexp.MustCompile("`+([^`\n]*?)`+")
	mdReLink    = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	mdReURL     = regexp.MustCompile(`https?://[^\s<>()]+[^\s<>().,;:!?'"]`)
	mdReBold    = regexp.MustCompile(`\*\*([^*\n]+?)\*\*`)
	mdReBoldU   = regexp.MustCompile(`(^|[^\w])__([^_\n]+?)__($|[^\w])`)
	mdReItalic  = regexp.MustCompile(`(^|[^*\w])\*([^*\s\n](?:[^*\n]*?[^*\s\n])?)\*($|[^*\w])`)
	mdReItalicU = regexp.MustCompile(`(^|[^\w])_([^_\s\n](?:[^_\n]*?[^_\s\n])?)_($|[^\w])`)
	mdReStrike  = regexp.MustCompile(`~~([^~\n]+?)~~`)
)

// renderMarkdown renders Markdown into styled lines (ANSI, no background),
// each at most width cells wide.
func (a *App) renderMarkdown(src string, width int) []string {
	if width < 16 {
		width = 16
	}
	src = sanitize(src)
	lines := strings.Split(src, "\n")
	t := a.theme
	var blocks [][]string
	i := 0
	for i < len(lines) {
		l := lines[i]
		if strings.TrimSpace(l) == "" {
			i++
			continue
		}

		// Fenced code block
		if m := mdReFence.FindStringSubmatch(l); m != nil {
			fence := m[1]
			ch := fence[0]
			n := len(fence)
			lang := m[2]
			var buf []string
			j := i + 1
			for ; j < len(lines); j++ {
				trimmed := strings.TrimSpace(lines[j])
				if len(trimmed) >= n && strings.Trim(trimmed, string(ch)) == "" {
					break
				}
				buf = append(buf, lines[j])
			}
			blocks = append(blocks, renderCodeBlock(strings.Join(buf, "\n"), lang, width, t))
			i = j + 1
			continue
		}

		// Heading
		if m := mdReHeading.FindStringSubmatch(l); m != nil {
			level := len(m[1])
			txt := a.mdInline(m[2], t)
			var styled string
			switch {
			case level == 1:
				styled = fg(t.Accent, true, false, txt)
			case level == 2:
				styled = fg(t.Text, true, false, txt)
			default:
				styled = fg(t.TextSub, true, false, txt)
			}
			blocks = append(blocks, wrapANSI(styled, width))
			i++
			continue
		}

		// Horizontal rule
		if mdReHR.MatchString(l) {
			blocks = append(blocks, []string{fg(t.Border, false, false, strings.Repeat("─", width))})
			i++
			continue
		}

		// Blockquote
		if mdReQuote.MatchString(l) {
			var buf []string
			for i < len(lines) && mdReQuote.MatchString(lines[i]) {
				buf = append(buf, mdReQuote.ReplaceAllString(lines[i], ""))
				i++
			}
			inner := a.renderMarkdown(strings.Join(buf, "\n"), width-3)
			bar := fg(t.Border, false, false, "▎")
			out := make([]string, 0, len(inner))
			for _, ln := range inner {
				if ln == "" {
					out = append(out, bar)
				} else {
					out = append(out, bar+" "+ln)
				}
			}
			blocks = append(blocks, out)
			continue
		}

		// Table
		if i+1 < len(lines) && strings.Contains(l, "|") && strings.Contains(lines[i+1], "-") && mdReTableSep.MatchString(lines[i+1]) {
			header := mdSplitRow(l)
			aligns := mdParseAligns(mdSplitRow(lines[i+1]))
			i += 2
			var rows [][]string
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && strings.Contains(lines[i], "|") && !mdReFence.MatchString(lines[i]) {
				rows = append(rows, mdSplitRow(lines[i]))
				i++
			}
			blocks = append(blocks, a.mdTable(header, rows, aligns, width, t))
			continue
		}

		// List
		if mdReList.MatchString(l) {
			out, next := a.mdList(lines, i, width, t)
			blocks = append(blocks, out)
			i = next
			continue
		}

		// Paragraph
		var buf []string
		for i < len(lines) {
			cur := lines[i]
			if strings.TrimSpace(cur) == "" {
				break
			}
			if len(buf) > 0 {
				if mdReFence.MatchString(cur) || mdReHeading.MatchString(cur) || mdReHR.MatchString(cur) || mdReQuote.MatchString(cur) || mdReList.MatchString(cur) {
					break
				}
				if i+1 < len(lines) && strings.Contains(cur, "|") && strings.Contains(lines[i+1], "-") && mdReTableSep.MatchString(lines[i+1]) {
					break
				}
			}
			buf = append(buf, strings.TrimSpace(cur))
			i++
		}
		if len(buf) == 0 {
			i++
			continue
		}
		styled := a.mdInline(strings.Join(buf, " "), t)
		blocks = append(blocks, wrapANSI(styled, width))
	}

	// Join blocks with one blank line between them.
	var out []string
	for _, b := range blocks {
		for len(b) > 0 && strings.TrimSpace(ansi.Strip(b[len(b)-1])) == "" {
			b = b[:len(b)-1]
		}
		for len(b) > 0 && strings.TrimSpace(ansi.Strip(b[0])) == "" {
			b = b[1:]
		}
		if len(b) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, b...)
	}
	return out
}

// wrapANSI word-wraps an ANSI-styled string to width, honoring explicit \n.
func wrapANSI(styled string, width int) []string {
	if width < 4 {
		width = 4
	}
	var out []string
	for _, para := range strings.Split(styled, "\n") {
		if strings.TrimSpace(ansi.Strip(para)) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, strings.Split(ansi.Wrap(para, width, ""), "\n")...)
	}
	return out
}

// mdInline applies inline Markdown (code, links, bold, italic, strike) to text.
func (a *App) mdInline(s string, t *Theme) string {
	var codes []string
	s = mdReCode.ReplaceAllStringFunc(s, func(m string) string {
		inner := strings.Trim(m, "`")
		inner = strings.TrimSuffix(strings.TrimPrefix(inner, " "), " ")
		codes = append(codes, inner)
		return fmt.Sprintf("\x00C%d\x00", len(codes)-1)
	})

	link := func(label, url string, visible bool) string {
		styled := "\x1b[4m" + fg(t.Accent, false, false, label) + "\x1b[24m"
		if visible && url != "" && url != label {
			styled += fg(t.Faint, false, false, " ("+url+")")
		}
		return styled
	}
	s = mdReLink.ReplaceAllStringFunc(s, func(m string) string {
		sm := mdReLink.FindStringSubmatch(m)
		label, url := sm[1], sm[2]
		lower := strings.ToLower(url)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "mailto:") && !strings.HasPrefix(url, "#") {
			return label
		}
		return link(label, "", false)
	})

	s = mdReBold.ReplaceAllString(s, "\x1b[1m$1\x1b[22m")
	s = mdReBoldU.ReplaceAllString(s, "$1\x1b[1m$2\x1b[22m$3")
	s = mdReStrike.ReplaceAllString(s, "\x1b[9m$1\x1b[29m")
	s = mdReItalic.ReplaceAllString(s, "$1\x1b[3m$2\x1b[23m$3")
	s = mdReItalicU.ReplaceAllString(s, "$1\x1b[3m$2\x1b[23m$3")

	s = mdReURL.ReplaceAllStringFunc(s, func(u string) string {
		return "\x1b[4m" + fg(t.Accent, false, false, u) + "\x1b[24m"
	})

	for idx, c := range codes {
		s = strings.ReplaceAll(s, fmt.Sprintf("\x00C%d\x00", idx), fg(t.Accent, false, false, c))
	}
	return s
}

func mdSplitRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if s[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func mdParseAligns(cells []string) []int {
	out := make([]int, len(cells))
	for i, c := range cells {
		t := strings.TrimSpace(c)
		switch {
		case strings.HasPrefix(t, ":") && strings.HasSuffix(t, ":"):
			out[i] = 1
		case strings.HasSuffix(t, ":"):
			out[i] = 2
		default:
			out[i] = 0
		}
	}
	return out
}

func mdAlignCell(s string, w int, align int) string {
	sw := ansi.StringWidth(s)
	if sw >= w {
		return s
	}
	gap := w - sw
	switch align {
	case 1:
		l := gap / 2
		return strings.Repeat(" ", l) + s + strings.Repeat(" ", gap-l)
	case 2:
		return strings.Repeat(" ", gap) + s
	}
	return s + strings.Repeat(" ", gap)
}

// mdTable renders a Markdown table fitted to width.
func (a *App) mdTable(header []string, rows [][]string, aligns []int, width int, t *Theme) []string {
	ncol := len(header)
	if ncol == 0 {
		return nil
	}
	for _, r := range rows {
		if len(r) > ncol {
			ncol = len(r)
		}
	}
	fit := func(r []string) []string {
		out := make([]string, ncol)
		copy(out, r)
		return out
	}
	header = fit(header)
	for i := range rows {
		rows[i] = fit(rows[i])
	}
	// Inline-format every cell and measure natural widths.
	hdr := make([][]string, ncol)
	for c := 0; c < ncol; c++ {
		hdr[c] = []string{a.mdInline(header[c], t)}
	}
	body := make([][][]string, len(rows))
	for r := range rows {
		body[r] = make([][]string, ncol)
		for c := 0; c < ncol; c++ {
			body[r][c] = []string{a.mdInline(rows[r][c], t)}
		}
	}

	const minCol = 4
	cols := make([]int, ncol)
	for c := 0; c < ncol; c++ {
		w := 1
		for _, ln := range wrapANSI(hdr[c][0], 10000) {
			if lw := ansi.StringWidth(ln); lw > w {
				w = lw
			}
		}
		for r := range body {
			for _, ln := range wrapANSI(body[r][c][0], 10000) {
				if lw := ansi.StringWidth(ln); lw > w {
					w = lw
				}
			}
		}
		if w > 40 {
			w = 40
		}
		cols[c] = w
	}
	sepW := 3 // " │ "
	avail := width - sepW*(ncol-1)
	if avail < ncol*minCol {
		avail = ncol * minCol
	}
	total := 0
	for _, c := range cols {
		total += c
	}
	for total > avail {
		idx := -1
		for c := 0; c < ncol; c++ {
			if cols[c] > minCol && (idx == -1 || cols[c] > cols[idx]) {
				idx = c
			}
		}
		if idx == -1 {
			break
		}
		cols[idx]--
		total--
	}

	sep := fg(t.Border, false, false, " │ ")
	wrapCell := func(styled string, w int) []string {
		ls := wrapANSI(styled, w)
		for i := range ls {
			if ansi.StringWidth(ls[i]) > w {
				ls[i] = ansi.Truncate(ls[i], w, "…")
			}
		}
		return ls
	}
	renderRow := func(cells [][]string, bold bool) []string {
		wrapped := make([][]string, ncol)
		height := 1
		for c := 0; c < ncol; c++ {
			lines := wrapCell(cells[c][0], cols[c])
			if bold {
				for i := range lines {
					lines[i] = fg(t.TextSub, true, false, ansi.Strip(lines[i]))
				}
			}
			wrapped[c] = lines
			if len(lines) > height {
				height = len(lines)
			}
		}
		var out []string
		for li := 0; li < height; li++ {
			var b strings.Builder
			for c := 0; c < ncol; c++ {
				cell := ""
				if li < len(wrapped[c]) {
					cell = wrapped[c][li]
				}
				if c > 0 {
					b.WriteString(sep)
				}
				b.WriteString(mdAlignCell(cell, cols[c], aligns[minInt(c, len(aligns)-1)]))
			}
			out = append(out, b.String())
		}
		return out
	}

	var out []string
	out = append(out, renderRow(hdr, true)...)
	// Header underline
	var rule strings.Builder
	for c := 0; c < ncol; c++ {
		if c > 0 {
			rule.WriteString(fg(t.Border, false, false, "─┼─"))
		}
		rule.WriteString(fg(t.Border, false, false, strings.Repeat("─", cols[c])))
	}
	out = append(out, rule.String())
	for r := range body {
		// dim horizontal spacing between body rows
		if r > 0 {
			out = append(out, "")
		}
		out = append(out, renderRow(body[r], false)...)
	}
	return out
}

func leadingSpaces(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' {
			n++
		} else if r == '\t' {
			n += 4
		} else {
			break
		}
	}
	return n
}

// mdList renders a list starting at lines[start] and returns the next index.
func (a *App) mdList(lines []string, start, width int, t *Theme) ([]string, int) {
	first := mdReList.FindStringSubmatch(lines[start])
	baseIndent := leadingSpaces(first[1])
	ordered := first[2][0] >= '0' && first[2][0] <= '9'
	num := 1
	if ordered {
		if n, err := strconv.Atoi(strings.TrimRight(first[2], ".)")); err == nil {
			num = n
		}
	}
	var out []string
	i := start
	for i < len(lines) {
		m := mdReList.FindStringSubmatch(lines[i])
		if m == nil {
			// Allow a single blank line between items of the same list.
			if strings.TrimSpace(lines[i]) == "" && i+1 < len(lines) {
				if nm := mdReList.FindStringSubmatch(lines[i+1]); nm != nil && leadingSpaces(nm[1]) == baseIndent {
					i++
					continue
				}
			}
			break
		}
		indent := leadingSpaces(m[1])
		if indent < baseIndent {
			break
		}
		if indent > baseIndent {
			// Nested list belonging to the previous item.
			sub, next := a.mdList(lines, i, width-2, t)
			for _, sl := range sub {
				out = append(out, "  "+sl)
			}
			i = next
			continue
		}

		content := m[3]
		i++
		// Continuation lines (indented text that is not a list item).
		for i < len(lines) && mdReList.FindStringSubmatch(lines[i]) == nil && strings.TrimSpace(lines[i]) != "" && leadingSpaces(lines[i]) > baseIndent {
			content += " " + strings.TrimSpace(lines[i])
			i++
		}

		prefixStyled := fg(t.Accent, false, false, "• ")
		prefixW := 2
		if ordered {
			label := fmt.Sprintf("%d.", num)
			num++
			prefixStyled = fg(t.Accent, false, false, label+" ")
			prefixW = len(label) + 1
		}
		inner := content
		if tm := mdReTask.FindStringSubmatch(content); tm != nil {
			if tm[1] == " " {
				prefixStyled = fg(t.Muted, false, false, "○ ")
			} else {
				prefixStyled = fg(t.OK, true, false, "✓ ")
			}
			prefixW = 2
			inner = tm[2]
		}
		avail := width - prefixW
		if avail < 10 {
			avail = 10
		}
		styled := a.mdInline(inner, t)
		wrapped := wrapANSI(styled, avail)
		for wi, wl := range wrapped {
			if wi == 0 {
				out = append(out, prefixStyled+wl)
			} else {
				out = append(out, strings.Repeat(" ", prefixW)+wl)
			}
		}
	}
	return out, i
}
