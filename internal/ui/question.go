package ui

import (
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/uesteibar/aeat-cli/internal/setup"
)

// Keys, as tea.KeyPressMsg.String names them.
const (
	keyUp        = "up"
	keyDown      = "down"
	keyLeft      = "left"
	keyRight     = "right"
	keyTab       = "tab"
	keyEnter     = "enter"
	keySpace     = "space"
	keyBackspace = "backspace"
	keyCtrlC     = "ctrl+c"
	keyCtrlU     = "ctrl+u"
	keyJ         = "j"
	keyK         = "k"
	keyH         = "h"
	keyL         = "l"
	keyY         = "y"
	keyS         = "s" // sí
	keyN         = "n"
	keyA         = "a"
)

// echoed are the questions whose answer the engine shows as a line of its
// own ("✓ Idioma  Español"): the question leaves nothing once answered.
var echoed = map[setup.QuestionID]bool{
	setup.QuestionLanguage:     true,
	setup.QuestionApproval:     true,
	setup.QuestionLocation:     true,
	setup.QuestionCallers:      true,
	setup.QuestionComparecer:   true,
	setup.QuestionCertificates: true,
}

type state int

const (
	open state = iota
	answered
	stopped // Ctrl-C
)

// question is one question on the screen, from open to answered.
type question struct {
	q      setup.Question
	r      renderer
	cursor int
	marked []bool
	yes    bool
	text   []rune
	state  state
	spaced bool // the screen already ends with a blank line
}

func newQuestion(q setup.Question, r renderer) *question {
	m := &question{q: q, r: r, marked: make([]bool, len(q.Options)), yes: q.DefaultYes}
	for i, o := range q.Options {
		if o.Value == q.Default {
			m.cursor = i
		}
		m.marked[i] = o.Marked
	}
	return m
}

func (m *question) Init() tea.Cmd { return nil }

func (m *question) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.r.width = msg.Width
	case tea.KeyPressMsg:
		if msg.String() == keyCtrlC {
			m.state = stopped
			return m, tea.Quit
		}
		if m.key(msg) {
			m.state = answered
			return m, tea.Quit
		}
	case tea.PasteMsg:
		if m.q.Kind == setup.AskText {
			m.text = append(m.text, pasted(msg.Content)...)
		}
	}
	return m, nil
}

// pasted is the text of a paste, without line ends or other control
// characters: a paste never answers the question.
func pasted(s string) []rune {
	return []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

// key handles one key and reports whether it answers the question.
func (m *question) key(k tea.KeyPressMsg) bool {
	switch m.q.Kind {
	case setup.AskConfirm:
		return m.confirmKey(k.String())
	case setup.AskText:
		return m.textKey(k)
	case setup.AskMulti:
		return m.multiKey(k.String())
	}
	return m.choiceKey(k.String())
}

func (m *question) move(key string) {
	switch key {
	case keyUp, keyK:
		m.cursor = max(m.cursor-1, 0)
	case keyDown, keyJ:
		m.cursor = min(m.cursor+1, len(m.q.Options)-1)
	}
}

func (m *question) choiceKey(key string) bool {
	if n, err := strconv.Atoi(key); err == nil && m.numbered() && n >= 1 && n <= len(m.q.Options) {
		m.cursor = n - 1
		return true
	}
	m.move(key)
	return key == keyEnter && len(m.q.Options) > 0
}

func (m *question) multiKey(key string) bool {
	m.move(key)
	switch key {
	case keySpace:
		m.toggle(m.cursor)
	case keyA:
		m.markAll()
	case keyEnter:
		// With nothing marked, Enter chooses what the cursor stands on.
		if len(m.answer().Values) == 0 {
			m.toggle(m.cursor)
		}
		return len(m.answer().Values) > 0
	}
	return false
}

// toggle marks or unmarks option i. The "all" option and the users
// exclude each other.
func (m *question) toggle(i int) {
	if i >= len(m.marked) {
		return
	}
	m.marked[i] = !m.marked[i]
	if !m.marked[i] {
		return
	}
	for j, o := range m.q.Options {
		if j != i && o.All != m.q.Options[i].All {
			m.marked[j] = false
		}
	}
}

// markAll marks the "all" option, or every option when there is none.
func (m *question) markAll() {
	for i, o := range m.q.Options {
		if o.All {
			if !m.marked[i] {
				m.toggle(i)
			}
			return
		}
	}
	for i := range m.marked {
		m.marked[i] = true
	}
}

func (m *question) confirmKey(key string) bool {
	switch key {
	case keyLeft, keyH: // No is on the left
		m.yes = false
	case keyRight, keyL:
		m.yes = true
	case keyTab:
		m.yes = !m.yes
	case keyY, keyS:
		m.yes = true
		return true
	case keyN:
		m.yes = false
		return true
	case keyEnter:
		return true
	}
	return false
}

func (m *question) textKey(k tea.KeyPressMsg) bool {
	switch k.String() {
	case keyEnter:
		return true
	case keyBackspace:
		if n := len(m.text); n > 0 {
			m.text = m.text[:n-1]
		}
	case keyCtrlU:
		m.text = m.text[:0]
	default:
		if k.Text != "" && k.Mod&^tea.ModShift == 0 {
			m.text = append(m.text, []rune(k.Text)...)
		}
	}
	return false
}

// answer is the answer the question holds now.
func (m *question) answer() setup.Answer {
	switch m.q.Kind {
	case setup.AskConfirm:
		return setup.Answer{Yes: m.yes}
	case setup.AskText:
		return setup.Answer{Text: strings.TrimSpace(string(m.text))}
	case setup.AskMulti:
		var values []string
		for i, o := range m.q.Options {
			if m.marked[i] {
				values = append(values, o.Value)
			}
		}
		return setup.Answer{Values: values}
	}
	if len(m.q.Options) == 0 {
		return setup.Answer{}
	}
	return setup.Answer{Values: []string{m.q.Options[m.cursor].Value}}
}

func (m *question) numbered() bool {
	return m.q.Kind == setup.AskChoice && (m.q.Prompt || len(m.q.Options) >= minNumbered)
}

// View is empty once the question ends: the UI prints what stays, since
// Charm erases the last line of a final view.
func (m *question) View() tea.View {
	if m.state != open {
		return tea.NewView("")
	}
	return tea.NewView(strings.Join(m.lines(), "\n"))
}

// lines are the question as the screen shows it now, or what stays of it
// once it ends.
func (m *question) lines() []string {
	switch {
	case m.state == stopped:
		return nil
	case m.state == answered && echoed[m.q.ID]:
		return nil
	case m.state == answered:
		return []string{m.r.mark(setup.MarkOK) + strings.TrimSuffix(m.q.Text, ":") + gap + m.labels()}
	case m.q.Kind == setup.AskConfirm:
		// A yes/no closes the warning shown right before it (design,
		// section 4), so it stands under that warning's text.
		return []string{indent + m.q.Text + gap + m.buttons()}
	case m.q.Kind == setup.AskText:
		return append(m.top(), m.title()+" "+string(m.text)+textCursor)
	}
	out := append(m.top(), m.header()...)
	if m.q.Kind == setup.AskChoice {
		out = append(out, m.r.block(indent, m.q.Lines, m.r.p.dim)...)
	}
	out = append(out, m.options()...)
	if m.q.Prompt {
		out = append(out, indent+"["+strconv.Itoa(m.cursor+1)+"]:")
	}
	if m.q.Kind == setup.AskMulti && len(m.q.Lines) > 0 {
		out = append(out, m.r.block(indent, m.q.Lines, m.r.p.dim)...)
	}
	return out
}

// top is the blank line that sets an open question apart from what is
// above it, unless the screen already ends with one.
func (m *question) top() []string {
	if m.spaced {
		return nil
	}
	return []string{""}
}

// title is the question in bold after its step ("1/5  ¿Dónde…?"), or
// after the prompt mark when it stands alone.
func (m *question) title() string {
	return title(m.r, m.q.Step, m.q.Text)
}

func title(r renderer, step, text string) string {
	if step == "" {
		return questionMark + " " + r.p.bold.Render(text)
	}
	return r.p.bold.Render(step + stepGap + text)
}

// header is the question, with its keys dim at the right edge of the
// text; one space after the question when they do not fit there, and on
// the next line when not even that fits. A question longer than the text
// wraps, and its keys go under it.
func (m *question) header() []string {
	title := m.title()
	if lipgloss.Width(title) > m.r.text() {
		return m.wrappedHeader()
	}
	if m.q.Hint == "" {
		return []string{title}
	}
	hint := m.r.p.dim.Render(m.q.Hint)
	room := m.r.text() - lipgloss.Width(title) - lipgloss.Width(hint)
	switch {
	case room >= len(gap):
		return []string{title + strings.Repeat(" ", room) + hint}
	case room >= 1:
		return []string{title + " " + hint}
	}
	return []string{title, indent + hint}
}

func (m *question) wrappedHeader() []string {
	text := m.q.Text
	if m.q.Step != "" {
		text = m.q.Step + stepGap + text
	}
	out := wrap(m.r.text(), "", indent, span{text: text, style: m.r.p.bold})
	if m.q.Hint != "" {
		out = append(out, indent+m.r.p.dim.Render(m.q.Hint))
	}
	return out
}

// options are the rows of the options. Notes line up in a column after
// the longest label; when that column does not fit, each note ends at the
// right edge of the text. A note that does not fit its row at all wraps
// on the rows under it.
func (m *question) options() []string {
	column, right := 0, false // the notes of the options that are not "all" line up
	for _, o := range m.q.Options {
		if !o.All {
			column = max(column, lipgloss.Width(o.Label))
		}
	}
	for _, o := range m.q.Options {
		if !o.All && o.Note != "" && m.lead(0)+column+len(gap)+lipgloss.Width(o.Note) > m.r.text() {
			right = true
		}
	}
	var out []string
	for i, o := range m.q.Options {
		lead := indent + "  "
		if i == m.cursor && m.state == open && !m.q.Prompt {
			lead = indent + m.r.p.bold.Render(cursorMark) + " "
		}
		switch {
		case m.q.Kind == setup.AskMulti && m.marked[i]:
			lead += m.r.p.bold.Render(markedMark) + " "
		case m.q.Kind == setup.AskMulti:
			lead += unmarkedMark + " "
		case m.numbered():
			lead += strconv.Itoa(i+1) + numberGap
		}
		row := lead + o.Label
		width := column
		switch {
		case right && !o.All:
			width = max(m.r.text()-m.lead(i)-lipgloss.Width(o.Note)-len(gap), lipgloss.Width(o.Label))
		case o.All:
			width = lipgloss.Width(o.Label)
		}
		pad := strings.Repeat(" ", max(width-lipgloss.Width(o.Label), 0))
		below := o.Note != "" && m.lead(i)+lipgloss.Width(o.Label)+len(gap)+lipgloss.Width(o.Note) > m.r.text()
		if o.Note != "" && !below {
			row += pad + gap + m.r.p.dim.Render(o.Note)
		}
		if o.Warning != "" {
			row += gap + m.warning(o.Warning)
		}
		out = append(out, row)
		if below {
			under := strings.Repeat(" ", m.lead(i)+len(gap))
			out = append(out, wrap(m.r.text(), under, under, m.r.prose(o.Note, m.r.p.dim)...)...)
		}
	}
	return out
}

// lead is the width of what comes before the label of option i: the
// indent, the cursor, and the mark or the number.
func (m *question) lead(i int) int {
	w := len(indent) + 2
	switch {
	case m.q.Kind == setup.AskMulti:
		w += 2
	case m.numbered():
		w += len(strconv.Itoa(i+1)) + len(numberGap)
	}
	return w
}

// warning is the warning of an option: the mark and the text, its reason
// dim ("! puede hacerse root (grupo docker)").
func (m *question) warning(w string) string {
	text, reason := w, ""
	if i := strings.Index(w, reasonStart); i >= 0 {
		text, reason = w[:i], w[i:]
	}
	return markWarning + " " + text + m.r.p.dim.Render(reason)
}

// buttons are the two answers of a confirmation, side by side: No first,
// the chosen one after the cursor mark.
func (m *question) buttons() string {
	// The labels keep their columns: the cursor takes the two columns
	// before the chosen one ("▸ No   Sí", "  No ▸ Sí").
	button := func(label string, on bool) string {
		if on {
			return m.r.p.bold.Render(cursorMark + " " + label)
		}
		return "  " + label
	}
	return button(m.q.No, !m.yes) + " " + button(m.q.Yes, m.yes)
}

// labels are the labels of the answer.
func (m *question) labels() string {
	switch m.q.Kind {
	case setup.AskConfirm:
		if m.yes {
			return m.q.Yes
		}
		return m.q.No
	case setup.AskText:
		return m.answer().Text
	}
	var out []string
	for _, v := range m.answer().Values {
		for _, o := range m.q.Options {
			if o.Value == v {
				out = append(out, o.Label)
			}
		}
	}
	return strings.Join(out, ", ")
}
