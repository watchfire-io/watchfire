package backend

import "time"

// StateKind is what an agent said about itself.
type StateKind int

// The kinds of StateEvent.
const (
	StateNone     StateKind = iota
	StateStarted            // the agent is up; Transcript says where it writes
	StateWorking            // it has begun a turn
	StateQuestion           // it asks the user something and waits
	StateAnswered           // the question was answered; the turn goes on
	StateIdle               // the turn ended: it waits for the next message
	StateLimited            // the turn ended on a usage limit
	StateAuth               // the turn ended because the login does not work
	StateLoggedIn           // a new login went through
)

// StateEvent is one thing an agent reported in structured form.
type StateEvent struct {
	Kind StateKind
	// At is when it happened; zero when the report carries no time.
	At time.Time
	// Message is the error (StateLimited, StateAuth, a failed StateIdle) or
	// the question.
	Message string
	Options []string
	Details []string
	// Transcript is the file the agent keeps this conversation in.
	Transcript string
	// Background means work goes on although the turn ended.
	Background bool
}

// StateReporter is implemented by backends whose agent tells what it is
// doing in structured form, so its state does not have to be guessed from
// the terminal. What the reports do not cover is still read off the screen.
type StateReporter interface {
	// StateFile is the file to follow for a session, or "" while there is
	// none yet. eventsFile is the one passed to BuildCommand.
	StateFile(eventsFile, workDir, sessionName string, started time.Time) string

	// ParseState reads one line of that file.
	ParseState(line []byte) StateEvent
}

// ResumeInstaller is implemented by backends that keep a session's own files
// in its session home: the stored transcript has to be put there before the
// agent can continue it.
type ResumeInstaller interface {
	InstallResume(sessionName, sessionID, storedTranscript string) error
}
