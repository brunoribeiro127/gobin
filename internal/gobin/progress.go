package gobin

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
)

// result is what a command did with a binary.
type result struct {
	// text is what to show, or empty to show nothing.
	text string
	// unchanged is true if there was nothing to do.
	unchanged bool
	// planned is true if the command only shows what it would do.
	planned bool
	// freed is the size of the deleted file, if any.
	freed int64
}

// runWithProgress runs a command for each item, with up to the given number of
// them in parallel. It shows the current step of each one in a line that updates
// in place, then their results and a summary, which uses the done and unchanged
// words. If the done word is empty, there is no summary. Without a terminal, it
// only prints the results and the summary.
func runWithProgress[T any](
	ctx context.Context,
	g *Gobin,
	parallelism int,
	items []T,
	getName func(T) string,
	doneWord, unchangedWord string,
	run func(item T, onProgress func(status string)) (result, error),
) error {
	var width int
	indexes := make([]int, len(items))
	for i, item := range items {
		indexes[i] = i
		width = max(width, len(getName(item)))
	}

	var done, unchanged, failed atomic.Int32
	var freed atomic.Int64
	var planned atomic.Bool
	progress := newProgress(ctx, g.stdOut, g.isTerminal)

	err := forEach(parallelism, indexes, func(i int) error {
		line := fmt.Sprintf("%-*s  ", width, getName(items[i]))
		defer progress.set(i, "")

		res, err := run(items[i], func(status string) { progress.set(i, line+status) })

		symbol := g.colorize("✓", "green")
		switch {
		case err != nil:
			failed.Add(1)
			return err
		case res.unchanged:
			unchanged.Add(1)
			symbol = g.colorize("-", "grey")
		default:
			done.Add(1)
			freed.Add(res.freed)

			if res.planned {
				planned.Store(true)
				symbol = g.colorize("-", "grey")
			}
		}

		if res.text != "" {
			progress.print(symbol + " " + line + res.text)
		}

		return nil
	})

	progress.stop()

	if ctx.Err() != nil || doneWord == "" {
		return err
	}

	summary := fmt.Sprintf("%d %s", done.Load(), doneWord)
	if n := unchanged.Load(); n > 0 {
		summary += fmt.Sprintf(", %d %s", n, unchangedWord)
	}
	if n := failed.Load(); n > 0 {
		summary += fmt.Sprintf(", %d failed", n)
	}
	if n := freed.Load(); n > 0 {
		freedWord := "freed"
		if planned.Load() {
			freedWord = "to free"
		}
		summary += fmt.Sprintf(", %s %s", formatSize(n), freedWord)
	}
	fmt.Fprintln(g.stdOut, summary)

	return err
}

// progress shows lines that update in place, below the printed ones. Without a
// terminal, it only prints.
type progress struct {
	mutex   sync.Mutex
	out     io.Writer
	program *tea.Program
	done    chan struct{}
}

// newProgress starts showing progress. It must be stopped to restore the
// terminal. The verbose output has the details already, and would mix with it.
func newProgress(ctx context.Context, out io.Writer, isTerminal bool) *progress {
	p := &progress{out: out, done: make(chan struct{})}

	if !isTerminal || slog.Default().Enabled(ctx, slog.LevelInfo) {
		return p
	}

	// The initial size is replaced by the one of the terminal, if it has any.
	const width, height = 80, 24

	p.program = tea.NewProgram(
		progressModel{spinner: spinner.New(spinner.WithSpinner(spinner.MiniDot)), lines: map[int]string{}},
		tea.WithOutput(out),
		tea.WithInput(nil),
		tea.WithWindowSize(width, height),
		tea.WithoutSignalHandler(),
	)

	go func() {
		defer close(p.done)
		if _, err := p.program.Run(); err != nil {
			slog.Default().ErrorContext(ctx, "error showing progress", "err", err)
		}
	}()

	return p
}

// set changes the line with the given position, or removes it if the text is empty.
func (p *progress) set(index int, text string) {
	if p.program != nil {
		p.program.Send(lineMsg{index: index, text: text})
	}
}

// print prints a line, above the ones that update.
func (p *progress) print(line string) {
	if p.program != nil {
		p.program.Println(line)
		return
	}

	p.mutex.Lock()
	defer p.mutex.Unlock()

	fmt.Fprintln(p.out, line)
}

// stop removes the lines that update and restores the terminal.
func (p *progress) stop() {
	if p.program != nil {
		p.program.Send(stopMsg{})
		<-p.done
	}
}

// lineMsg changes the line with the given position.
type lineMsg struct {
	index int
	text  string
}

// stopMsg removes all lines and stops.
type stopMsg struct{}

// progressModel holds the lines that update, by position.
type progressModel struct {
	spinner spinner.Model
	lines   map[int]string
}

// Init starts the spinner.
func (m progressModel) Init() tea.Cmd {
	return m.spinner.Tick
}

// Update handles a change in the lines or in the spinner.
func (m progressModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case lineMsg:
		if msg.text == "" {
			delete(m.lines, msg.index)
		} else {
			m.lines[msg.index] = msg.text
		}
	case stopMsg:
		clear(m.lines)
		return m, tea.Quit
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}

	return m, nil
}

// View shows the lines, sorted by position.
func (m progressModel) View() tea.View {
	var view strings.Builder
	for _, index := range slices.Sorted(maps.Keys(m.lines)) {
		fmt.Fprintf(&view, "%s %s\n", m.spinner.View(), m.lines[index])
	}

	return tea.NewView(view.String())
}
