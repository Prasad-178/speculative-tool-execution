package main

import (
	"flag"
	"fmt"
	"os"
	"reflect"
	"slices"
)

// Training and evaluation are deliberately tiny and separate.
var history = [][]Call{
	{check(3), edit(3), check(3)}, {check(4), edit(4), check(4)},
	{check(2), edit(2), read(0, 1)}, {read(0, 1), read(1, 1)},
	{read(2, 1), read(3, 1)}, {read(3, 1), read(5, 1)}, {read(3, 1), check(3)},
}

var cases = map[string]trace{
	"repair": {{1500, check(1)}, {800, edit(1)}, {4000, check(1)}},
	"miss":   {{1500, check(1)}, {800, edit(1)}, {2000, read(1, 1)}},
	"range":  {{1200, read(1, 1)}, {2300, read(3, 1)}},
	"next":   {{1200, read(4, 1)}, {2400, read(5, 1)}},
}
var policies = []string{"serial", "oracle", "exact", "budget", "wide"}

// Change which session wins a tie without changing any of the four scripts.
func workload(name string, count int) []trace {
	order := []string{name}
	switch name {
	case "mixed":
		order = []string{"repair", "miss", "range", "next"}
	case "swapped":
		order = []string{"miss", "repair", "range", "next"}
	}
	traces := make([]trace, count)
	for i := range traces {
		traces[i] = cases[order[i%len(order)]]
	}
	return traces
}

func main() {
	var cfg config
	flag.IntVar(&cfg.workers, "workers", 4, "shared tool slots")
	flag.IntVar(&cfg.delay, "delay", 1000, "milliseconds before predicting")
	flag.IntVar(&cfg.gap, "gap", 0, "minimum milliseconds between any two tool starts")
	flag.BoolVar(&cfg.verbose, "explain", false, "print the event timeline")
	name := flag.String("case", "mixed", "mixed, swapped, repair, miss, range, next")
	count := flag.Int("agents", 4, "concurrent sessions")
	mode := flag.String("policy", "all", "all, serial, oracle, exact, budget, wide")
	flag.Parse()
	if cfg.workers < 1 || cfg.workers > 4096 || *count < 1 || *count > 1000 ||
		cfg.delay < 0 || cfg.gap < 0 || cfg.delay > 1e7 || cfg.gap > 1e7 ||
		(*name != "mixed" && *name != "swapped" && cases[*name] == nil) ||
		(*mode != "all" && !slices.Contains(policies, *mode)) {
		flag.Usage()
		os.Exit(2)
	}
	traces := workload(*name, *count)
	model := train(history)
	base := replay(traces, model, "serial", config{cfg.workers, cfg.delay, cfg.gap, false})
	fmt.Println("Virtual milliseconds · synthetic traces · observations checked against serial")
	fmt.Println("policy    mean      p95      p99    wait    queue   work   unused  hits/started  sliced")
	for _, policy := range policies {
		if *mode != "all" && *mode != policy {
			continue
		}
		if cfg.verbose {
			fmt.Println("----", policy)
		}
		r := replay(traces, model, policy, cfg)
		if !reflect.DeepEqual(r.answers, base.answers) {
			panic("observation mismatch: " + policy)
		}
		slices.Sort(r.times)
		sum := 0
		for _, n := range r.times {
			sum += n
		}
		pct := func(q int) int { return r.times[(q*len(r.times)-1)/100] }
		fmt.Printf("%-7s %7.1f %7d %7d %7d %7d %7d %7d    %3d/%-3d      %3d\n", policy, float64(sum)/float64(len(r.times)), pct(95), pct(99), r.wait, r.queue, r.work, r.wasted, r.hits, r.launched, r.projected)
	}
}
