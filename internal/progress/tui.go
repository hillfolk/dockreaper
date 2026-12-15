package progress

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var (
	titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	waitStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	runStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))
	doneStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	failStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	hintStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Italic(true)
	boxStyle   = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("12")).
			Padding(0, 2).
			Margin(1, 0)
)

type Model struct {
	title    string
	steps    []Step
	progress progress.Model
	spinner  spinner.Model
	start    time.Time
	elapsed  time.Duration
	finished bool
	err      error
	quitting bool
}

func NewModel(title string) Model {
	p := progress.New(progress.WithDefaultGradient(), progress.WithoutPercentage())
	p.Width = 36
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = runStyle
	return Model{
		title:    title,
		progress: p,
		spinner:  sp,
		start:    time.Now(),
	}
}

type tickMsg time.Time

func tick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, tick())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit
		}
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case tickMsg:
		if !m.finished {
			m.elapsed = time.Since(m.start)
			return m, tick()
		}
		return m, nil
	case StepStartMsg:
		m.steps = append(m.steps, Step{Name: msg.Name, Total: msg.Total, State: StateRunning})
		return m, nil
	case AdvanceMsg:
		if i := m.currentIdx(); i >= 0 {
			m.steps[i].Done++
		}
		return m, nil
	case StepDoneMsg:
		if i := m.currentIdx(); i >= 0 {
			m.steps[i].Done = m.steps[i].Total
			m.steps[i].State = StateDone
		}
		return m, nil
	case FailMsg:
		if i := m.currentIdx(); i >= 0 {
			m.steps[i].State = StateFailed
			m.steps[i].Err = msg.Err
		}
		m.err = msg.Err
		return m, nil
	case FinishedMsg:
		m.finished = true
		m.elapsed = msg.Elapsed
		return m, tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg {
			return tea.Quit()
		})
	}
	return m, nil
}

func (m Model) currentIdx() int {
	for i := len(m.steps) - 1; i >= 0; i-- {
		if m.steps[i].State == StateRunning {
			return i
		}
	}
	return -1
}

func (m Model) View() string {
	var sb strings.Builder
	sb.WriteString(titleStyle.Render(m.title))
	sb.WriteString("\n\n")

	total, done := 0, 0
	for _, s := range m.steps {
		total += s.Total
		done += s.Done
	}
	var pct float64
	if total > 0 {
		pct = float64(done) / float64(total)
	}
	sb.WriteString(m.progress.ViewAs(pct))
	fmt.Fprintf(&sb, "   %s\n\n", m.elapsed.Round(100*time.Millisecond))

	for _, s := range m.steps {
		sb.WriteString("  ")
		sb.WriteString(s.render(m.spinner.View()))
		sb.WriteString("\n")
	}

	sb.WriteString("\n")
	switch {
	case m.err != nil:
		sb.WriteString(failStyle.Render(fmt.Sprintf("error: %v", m.err)))
	case m.finished:
		sb.WriteString(doneStyle.Render("done"))
	case m.quitting:
		sb.WriteString(hintStyle.Render("cancelling..."))
	default:
		sb.WriteString(hintStyle.Render("press q or ctrl-c to cancel"))
	}
	sb.WriteString("\n")

	return boxStyle.Render(sb.String())
}

func (s Step) render(spinnerFrame string) string {
	var icon, name string
	switch s.State {
	case StateWaiting:
		icon = waitStyle.Render(" ")
		name = waitStyle.Render(s.Name)
	case StateRunning:
		icon = spinnerFrame
		name = runStyle.Render(s.Name)
	case StateDone:
		icon = doneStyle.Render("✓")
		name = doneStyle.Render(s.Name)
	case StateFailed:
		icon = failStyle.Render("✗")
		name = failStyle.Render(s.Name)
	}
	return fmt.Sprintf("%s %-16s (%2d/%2d)", icon, name, s.Done, s.Total)
}

type TUIReporter struct {
	p     *tea.Program
	start time.Time
}

func NewTUIReporter(p *tea.Program) *TUIReporter {
	return &TUIReporter{p: p, start: time.Now()}
}

func (r *TUIReporter) StartStep(name string, total int) {
	r.p.Send(StepStartMsg{Name: name, Total: total, At: time.Now()})
}

func (r *TUIReporter) Advance() { r.p.Send(AdvanceMsg{}) }

func (r *TUIReporter) CompleteStep() { r.p.Send(StepDoneMsg{}) }

func (r *TUIReporter) Fail(err error) { r.p.Send(FailMsg{Err: err}) }

func (r *TUIReporter) Done() {
	r.p.Send(FinishedMsg{Elapsed: time.Since(r.start)})
}
