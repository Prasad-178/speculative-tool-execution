package main

import (
	"reflect"
	"testing"
)

func TestValidation(t *testing.T) {
	w := initial()
	if speculate(w, edit(1), 0) != nil {
		t.Fatal("speculated a write")
	}
	j := speculate(w, read(1, 3), 0)
	if out, ok := j.adopt(read(3, 1), 0); !ok || out != "end" {
		t.Fatal("contained read", out, ok)
	}
	for _, c := range []Call{read(0, 1), read(3, 2), check(1)} {
		if _, ok := j.adopt(c, w.version); ok {
			t.Fatal("accepted", c)
		}
	}
	test := speculate(w, check(1), 0)
	w.execute(edit(1))
	if _, ok := test.adopt(check(1), w.version); ok {
		t.Fatal("accepted stale test")
	}
	if _, ok := j.adopt(read(1, 1), w.version); ok {
		t.Fatal("accepted stale read")
	}
}

func TestPredictionBindsCurrentSession(t *testing.T) {
	p := train(history)
	c, prob := p.predict(edit(5), check(5))
	if c != check(5) || prob != 2.0/3 {
		t.Fatal(c, prob)
	}
	if c, _ := p.predict(edit(1), Call{}); c.Tool != "" {
		t.Fatal("invented a test")
	}
	if c, _ := train(nil).predict(edit(1), check(1)); c.Tool != "" {
		t.Fatal("predicted without training")
	}
}

func TestTurnTimings(t *testing.T) {
	for _, tc := range []struct {
		name, policy                     string
		workers, ms, hits, sliced, waste int
	}{
		{"repair", "serial", 1, 18550, 0, 0, 0},
		{"repair", "exact", 1, 15550, 1, 0, 0},
		{"miss", "exact", 1, 16350, 0, 0, 6000},
		{"miss", "budget", 1, 11350, 0, 0, 0},
		{"range", "wide", 1, 4300, 1, 1, 0},
		{"range", "exact", 2, 5100, 0, 0, 800},
	} {
		r := replay([]trace{cases[tc.name]}, train(history), tc.policy, config{workers: tc.workers, delay: 1000})
		if r.times[0] != tc.ms || r.hits != tc.hits || r.projected != tc.sliced || r.wasted != tc.waste {
			t.Errorf("%+v got %+v", tc, r)
		}
		if tc.name == "repair" && !reflect.DeepEqual(r.answers[0], []string{"FAIL", "edited", "PASS"}) {
			t.Fatal(r.answers)
		}
	}
}

func TestCorrectPredictionCanIncreaseMean(t *testing.T) {
	traces := []trace{cases["repair"], cases["miss"], cases["range"], cases["next"]}
	cfg := config{workers: 1, delay: 1000}
	base := replay(traces, train(history), "serial", cfg)
	r := replay(traces, train(history), "exact", cfg)
	if r.hits != 1 || r.launched != 1 || r.wasted != 0 || r.work != base.work ||
		!reflect.DeepEqual(base.times, []int{26650, 19700, 15600, 16400}) ||
		!reflect.DeepEqual(r.times, []int{23650, 24450, 15600, 16400}) {
		t.Fatal(base, r)
	}
}

func TestReplayEquivalence(t *testing.T) {
	traces := []trace{cases["next"], cases["repair"], cases["miss"], cases["range"], cases["repair"]}
	for _, workers := range []int{1, 2, 5} {
		for _, gap := range []int{0, 1000, 20000} {
			for _, delay := range []int{0, 1000, 1200, 4000} {
				cfg := config{workers, delay, gap, false}
				base := replay(traces, nil, "serial", cfg)
				for _, policy := range policies {
					r := replay(traces, train(history), policy, cfg)
					if !reflect.DeepEqual(base.answers, r.answers) || r.hits > r.launched || r.wait < r.queue {
						t.Fatal(cfg, policy, r)
					}
					if policy == "budget" && (gap > 0 || workers == 1) && r.launched != 0 {
						t.Fatal("reserve violated")
					}
					if delay >= 4000 && r.launched != 0 {
						t.Fatal("late prediction")
					}
				}
			}
		}
	}
}

// With two workers, both edited sessions make the same prediction at 10050ms.
// The budget policy admits only the lower ID. Check both orders against their
// own serial schedules so a lucky tie-break cannot look like a general win.
func TestBudgetTieBreak(t *testing.T) {
	cfg := config{workers: 2, delay: 1000}
	model := train(history)
	for _, tc := range []struct {
		name                string
		hits, unused, saved int
	}{
		{"mixed", 1, 0, 3000},
		{"swapped", 0, 6000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			traces := workload(tc.name, 4)
			base := replay(traces, model, "serial", cfg)
			r := replay(traces, model, "budget", cfg)
			if !reflect.DeepEqual(r.answers, base.answers) {
				t.Fatal("observations changed")
			}
			saved := 0
			for i, ms := range base.times {
				saved += ms - r.times[i]
			}
			if r.launched != 1 || r.hits != tc.hits || r.wasted != tc.unused || saved != tc.saved {
				t.Fatalf("launched %d, hits %d, unused %dms, saved %dms", r.launched, r.hits, r.wasted, saved)
			}
		})
	}
}
