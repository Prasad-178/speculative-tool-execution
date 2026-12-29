package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type config struct {
	workers, delay, gap int
	verbose             bool
}

type session struct {
	steps          trace
	index, now     int
	w              workspace
	last, lastTest Call
	pending        *job
	observations   []string
}

type report struct {
	launched, hits, projected, wasted, work, queue, wait int
	times                                                []int
	answers                                              [][]string
}

// A worker stays occupied until its completion timestamp. Only confirmed
// requests may reserve future capacity. Gap applies to starts of every job.
type pool struct {
	free []int
	next int
}

func (p *pool) start(now int, c Call, cfg config, guess, reserve bool) int {
	earliest := slices.Min(p.free)
	start := max(now, earliest, p.next)
	if guess {
		if start != now {
			return -1
		}
		if reserve {
			idle := 0
			for _, t := range p.free {
				if t <= now {
					idle++
				}
			}
			if idle < 2 || cfg.gap > 0 {
				return -1
			}
		}
	}
	p.free[slices.Index(p.free, earliest)] = start + c.duration()
	p.next = start + cfg.gap
	return start
}

// Virtual time lets every policy see identical decisions and durations.
// A turn has two events. Dispatch wins ties with predictions.
type event struct {
	at, id int
	guess  bool
}

func earlier(a, b event) int {
	if a.at != b.at {
		return cmp.Compare(a.at, b.at)
	}
	if a.guess != b.guess {
		if a.guess {
			return 1
		}
		return -1
	}
	return cmp.Compare(a.id, b.id)
}

func replay(traces []trace, model patterns, policy string, cfg config) report {
	sessions := make([]session, len(traces))
	workers := pool{free: make([]int, cfg.workers)}
	var r report
	var events []event
	schedule := func(id int) {
		s := &sessions[id]
		if s.index == len(s.steps) {
			return
		}
		issue := s.now + s.steps[s.index].think
		events = append(events, event{issue, id, false})
		if policy != "serial" && s.now+cfg.delay < issue {
			events = append(events, event{s.now + cfg.delay, id, true})
		}
	}
	for id, t := range traces {
		sessions[id] = session{steps: t, w: initial()}
		schedule(id)
	}
	log := func(e event, format string, args ...any) {
		if cfg.verbose {
			fmt.Printf("%6dms  agent %d  %s\n", e.at, e.id, fmt.Sprintf(format, args...))
		}
	}
	for len(events) > 0 {
		e := slices.MinFunc(events, earlier)
		i := slices.Index(events, e)
		events = append(events[:i], events[i+1:]...)
		s := &sessions[e.id]
		if e.guess {
			c, confidence := model.predict(s.last, s.lastTest)
			// The oracle is an intentionally privileged reference. Real predictors
			// receive only completed calls, never the current decision or duration.
			if policy == "oracle" {
				c = s.steps[s.index].call
			}
			if c.Tool != "read" && c.Tool != "test" {
				continue
			}
			if policy == "budget" && confidence < 0.6 {
				continue
			}
			if policy == "wide" && c.Tool == "read" {
				c = read(c.Line, min(3, 8-c.Line))
			}
			start := workers.start(e.at, c, cfg, true, policy == "budget")
			if start < 0 {
				log(e, "skip %v (capacity)", c)
				continue
			}
			s.pending = speculate(s.w, c, start)
			r.launched++
			r.work += c.duration()
			log(e, "start %v at v%d, due %dms", c, s.w.version, s.pending.end)
			continue
		}
		c := s.steps[s.index].call
		j := s.pending
		out, ok := j.adopt(c, s.w.version)
		if ok {
			r.hits++
			if j.call != c {
				r.projected++
			}
			s.now = max(e.at, j.end)
			log(e, "adopt %v for %v, wait %dms", j.call, c, s.now-e.at)
		} else {
			if j != nil {
				// Non-preemptible worker. Even an abandoned job consumes its full slot.
				r.wasted += j.end - j.start
				log(e, "discard %v", j.call)
			}
			start := workers.start(e.at, c, cfg, false, false)
			r.queue += start - e.at
			r.work += c.duration()
			s.now = start + c.duration()
			out = strings.Join(s.w.execute(c), "\n")
			log(e, "request %v, queue %dms, due %dms", c, start-e.at, s.now)
		}
		r.wait += s.now - e.at
		s.observations = append(s.observations, out)
		s.last = c
		if c.Tool == "test" {
			s.lastTest = c
		}
		s.pending = nil
		s.index++
		schedule(e.id)
	}
	for _, s := range sessions {
		r.times = append(r.times, s.now)
		r.answers = append(r.answers, s.observations)
	}
	return r
}
