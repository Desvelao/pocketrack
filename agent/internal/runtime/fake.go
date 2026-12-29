package runtime

// Fake is a runtime for tests: processes only change when a test says so.
type Fake struct {
	Started  []Spec
	Statuses map[int]Status
	Signals  []bool // force or not
	Err      error
}

// NewFake returns a fake without processes.
func NewFake() *Fake { return &Fake{Statuses: map[int]Status{}} }

func (f *Fake) Start(s Spec) (Handle, error) {
	if f.Err != nil {
		return Handle{}, f.Err
	}
	f.Started = append(f.Started, s)
	pid := 100 + len(f.Started)
	f.Statuses[pid] = Status{Running: true}
	return Handle{PID: pid, StartTime: 1}, nil
}

func (f *Fake) Signal(h Handle, force bool) error {
	f.Signals = append(f.Signals, force)
	if force {
		f.Exit(h.PID, -1)
	}
	return nil
}

func (f *Fake) Status(h Handle) Status { return f.Statuses[h.PID] }

// Exit ends a process.
func (f *Fake) Exit(pid, code int) { f.Statuses[pid] = Status{ExitCode: &code} }

// Last is the id of the newest process.
func (f *Fake) Last() int { return 100 + len(f.Started) }
