// Command bivir is a local coding agent that runs as a native desktop window.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/config"
	"bivir.local/code/internal/desktop"
	"bivir.local/code/internal/jailbreaks"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

const version = "0.2.3"

func usageText() string {
	return fmt.Sprintf(`bivir code %s — локальный ИИ-агент для работы с кодом

Использование:
  bivir [флаги]

Флаги:
  -C dir      рабочая папка проекта (по умолчанию текущая)
  -version    показать версию и выйти
  -debug      включить инструменты разработчика WebView2
  -h, -help   показать эту справку

Где хранятся данные (%%APPDATA%%\.bivir, можно изменить через BIVIR_HOME):
  config.json   настройки, ключи провайдеров, тема
  sessions/     история чатов
  skills/       личные навыки (<навык>/SKILL.md)
  jailbreaks/   личные джейлбрейки (<id>.md)
  backgrounds/  фоновые изображения своих тем
  webview2/     данные встроенного браузера WebView2
`, version)
}

func main() {
	flags := flag.NewFlagSet("bivir", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	workspace := flags.String("C", "", "workspace directory")
	showVersion := flags.Bool("version", false, "print version")
	debug := flags.Bool("debug", false, "enable WebView2 developer tools")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeOut(usageText())
			return
		}
		writeOut("bivir: " + err.Error() + "\n\n" + usageText())
		os.Exit(2)
	}

	if *showVersion || (flags.NArg() > 0 && flags.Arg(0) == "version") {
		writeOut(fmt.Sprintf("bivir code %s\n", version))
		return
	}
	if flags.NArg() > 0 && flags.Arg(0) == "help" {
		writeOut(usageText())
		return
	}
	if flags.NArg() > 0 {
		writeOut("bivir: лишний аргумент «" + flags.Arg(0) + "»\n\n" + usageText())
		os.Exit(2)
	}

	root := *workspace
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			fatal("не удалось определить текущую папку: %v", err)
		}
		root = wd
	}
	root, err := filepath.Abs(root)
	if err != nil {
		fatal("некорректный путь к рабочей папке: %v", err)
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		fatal("рабочая папка не найдена: %s", root)
	}

	dataDir := config.Dir()
	cfg, err := config.Load()
	if err != nil {
		fatal("не удалось загрузить настройки: %v", err)
	}
	st, err := store.New(filepath.Join(dataDir, "sessions"))
	if err != nil {
		fatal("не удалось создать папку данных: %v", err)
	}
	reg := skills.New(root, dataDir)
	jbs := jailbreaks.New(root, dataDir)
	mgr := agent.NewManager(root, cfg, st, reg, jbs)

	err = desktop.Run(desktop.RunOptions{
		Version:    version,
		Root:       root,
		DataDir:    dataDir,
		Cfg:        cfg,
		Store:      st,
		Skills:     reg,
		Jailbreaks: jbs,
		Mgr:        mgr,
		Debug:      *debug,
	})
	if err != nil {
		fatal("%v", err)
	}
}

// writeOut prints informational output. A GUI-subsystem build has no console
// of its own, so it attaches to the caller's console when there is one and
// falls back to a native message box otherwise.
func writeOut(text string) {
	if f, ok := attachConsole(); ok {
		_, _ = f.WriteString(text)
		_ = f.Close()
		return
	}
	if _, err := os.Stdout.WriteString(text); err == nil {
		return
	}
	desktop.ShowMessage("bivir code", strings.TrimRight(text, "\n"), false)
}

func fatal(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if _, err := os.Stderr.WriteString("bivir: " + msg + "\n"); err == nil {
		os.Exit(1)
	}
	desktop.ShowMessage("bivir code — ошибка запуска", msg, true)
	os.Exit(1)
}
