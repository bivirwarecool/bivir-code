// Package tui implements bivir code's native terminal interface.
package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alecthomas/chroma/v2"
)

// Theme is a complete color palette for the interface.
type Theme struct {
	ID    string
	Name  string
	Light bool

	BG, Panel, Panel2, Panel3, Panel4 string
	Text, TextSub, Muted, Faint       string
	Accent, Accent2, AccentInk        string
	OK, Warn, Danger, Info            string
	UserBubble                        string
	CodeBG, CodeHead                  string
	SynKey, SynStr, SynNum, SynCom    string
	SynFn, SynType, SynOp, SynVar     string
	SynTag, SynAttr                   string

	// Derived helpers
	Border       string
	BorderBright string
	Sel          string
	Hover        string
	CodeBorder   string
	AccentSoft   string
	DangerSoft   string
	OKSoft       string
	WarnSoft     string
	SynStyle     *chroma.Style
}

func (t *Theme) finalize() {
	t.Border = blend(t.BG, t.Text, 0.13)
	t.BorderBright = blend(t.BG, t.Text, 0.28)
	t.Sel = blend(t.Panel, t.Accent, 0.2)
	t.Hover = blend(t.Panel, t.Text, 0.07)
	t.CodeBorder = blend(t.CodeBG, t.Text, 0.12)
	t.AccentSoft = blend(t.BG, t.Accent, 0.14)
	t.DangerSoft = blend(t.BG, t.Danger, 0.14)
	t.OKSoft = blend(t.BG, t.OK, 0.12)
	t.WarnSoft = blend(t.BG, t.Warn, 0.14)
	t.SynStyle = t.buildChromaStyle()
}

func (t *Theme) buildChromaStyle() *chroma.Style {
	it := func(hex string, attrs ...string) string {
		parts := []string{hex}
		parts = append(parts, attrs...)
		return strings.Join(parts, " ")
	}
	entries := chroma.StyleEntries{
		chroma.Text:                t.Text,
		chroma.Error:               it(t.Danger, "bold"),
		chroma.Comment:             it(t.SynCom, "italic"),
		chroma.CommentPreproc:      t.SynKey,
		chroma.CommentSpecial:      it(t.SynCom, "bold"),
		chroma.Keyword:             it(t.SynKey, "bold"),
		chroma.KeywordReserved:     it(t.SynKey, "bold"),
		chroma.KeywordNamespace:    t.SynKey,
		chroma.KeywordType:         t.SynType,
		chroma.Operator:            t.SynOp,
		chroma.OperatorWord:        it(t.SynKey, "bold"),
		chroma.Punctuation:         t.SynOp,
		chroma.Name:                t.SynVar,
		chroma.NameBuiltin:         t.SynType,
		chroma.NameTag:             t.SynTag,
		chroma.NameAttribute:       t.SynAttr,
		chroma.NameClass:           it(t.SynType, "bold"),
		chroma.NameConstant:        t.SynNum,
		chroma.NameDecorator:       t.SynFn,
		chroma.NameException:       t.SynType,
		chroma.NameFunction:        t.SynFn,
		chroma.NameOther:           t.SynVar,
		chroma.NameVariable:        t.SynVar,
		chroma.Literal:             t.SynStr,
		chroma.LiteralNumber:       t.SynNum,
		chroma.LiteralString:       t.SynStr,
		chroma.LiteralStringEscape: t.SynNum,
		chroma.LiteralStringRegex:  t.SynStr,
		chroma.GenericDeleted:      t.Danger,
		chroma.GenericEmph:         "italic",
		chroma.GenericInserted:     t.OK,
		chroma.GenericStrong:       "bold",
		chroma.GenericHeading:      it(t.SynKey, "bold"),
		chroma.GenericSubheading:   t.SynFn,
		chroma.Background:          t.Text,
	}
	return chroma.MustNewStyle("bivir-"+t.ID, entries)
}

// hexToRGB parses "#rrggbb".
func hexToRGB(s string) (r, g, b int) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) < 6 {
		return 128, 128, 128
	}
	parse := func(x string) int {
		v, _ := strconv.ParseUint(x, 16, 8)
		return int(v)
	}
	return parse(s[0:2]), parse(s[2:4]), parse(s[4:6])
}

func rgbToHex(r, g, b int) string {
	clamp := func(v int) int {
		if v < 0 {
			return 0
		}
		if v > 255 {
			return 255
		}
		return v
	}
	return fmt.Sprintf("#%02x%02x%02x", clamp(r), clamp(g), clamp(b))
}

// blend mixes color a toward color b. t=0 returns a, t=1 returns b.
func blend(a, b string, t float64) string {
	ar, ag, ab := hexToRGB(a)
	br, bg, bb := hexToRGB(b)
	mix := func(x, y int) int { return int(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return rgbToHex(mix(ar, br), mix(ag, bg), mix(ab, bb))
}

// ansiTrueColor returns a 24-bit foreground escape sequence for a hex color.
func ansiTrueColor(hex string, bold, italic bool) string {
	r, g, b := hexToRGB(hex)
	var sb strings.Builder
	sb.WriteString("\x1b[")
	if bold {
		sb.WriteString("1;")
	}
	if italic {
		sb.WriteString("3;")
	}
	fmt.Fprintf(&sb, "38;2;%d;%d;%dm", r, g, b)
	return sb.String()
}
