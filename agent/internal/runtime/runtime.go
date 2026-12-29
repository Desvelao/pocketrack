// Package runtime starts and stops servers. Containers are processes too: udocker needs no service of its own.
package runtime

// Handle identifies a process, also after the agent was restarted. StartTime guards against reused process ids.
type Handle struct {
	PID       int    `json:"pid"`
	StartTime uint64 `json:"startTime"`
}

// Spec is everything needed to run one script or one program.
type Spec struct {
	Script  string
	Args    []string // the program and its arguments, instead of Script
	Dir     string
	LogPath string
	Env     []string
}

// Status of a started process.
type Status struct {
	Running  bool // the main process is alive
	Leftover bool // the main process ended, but some of its children did not
	ExitCode *int // nil while running, or if the process belonged to an earlier agent
}

// Runtime never blocks: the supervisor polls Status.
type Runtime interface {
	Start(Spec) (Handle, error)
	// Signal asks the process and its children to end, or forces them to.
	Signal(h Handle, force bool) error
	Status(Handle) Status
}
