package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"bivir.local/code/internal/agent"
	"bivir.local/code/internal/skills"
	"bivir.local/code/internal/store"
)

type sessionsLoadedMsg struct{ sessions []store.Summary }
type skillsLoadedMsg struct{ skills []skills.Skill }
type modelsFetchedMsg struct {
	provider string
	models   []string
	err      error
}
type eventsClosedMsg struct{}
type toastExpiredMsg struct{ seq int }
type spinnerTickMsg struct{}

// waitEvent blocks until the next agent event arrives on ch.
func waitEvent(ch chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return eventsClosedMsg{}
		}
		return ev
	}
}

func loadSessionsCmd(st *store.Store) tea.Cmd {
	return func() tea.Msg { return sessionsLoadedMsg{sessions: st.List()} }
}

func loadSkillsCmd(reg *skills.Registry) tea.Cmd {
	return func() tea.Msg { return skillsLoadedMsg{skills: reg.List()} }
}

func fetchModelsCmd(mgr *agent.Manager, id string) tea.Cmd {
	return func() tea.Msg {
		p, _, err := mgr.ResolveProvider(id)
		if err != nil {
			return modelsFetchedMsg{provider: id, err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		models, err := p.Models(ctx)
		return modelsFetchedMsg{provider: id, models: models, err: err}
	}
}

func expireToastCmd(seq int, d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return toastExpiredMsg{seq: seq} })
}

func spinnerTickCmd() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return spinnerTickMsg{} })
}
