package roleproc

import (
	"sync"

	"github.com/iamnikolie/zmina/internal/tmux"
)

// LazyTmux finds tmux the first time a command needs it.
type LazyTmux struct {
	Socket string
	Drop   []string
	// Owner is the crew's tag on the panes it starts (tmux.OwnerTag).
	Owner string

	mu sync.Mutex
	c  *tmux.Client
}

// Client is the tmux Client, made the first time it is found. A tmux that is not found is looked for again at the
// next call: a process that lives long (the courier) must not keep the failure of its first look.
func (l *LazyTmux) Client() (*tmux.Client, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.c != nil {
		return l.c, nil
	}

	c, err := tmux.New(l.Socket)
	if err != nil {
		return nil, err
	}

	c.Drop, c.Owner = l.Drop, l.Owner
	l.c = c

	return l.c, nil
}

func (l *LazyTmux) Probe(name string) (tmux.Pane, error) {
	c, err := l.Client()
	if err != nil {
		return tmux.Pane{}, err
	}

	return c.Probe(name)
}

// Sessions lists the sessions of the crew's tmux server (shift's optional sessionLister): the ticker's look for sessions no role names.
func (l *LazyTmux) Sessions() ([]tmux.SessionInfo, error) {
	c, err := l.Client()
	if err != nil {
		return nil, err
	}

	return c.Sessions()
}

func (l *LazyTmux) Start(name, dir string, env, argv []string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Start(name, dir, env, argv)
}

func (l *LazyTmux) Kill(name string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Kill(name)
}

func (l *LazyTmux) Type(name, text string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Type(name, text)
}

func (l *LazyTmux) TypeLines(name, text string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.TypeLines(name, text)
}

func (l *LazyTmux) Keys(name string, keys ...string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Keys(name, keys...)
}

func (l *LazyTmux) Capture(name string, lines int) (string, error) {
	c, err := l.Client()
	if err != nil {
		return "", err
	}

	return c.Capture(name, lines)
}

func (l *LazyTmux) Attached(name string) (bool, error) {
	c, err := l.Client()
	if err != nil {
		return false, err
	}

	return c.Attached(name)
}

func (l *LazyTmux) Prompt(name string) (string, bool, error) {
	c, err := l.Client()
	if err != nil {
		return "", false, err
	}

	return c.Prompt(name)
}

func (l *LazyTmux) Input(name string) (string, string, bool, error) {
	c, err := l.Client()
	if err != nil {
		return "", "", false, err
	}

	return c.Input(name)
}

func (l *LazyTmux) KeepScreens(name string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.KeepScreens(name)
}

// InputPane reads a pane's input line by its id (shift's paneInput: the beat's look gave the id).
func (l *LazyTmux) InputPane(id string) (string, string, bool, error) {
	c, err := l.Client()
	if err != nil {
		return "", "", false, err
	}

	return c.InputPane(id)
}

// Look is one look at every session of the crew's server (tmux.Client.Look).
func (l *LazyTmux) Look() (*tmux.Look, error) {
	c, err := l.Client()
	if err != nil {
		return nil, err
	}

	return c.Look()
}
