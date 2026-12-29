package tui

import "github.com/charmbracelet/bubbles/key"

// GlobalKeys are always active.
type GlobalKeys struct {
	Quit           key.Binding
	Help           key.Binding
	Tab            key.Binding
	GlobalSettings key.Binding
	Export         key.Binding
	FleetInsights  key.Binding
	Integrations   key.Binding
	Branches       key.Binding
	TextSelect     key.Binding
}

var globalKeys = GlobalKeys{
	Quit: key.NewBinding(
		key.WithKeys("ctrl+q"),
		key.WithHelp("Ctrl+q", "quit"),
	),
	Help: key.NewBinding(
		key.WithKeys("ctrl+h"),
		key.WithHelp("Ctrl+h", "help"),
	),
	Tab: key.NewBinding(
		key.WithKeys("tab"),
		key.WithHelp("Tab", "switch panel"),
	),
	GlobalSettings: key.NewBinding(
		key.WithKeys("ctrl+g"),
		key.WithHelp("Ctrl+g", "global settings"),
	),
	Export: key.NewBinding(
		key.WithKeys("ctrl+e"),
		key.WithHelp("Ctrl+e", "export report"),
	),
	FleetInsights: key.NewBinding(
		key.WithKeys("ctrl+f"),
		key.WithHelp("Ctrl+f", "fleet insights"),
	),
	Integrations: key.NewBinding(
		key.WithKeys("ctrl+i"),
		key.WithHelp("Ctrl+i", "integrations"),
	),
	Branches: key.NewBinding(
		key.WithKeys("ctrl+b"),
		key.WithHelp("Ctrl+b", "branches"),
	),
	TextSelect: key.NewBinding(
		key.WithKeys("ctrl+t"),
		key.WithHelp("Ctrl+t", "text-select mode"),
	),
}

// TaskListKeys are active when task list is focused.
type TaskListKeys struct {
	Up          key.Binding
	Down        key.Binding
	MoveUp      key.Binding // v7 — Shift+↑ reorder focused task up
	MoveDown    key.Binding // v7 — Shift+↓ reorder focused task down
	Add         key.Binding
	QuickAdd    key.Binding // v10 Torch — batch task creation from a bullet list
	Edit        key.Binding
	Start       key.Binding
	Stop        key.Binding
	Wildfire    key.Binding
	StartAll    key.Binding
	Ready       key.Binding
	Draft       key.Binding
	Done        key.Binding
	Delete      key.Binding
	Enter       key.Binding
	Insights    key.Binding // v6.0 Ember per-project insights overlay
	TrashToggle key.Binding // v6 — flip Tasks tab between active and trash
	Inbox       key.Binding // v12 what waits for the user
	Restore     key.Binding // v6 — restore (`u`) in trash mode
}

var taskListKeys = TaskListKeys{
	Up: key.NewBinding(
		key.WithKeys("up", "k"),
		key.WithHelp("j/k", "navigate"),
	),
	Down: key.NewBinding(
		key.WithKeys("down", "j"),
		key.WithHelp("j/k", "navigate"),
	),
	// Shift+arrow lands here on left-panel focus only — the terminal handler
	// only sees the same chord when the right panel is focused, so there's
	// no cross-handler collision. Letter chords (K/J) are intentionally not
	// added: capitals would also fire while a vim user repeated j/k, and
	// the explicit modifier keeps the gesture unambiguous.
	MoveUp: key.NewBinding(
		key.WithKeys("shift+up"),
		key.WithHelp("Shift+↑", "move task up"),
	),
	MoveDown: key.NewBinding(
		key.WithKeys("shift+down"),
		key.WithHelp("Shift+↓", "move task down"),
	),
	Add: key.NewBinding(
		key.WithKeys("a"),
		key.WithHelp("a", "add task"),
	),
	QuickAdd: key.NewBinding(
		key.WithKeys("A"),
		key.WithHelp("A", "quick add (batch)"),
	),
	Edit: key.NewBinding(
		key.WithKeys("e"),
		key.WithHelp("e", "edit task"),
	),
	Start: key.NewBinding(
		key.WithKeys("s"),
		key.WithHelp("s", "start agent"),
	),
	Stop: key.NewBinding(
		key.WithKeys("S"),
		key.WithHelp("S", "stop agent"),
	),
	Wildfire: key.NewBinding(
		key.WithKeys("w"),
		key.WithHelp("w", "wildfire"),
	),
	StartAll: key.NewBinding(
		key.WithKeys("!"),
		key.WithHelp("!", "start all"),
	),
	Ready: key.NewBinding(
		key.WithKeys("r"),
		key.WithHelp("r", "set ready"),
	),
	Draft: key.NewBinding(
		key.WithKeys("t"),
		key.WithHelp("t", "set draft"),
	),
	Done: key.NewBinding(
		key.WithKeys("d"),
		key.WithHelp("d", "set done"),
	),
	Inbox: key.NewBinding(
		key.WithKeys("v"),
		key.WithHelp("v", "inbox"),
	),
	Delete: key.NewBinding(
		key.WithKeys("x"),
		key.WithHelp("x", "delete"),
	),
	Enter: key.NewBinding(
		key.WithKeys("enter"),
		key.WithHelp("Enter", "edit"),
	),
	Insights: key.NewBinding(
		key.WithKeys("i"),
		key.WithHelp("i", "project insights"),
	),
	TrashToggle: key.NewBinding(
		key.WithKeys("D"),
		key.WithHelp("D", "toggle trash view"),
	),
	Restore: key.NewBinding(
		key.WithKeys("u"),
		key.WithHelp("u", "restore"),
	),
}

// SessionKeys are the v11 additions to the Tasks tab (sessions, finish
// menu, issue import) plus the global quick switch. They are only live
// against a daemon with api_level >= 11; on an older daemon the keys fall
// through to whatever they did before (nothing).
type SessionKeys struct {
	New    key.Binding // new hand-started session
	Import key.Binding // GitHub issue import overlay
	Finish key.Binding // finish menu for the selected session / task
	Next   key.Binding // Tasks tab: next running session
	Prev   key.Binding // Tasks tab: previous running session
	Detach key.Binding // Tasks tab: back to the primary agent
	// Global variants of Next / Prev — they also work while the terminal
	// has focus, where plain keys belong to the agent. Ctrl+n / Ctrl+p were
	// never forwarded to the agent, so nothing is taken away from it.
	GlobalNext key.Binding
	GlobalPrev key.Binding
}

var sessionKeys = SessionKeys{
	New: key.NewBinding(
		key.WithKeys("n"),
		key.WithHelp("n", "new session"),
	),
	Import: key.NewBinding(
		key.WithKeys("g"),
		key.WithHelp("g", "import GitHub issues"),
	),
	Finish: key.NewBinding(
		key.WithKeys("f"),
		key.WithHelp("f", "finish"),
	),
	Next: key.NewBinding(
		key.WithKeys("]"),
		key.WithHelp("]", "next session"),
	),
	Prev: key.NewBinding(
		key.WithKeys("["),
		key.WithHelp("[", "previous session"),
	),
	Detach: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("Esc", "back to primary agent"),
	),
	GlobalNext: key.NewBinding(
		key.WithKeys("ctrl+n"),
		key.WithHelp("Ctrl+n", "next session"),
	),
	GlobalPrev: key.NewBinding(
		key.WithKeys("ctrl+p"),
		key.WithHelp("Ctrl+p", "previous session"),
	),
}

// TabSwitchKeys switch left panel tabs.
type TabSwitchKeys struct {
	Tab1  key.Binding
	Tab2  key.Binding
	Tab3  key.Binding
	Left  key.Binding
	Right key.Binding
	Tab4  key.Binding
}

var tabSwitchKeys = TabSwitchKeys{
	Tab1: key.NewBinding(
		key.WithKeys("1"),
		key.WithHelp("1", "Sessions"),
	),
	Tab2: key.NewBinding(
		key.WithKeys("2"),
		key.WithHelp("2", "Tasks"),
	),
	Tab3: key.NewBinding(
		key.WithKeys("3"),
		key.WithHelp("3", "Definition"),
	),
	Tab4: key.NewBinding(
		key.WithKeys("4"),
		key.WithHelp("4", "Settings"),
	),
	Left: key.NewBinding(
		key.WithKeys("left", "h"),
	),
	Right: key.NewBinding(
		key.WithKeys("right", "l"),
	),
}

// SettingsKeys are active when settings form is focused.
type SettingsKeys struct {
	Up     key.Binding
	Down   key.Binding
	Toggle key.Binding
	Enter  key.Binding
}

var settingsKeys = SettingsKeys{
	Up: key.NewBinding(
		key.WithKeys("up", "k"),
		key.WithHelp("j/k", "navigate"),
	),
	Down: key.NewBinding(
		key.WithKeys("down", "j"),
		key.WithHelp("j/k", "navigate"),
	),
	Toggle: key.NewBinding(
		key.WithKeys(" "),
		key.WithHelp("Space", "toggle"),
	),
	Enter: key.NewBinding(
		key.WithKeys("enter"),
		key.WithHelp("Enter", "edit"),
	),
}

// DefinitionKeys are active when definition tab is focused.
type DefinitionKeys struct {
	Edit     key.Binding
	Retrofit key.Binding
	Up       key.Binding
	Down     key.Binding
}

var definitionKeys = DefinitionKeys{
	Edit: key.NewBinding(
		key.WithKeys("e", "enter"),
		key.WithHelp("e", "edit in $EDITOR"),
	),
	Retrofit: key.NewBinding(
		key.WithKeys("r"),
		key.WithHelp("r", "retrofit from completed tasks"),
	),
	Up: key.NewBinding(
		key.WithKeys("up", "k"),
	),
	Down: key.NewBinding(
		key.WithKeys("down", "j"),
	),
}

// OverlayKeys are active when an overlay is shown.
type OverlayKeys struct {
	Save   key.Binding
	Cancel key.Binding
	Tab    key.Binding
}

var overlayKeys = OverlayKeys{
	Save: key.NewBinding(
		key.WithKeys("ctrl+s"),
		key.WithHelp("Ctrl+s", "save"),
	),
	Cancel: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("Esc", "cancel"),
	),
	Tab: key.NewBinding(
		key.WithKeys("tab"),
		key.WithHelp("Tab", "next field"),
	),
}

// ConfirmKeys for inline confirmation prompts.
type ConfirmKeys struct {
	Yes    key.Binding
	No     key.Binding
	Cancel key.Binding
}

var confirmKeys = ConfirmKeys{
	Yes: key.NewBinding(
		key.WithKeys("y"),
		key.WithHelp("y", "confirm"),
	),
	No: key.NewBinding(
		key.WithKeys("n"),
		key.WithHelp("n", "cancel"),
	),
	Cancel: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("Esc", "cancel"),
	),
}

// LogKeys are active when the Logs tab is focused.
type LogKeys struct {
	Up        key.Binding
	Down      key.Binding
	Enter     key.Binding
	Back      key.Binding
	PageUp    key.Binding
	PageDown  key.Binding
	DeleteLog key.Binding
}

var logKeys = LogKeys{
	Up: key.NewBinding(
		key.WithKeys("up", "k"),
		key.WithHelp("j/k", "navigate"),
	),
	Down: key.NewBinding(
		key.WithKeys("down", "j"),
		key.WithHelp("j/k", "navigate"),
	),
	Enter: key.NewBinding(
		key.WithKeys("enter"),
		key.WithHelp("Enter", "view log"),
	),
	Back: key.NewBinding(
		key.WithKeys("esc"),
		key.WithHelp("Esc", "back to list"),
	),
	PageUp: key.NewBinding(
		key.WithKeys("pgup"),
		key.WithHelp("PgUp", "scroll up"),
	),
	PageDown: key.NewBinding(
		key.WithKeys("pgdown"),
		key.WithHelp("PgDn", "scroll down"),
	),
	DeleteLog: key.NewBinding(
		key.WithKeys("d"),
		key.WithHelp("d", "delete log"),
	),
}

// TerminalKeys for special actions while terminal is focused.
type TerminalKeys struct {
	Resume key.Binding
}

var terminalKeys = TerminalKeys{
	Resume: key.NewBinding(
		key.WithKeys("R"),
		key.WithHelp("R", "resume agent"),
	),
}
