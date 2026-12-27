package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeWS(t *testing.T, root, rel, content string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func newExec(t *testing.T) (*Executor, string, string) {
	t.Helper()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return NewExecutor(root, nil), root, tmp
}

func runTool(t *testing.T, e *Executor, name, args string) (string, map[string]any, error) {
	t.Helper()
	return e.Run(context.Background(), name, args)
}

func TestReadFile(t *testing.T) {
	e, root, _ := newExec(t)
	writeWS(t, root, "a.txt", "alpha\nbeta\ngamma\n")
	writeWS(t, root, "empty.txt", "")

	out, meta, err := runTool(t, e, "read_file", `{"path":"a.txt"}`)
	if err != nil {
		t.Fatalf("read_file: %v", err)
	}
	for _, want := range []string{"a.txt (3 lines)", "1| alpha", "2| beta", "3| gamma"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if meta["lines"] != 3 || meta["shown"] != 3 || meta["path"] != "a.txt" {
		t.Errorf("meta = %v", meta)
	}

	out, meta, err = runTool(t, e, "read_file", `{"path":"a.txt","offset":2,"limit":1}`)
	if err != nil {
		t.Fatalf("read_file paged: %v", err)
	}
	if !strings.Contains(out, "2| beta") || strings.Contains(out, "1| alpha") || !strings.Contains(out, "lines 2-2 of 3 shown; use offset=3") {
		t.Errorf("paged output:\n%s", out)
	}
	if meta["shown"] != 1 {
		t.Errorf("meta = %v", meta)
	}

	if _, _, err := runTool(t, e, "read_file", `{"path":"a.txt","offset":99}`); err == nil {
		t.Error("offset beyond EOF should error")
	}
	if _, _, err := runTool(t, e, "read_file", `{"path":"missing.txt"}`); err == nil || !strings.Contains(err.Error(), "file not found") {
		t.Errorf("missing file err = %v", err)
	}
	if _, _, err := runTool(t, e, "read_file", `{"path":".","limit":1}`); err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Errorf("directory read err = %v", err)
	}
	out, meta, err = runTool(t, e, "read_file", `{"path":"empty.txt"}`)
	if err != nil || out != "(empty file)" || meta["lines"] != 0 {
		t.Errorf("empty read = %q %v %v", out, meta, err)
	}
}

func TestWriteFileAndDiff(t *testing.T) {
	e, root, _ := newExec(t)

	out, meta, err := runTool(t, e, "write_file", `{"path":"sub/new.txt","content":"one\ntwo\n"}`)
	if err != nil {
		t.Fatalf("write_file: %v", err)
	}
	if !strings.HasPrefix(out, "Created sub/new.txt") {
		t.Errorf("out = %q", out)
	}
	if meta["created"] != true || meta["lines"] != 2 || meta["bytes"] != 8 {
		t.Errorf("meta = %v", meta)
	}
	diff, ok := meta["diff"].([]map[string]string)
	if !ok || len(diff) != 2 || diff[0]["t"] != "+" || diff[1]["s"] != "two" {
		t.Errorf("diff = %#v", meta["diff"])
	}
	raw, err := os.ReadFile(filepath.Join(root, "sub", "new.txt"))
	if err != nil || string(raw) != "one\ntwo\n" {
		t.Errorf("written file = %q, %v", raw, err)
	}

	out, meta, err = runTool(t, e, "write_file", `{"path":"sub/new.txt","content":"replaced\n"}`)
	if err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if !strings.HasPrefix(out, "Overwrote sub/new.txt") || meta["created"] != false {
		t.Errorf("overwrite out=%q meta=%v", out, meta)
	}

	if _, _, err := runTool(t, e, "write_file", `{"path":"x.txt"}`); err == nil || !strings.Contains(err.Error(), "content") {
		t.Errorf("missing content err = %v", err)
	}
}

func TestEditFile(t *testing.T) {
	e, root, _ := newExec(t)
	writeWS(t, root, "code.txt", "alpha\nbeta\ngamma\nbeta\n")

	// Ambiguous replacement without replace_all must fail and leave the file alone.
	if _, _, err := runTool(t, e, "edit_file", `{"path":"code.txt","old_string":"beta","new_string":"BETA"}`); err == nil || !strings.Contains(err.Error(), "matches 2 times") {
		t.Errorf("ambiguous edit err = %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "code.txt"))
	if string(raw) != "alpha\nbeta\ngamma\nbeta\n" {
		t.Fatalf("file changed by failed edit: %q", raw)
	}

	out, meta, err := runTool(t, e, "edit_file", `{"path":"code.txt","old_string":"beta","new_string":"BETA","replace_all":true}`)
	if err != nil {
		t.Fatalf("edit replace_all: %v", err)
	}
	if !strings.Contains(out, "replaced 2 occurrence(s)") || meta["replaced"] != 2 {
		t.Errorf("out=%q meta=%v", out, meta)
	}
	raw, _ = os.ReadFile(filepath.Join(root, "code.txt"))
	if string(raw) != "alpha\nBETA\ngamma\nBETA\n" {
		t.Errorf("file after replace_all = %q", raw)
	}

	if _, _, err := runTool(t, e, "edit_file", `{"path":"code.txt","old_string":"nope","new_string":"x"}`); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing old_string err = %v", err)
	}
	if _, _, err := runTool(t, e, "edit_file", `{"path":"code.txt","old_string":"","new_string":"x"}`); err == nil {
		t.Error("empty old_string should error")
	}
	if _, _, err := runTool(t, e, "edit_file", `{"path":"nope.txt","old_string":"a","new_string":"b"}`); err == nil {
		t.Error("missing file edit should error")
	}

	// Identical replacement is reported, not treated as an error.
	out, meta, err = runTool(t, e, "edit_file", `{"path":"code.txt","old_string":"alpha","new_string":"alpha"}`)
	if err != nil || !strings.Contains(out, "No changes") || meta["unchanged"] != true {
		t.Errorf("no-op edit = %q %v %v", out, meta, err)
	}
}

func TestEditFilePreservesCRLF(t *testing.T) {
	e, root, _ := newExec(t)
	writeWS(t, root, "win.txt", "one\r\ntwo\r\nthree\r\n")
	out, _, err := runTool(t, e, "edit_file", `{"path":"win.txt","old_string":"two","new_string":"TWO"}`)
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if !strings.Contains(out, "replaced 1") {
		t.Errorf("out = %q", out)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "win.txt"))
	if string(raw) != "one\r\nTWO\r\nthree\r\n" {
		t.Errorf("CRLF not preserved: %q", raw)
	}
}

func TestPathContainment(t *testing.T) {
	e, root, tmp := newExec(t)
	writeWS(t, tmp, "secret.txt", "outside")
	writeWS(t, root, "inside.txt", "inside")

	for _, p := range []string{"../secret.txt", "sub/../../secret.txt", filepath.Join(tmp, "secret.txt")} {
		args, _ := json.Marshal(map[string]string{"path": p})
		if _, _, err := runTool(t, e, "read_file", string(args)); err == nil || !strings.Contains(err.Error(), "outside the workspace") {
			t.Errorf("read %q err = %v, want outside-workspace error", p, err)
		}
	}
	if _, _, err := runTool(t, e, "write_file", `{"path":"../escape.txt","content":"x"}`); err == nil {
		t.Error("write outside workspace should be refused")
	}
	if _, err := os.Stat(filepath.Join(tmp, "escape.txt")); !os.IsNotExist(err) {
		t.Error("escaped file was created")
	}
	if out, _, err := runTool(t, e, "read_file", `{"path":"inside.txt"}`); err != nil || !strings.Contains(out, "inside") {
		t.Errorf("inside read = %q, %v", out, err)
	}
}

func TestListDir(t *testing.T) {
	e, root, _ := newExec(t)
	writeWS(t, root, "a.txt", "a")
	writeWS(t, root, "sub/b.go", "b")
	writeWS(t, root, "sub/deep/c.md", "c")
	writeWS(t, root, ".git/config", "ignored")
	writeWS(t, root, "node_modules/x.js", "ignored")

	out, meta, err := runTool(t, e, "list_dir", `{"path":".","depth":2}`)
	if err != nil {
		t.Fatalf("list_dir: %v", err)
	}
	lines := strings.Split(out, "\n")
	want := []string{"sub/", "  deep/", "  b.go", "a.txt"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Errorf("tree = %q, want %q", out, strings.Join(want, "|"))
	}
	if meta["entries"] != len(lines) {
		t.Errorf("meta = %v", meta)
	}
	if strings.Contains(out, ".git") || strings.Contains(out, "node_modules") {
		t.Errorf("ignored dirs leaked into listing:\n%s", out)
	}

	out, _, err = runTool(t, e, "list_dir", `{"path":"sub","depth":1}`)
	if err != nil || strings.Contains(out, "c.md") || !strings.Contains(out, "deep/") {
		t.Errorf("depth=1 listing = %q, %v", out, err)
	}
	if _, _, err := runTool(t, e, "list_dir", `{"path":"a.txt"}`); err == nil || !strings.Contains(err.Error(), "is a file") {
		t.Errorf("file list err = %v", err)
	}
	if _, _, err := runTool(t, e, "list_dir", `{"path":"nope"}`); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("missing dir err = %v", err)
	}
}

func TestGlob(t *testing.T) {
	e, root, _ := newExec(t)
	writeWS(t, root, "main.go", "package main")
	writeWS(t, root, "sub/b.go", "package sub")
	writeWS(t, root, "sub/deep/c.md", "c")
	writeWS(t, root, "README.md", "readme")
	writeWS(t, root, "node_modules/x/y.go", "ignored")

	cases := []struct {
		pattern string
		want    []string
	}{
		{"*.go", []string{"main.go", "sub/b.go"}},
		{"**/*.md", []string{"README.md", "sub/deep/c.md"}},
		{"sub/*.go", []string{"sub/b.go"}},
		{"*.txt", nil},
	}
	for _, c := range cases {
		args, _ := json.Marshal(map[string]string{"pattern": c.pattern})
		out, meta, err := runTool(t, e, "glob", string(args))
		if err != nil {
			t.Fatalf("glob %q: %v", c.pattern, err)
		}
		if len(c.want) == 0 {
			if !strings.Contains(out, "No files match") || meta["count"] != 0 {
				t.Errorf("glob %q = %q %v", c.pattern, out, meta)
			}
			continue
		}
		got := strings.Split(out, "\n")
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("glob %q = %v, want %v", c.pattern, got, c.want)
		}
		if meta["count"] != len(c.want) {
			t.Errorf("glob %q meta = %v", c.pattern, meta)
		}
	}

	if _, _, err := runTool(t, e, "glob", `{"pattern":""}`); err == nil {
		t.Error("empty pattern should error")
	}
	if _, _, err := runTool(t, e, "glob", `{"pattern":"*.go","path":"missing"}`); err == nil {
		t.Error("missing base should error")
	}
}

func TestGrep(t *testing.T) {
	e, root, _ := newExec(t)
	writeWS(t, root, "a.go", "package a\n// needle here\nfunc Needle() {}\n")
	writeWS(t, root, "sub/b.md", "needle in docs\n")
	writeWS(t, root, "sub/c.txt", "nothing\n")
	writeWS(t, root, "bin.dat", "needle\x00binary")

	out, meta, err := runTool(t, e, "grep", `{"pattern":"needle"}`)
	if err != nil {
		t.Fatalf("grep: %v", err)
	}
	for _, want := range []string{"a.go:2: // needle here", "sub/b.md:1: needle in docs"} {
		if !strings.Contains(out, want) {
			t.Errorf("grep output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "bin.dat") || strings.Contains(out, "c.txt") {
		t.Errorf("unexpected files in grep output:\n%s", out)
	}
	if meta["matches"] != 2 || meta["files"] != 2 {
		t.Errorf("meta = %v", meta)
	}

	// Case-sensitive regex by default; case-insensitive when asked via regex class.
	out, meta, err = runTool(t, e, "grep", `{"pattern":"Needle","include":"*.go"}`)
	if err != nil || !strings.Contains(out, "a.go:3: func Needle() {}") || meta["matches"] != 1 {
		t.Errorf("include+case grep = %q %v %v", out, meta, err)
	}

	// Literal mode escapes regex metacharacters.
	out, meta, err = runTool(t, e, "grep", `{"pattern":"func Needle() {}","literal":true}`)
	if err != nil || meta["matches"] != 1 || !strings.Contains(out, "a.go:3") {
		t.Errorf("literal grep = %q %v %v", out, meta, err)
	}

	out, _, err = runTool(t, e, "grep", `{"pattern":"zzz-nothing"}`)
	if err != nil || !strings.Contains(out, "No matches") {
		t.Errorf("no-match grep = %q %v", out, err)
	}
	if _, _, err := runTool(t, e, "grep", `{"pattern":"("}`); err == nil || !strings.Contains(err.Error(), "invalid regular expression") {
		t.Errorf("invalid regex err = %v", err)
	}
	if _, _, err := runTool(t, e, "grep", `{"pattern":"x","path":"missing"}`); err == nil || !strings.Contains(err.Error(), "path not found") {
		t.Errorf("missing grep path err = %v", err)
	}

	// Searching a single file directly.
	out, meta, err = runTool(t, e, "grep", `{"pattern":"needle","path":"sub/b.md"}`)
	if err != nil || meta["matches"] != 1 || !strings.Contains(out, "sub/b.md:1") {
		t.Errorf("single-file grep = %q %v %v", out, meta, err)
	}
}

func TestBash(t *testing.T) {
	e, root, _ := newExec(t)
	out, meta, err := runTool(t, e, "bash", `{"command":"echo hello-bivir"}`)
	if err != nil {
		t.Skipf("shell unavailable: %v", err)
	}
	if strings.TrimSpace(out) != "hello-bivir" || meta["exit_code"] != 0 {
		t.Errorf("echo: out=%q meta=%v", out, meta)
	}
	if _, ok := meta["duration_ms"]; !ok {
		t.Errorf("duration_ms missing: %v", meta)
	}

	out, meta, err = runTool(t, e, "bash", `{"command":"exit 3"}`)
	if err != nil {
		t.Fatalf("exit 3 should not be a Go error: %v", err)
	}
	if !strings.Contains(out, "[exit code 3]") || meta["exit_code"] != 3 {
		t.Errorf("exit 3: out=%q meta=%v", out, meta)
	}

	// The command runs inside the workspace root.
	pwdCmd := "pwd"
	if runtime.GOOS == "windows" {
		pwdCmd = "(Get-Location).Path"
	}
	out, _, err = runTool(t, e, "bash", `{"command":`+jsonString(pwdCmd)+`}`)
	if err != nil {
		t.Fatalf("pwd: %v", err)
	}
	got := strings.TrimSpace(out)
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(root)) {
		t.Errorf("pwd output = %q, root = %q", got, root)
	}

	if _, _, err := runTool(t, e, "bash", `{"command":"  "}`); err == nil {
		t.Error("empty command should error")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := e.Run(ctx, "bash", `{"command":"echo never"}`); err == nil {
		t.Error("cancelled context should error")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestBashTimeoutKillsCommand(t *testing.T) {
	e, _, _ := newExec(t)
	cmd := "sleep 30"
	if runtime.GOOS == "windows" {
		cmd = "Start-Sleep -Seconds 30"
	}
	start := time.Now()
	_, meta, err := runTool(t, e, "bash", `{"command":`+jsonString(cmd)+`,"timeout_ms":1000}`)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout error, got %v", err)
	}
	if meta["timed_out"] != true {
		t.Errorf("meta = %v", meta)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Errorf("timeout took %s; the command was probably not killed", elapsed)
	}
}

func TestUnknownToolAndBadArgs(t *testing.T) {
	e, _, _ := newExec(t)
	if _, _, err := runTool(t, e, "does_not_exist", `{}`); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("unknown tool err = %v", err)
	}
	if _, _, err := runTool(t, e, "read_file", `{not json`); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Errorf("bad JSON err = %v", err)
	}
}

func TestToolSummary(t *testing.T) {
	cases := []struct{ name, args, want string }{
		{"read_file", `{"path":"a/b.go"}`, "a/b.go"},
		{"read_file", `{}`, "."},
		{"glob", `{"pattern":"*.go"}`, "*.go"},
		{"glob", `{"pattern":"*.go","path":"src"}`, "*.go in src"},
		{"grep", `{"pattern":"TODO","path":"lib"}`, "/TODO/ in lib"},
		{"bash", `{"command":"go test ./...\necho done"}`, "go test ./..."},
		{"web_fetch", `{"url":"https://example.com"}`, "https://example.com"},
		{"skill", `{"name":"code-review"}`, "code-review"},
	}
	for _, c := range cases {
		if got := ToolSummary(c.name, c.args); got != c.want {
			t.Errorf("ToolSummary(%q, %q) = %q, want %q", c.name, c.args, got, c.want)
		}
	}
	long := ToolSummary("bash", `{"command":"`+strings.Repeat("x", 200)+`"}`)
	if len([]rune(long)) != 91 || !strings.HasSuffix(long, "…") {
		t.Errorf("long summary = %q", long)
	}
}

func TestExecutorDefs(t *testing.T) {
	e, _, _ := newExec(t)
	defs := e.Defs()
	if len(defs) != 9 {
		t.Fatalf("Defs len = %d, want 9", len(defs))
	}
	names := map[string]bool{}
	for _, d := range defs {
		names[d.Name] = true
		if d.Description == "" || d.Parameters == nil {
			t.Errorf("tool %q missing description or schema", d.Name)
		}
	}
	for _, want := range []string{"read_file", "write_file", "edit_file", "list_dir", "glob", "grep", "bash", "web_fetch", "skill"} {
		if !names[want] {
			t.Errorf("tool %q missing from defs", want)
		}
	}
}
