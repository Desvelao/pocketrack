package supervisor

import (
	"time"

	"agent/internal/runtime"
)

const (
	meterEvery = 3 * time.Second
	meterFor   = 10 * time.Second // after somebody looked: measuring all the time would cost battery
)

type load struct {
	percent float64
	memory  int64
}

type meter struct {
	asked time.Time
	at    time.Time
	last  map[int]runtime.Usage
	of    map[int]load
}

// measure finds out what every server needs, while somebody looks.
func (s *Supervisor) measure(now time.Time) {
	m := &s.meter
	if s.cfg.Meter == nil || now.Sub(m.at) < meterEvery {
		return
	}
	if now.Sub(m.asked) > meterFor {
		m.last, m.of = nil, nil
		return
	}
	usage, seconds := s.cfg.Meter(), now.Sub(m.at).Seconds()
	m.of = map[int]load{}
	for pid, u := range usage {
		l := load{memory: u.Memory}
		// Processes that ended take their time with them, so the sum can also get smaller.
		if before, ok := m.last[pid]; ok && u.Ticks > before.Ticks {
			l.percent = float64(u.Ticks-before.Ticks) / seconds // 100 ticks are one second
		}
		m.of[pid] = l
	}
	m.last, m.at = usage, now
}
