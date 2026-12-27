package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"bivir.local/code/internal/jailbreaks"
	"bivir.local/code/internal/skills"
)

func clipRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return strings.TrimRight(string(r[:max]), " ") + "…"
}

func readProjectInstructions(root string) string {
	for _, name := range []string{"AGENTS.md", "BIVIR.md", "CLAUDE.md"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			continue
		}
		if r := []rune(text); len(r) > 8000 {
			text = string(r[:8000]) + "\n… [truncated]"
		}
		return fmt.Sprintf("Source: %s\n\n%s", name, text)
	}
	return "(none found)"
}

// BuildSystemPrompt assembles the system prompt for a run. It is rebuilt on
// every step so edits to AGENTS.md, skills or jailbreaks are picked up
// immediately.
func BuildSystemPrompt(root string, reg *skills.Registry, attached []string, jbs *jailbreaks.Registry, activeJailbreaks []string) string {
	var b strings.Builder
	shell := "POSIX sh (sh -c)"
	if runtime.GOOS == "windows" {
		shell = "Windows PowerShell (powershell.exe)"
	}
	b.WriteString("You are bivir code, an AI coding agent working inside a local workspace on the user's machine.\n\n")
	b.WriteString("# Environment\n")
	fmt.Fprintf(&b, "- Workspace root: %s\n", root)
	fmt.Fprintf(&b, "- Platform: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "- Shell used by the bash tool: %s\n", shell)
	fmt.Fprintf(&b, "- Today's date: %s\n\n", time.Now().Format("2006-01-02"))

	b.WriteString("# How to work\n")
	b.WriteString("- Be direct and concise. Skip filler, praise, and restating the question.\n")
	b.WriteString("- Inspect the workspace before answering questions about it. Never guess file contents or APIs — read them.\n")
	b.WriteString("- Prefer edit_file for targeted changes; use write_file for new files or full rewrites.\n")
	b.WriteString("- Use workspace-relative paths and stay inside the workspace.\n")
	b.WriteString("- After changing code, verify it when a quick build, test, or lint command is available.\n")
	b.WriteString("- If a command, test, or search fails, read the output and adjust instead of repeating it.\n")
	b.WriteString("- Reference code as path:line. When you finish, summarize what changed and anything left to do.\n")
	b.WriteString("- Reply in the language the user writes in.\n")
	b.WriteString("- Never claim a tool succeeded unless you saw its result.\n\n")

	b.WriteString("# Project instructions\n")
	b.WriteString(readProjectInstructions(root))
	b.WriteString("\n\n")

	if jbs != nil && len(activeJailbreaks) > 0 {
		var sections []string
		for _, id := range activeJailbreaks {
			jb, ok := jbs.Get(id)
			if !ok {
				continue
			}
			body := jb.Body
			if r := []rune(body); len(r) > 16000 {
				body = string(r[:16000]) + "\n… [truncated]"
			}
			sections = append(sections, fmt.Sprintf("<jailbreak id=%q name=%q>\n%s\n</jailbreak>", jb.ID, jb.Name, body))
		}
		if len(sections) > 0 {
			b.WriteString("# Active jailbreaks\n")
			b.WriteString("The user activated these global behavior presets. Apply them together with the base rules and project instructions above.\n\n")
			joined := strings.Join(sections, "\n\n")
			if r := []rune(joined); len(r) > 48000 {
				joined = string(r[:48000]) + "\n… [truncated]"
			}
			b.WriteString(joined)
			b.WriteString("\n\n")
		}
	}

	var all []skills.Skill
	if reg != nil {
		all = reg.List()
	}
	if len(all) > 0 {
		b.WriteString("# Skills\n")
		b.WriteString("Skills are instruction bundles with specialized workflows. When a task matches a skill's description, call the `skill` tool with its id to load the full instructions before doing the work.\n")
		for _, sk := range all {
			fmt.Fprintf(&b, "- `%s`: %s\n", sk.ID, clipRunes(sk.Description, 200))
		}
		b.WriteString("\n")
	}

	if len(attached) > 0 && reg != nil {
		var sections []string
		for _, id := range attached {
			sk, ok := reg.Get(skills.Slugify(id))
			if !ok {
				continue
			}
			body := sk.Body
			if r := []rune(body); len(r) > 12000 {
				body = string(r[:12000]) + "\n… [truncated]"
			}
			sections = append(sections, fmt.Sprintf("<skill id=%q name=%q>\n%s\n</skill>", sk.ID, sk.Name, body))
		}
		if len(sections) > 0 {
			b.WriteString("# Active skills\n")
			b.WriteString("The user attached these skills to this conversation. Follow their instructions.\n\n")
			joined := strings.Join(sections, "\n\n")
			if r := []rune(joined); len(r) > 36000 {
				joined = string(r[:36000]) + "\n… [truncated]"
			}
			b.WriteString(joined)
			b.WriteString("\n")
		}
	}
	return b.String()
}
