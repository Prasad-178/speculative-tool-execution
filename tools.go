package main

import (
	"fmt"
	"strings"
)

// Each session owns one small document. Read arguments are zero-based line
// numbers. A test checks one line. An edit repairs that line.
type Call struct {
	Tool        string
	Line, Count int
}

func read(line, count int) Call { return Call{"read", line, count} }
func check(line int) Call       { return Call{"test", line, 1} }
func edit(line int) Call        { return Call{"edit", line, 1} }

func (c Call) duration() int {
	switch c.Tool {
	case "test":
		return 6000
	case "read":
		return 600 + 200*c.Count
	case "edit":
		return 250
	default:
		panic("unknown tool")
	}
}

type workspace struct {
	version int
	lines   [8]string
}

func initial() workspace {
	return workspace{lines: [8]string{"module", "broken", "body", "end", "notes", "index", "footer", "done"}}
}

func (w *workspace) execute(c Call) []string {
	switch c.Tool {
	case "read":
		return append([]string(nil), w.lines[c.Line:c.Line+c.Count]...)
	case "test":
		if w.lines[c.Line] == "broken" {
			return []string{"FAIL"}
		}
		return []string{"PASS"}
	case "edit":
		w.version++
		w.lines[c.Line] = "fixed"
		return []string{"edited"}
	default:
		panic("unknown tool")
	}
}

// The result pool holds at most one read-only job per session and turn.
type job struct {
	call                Call
	version, start, end int
	data                []string
}

func speculate(w workspace, c Call, now int) *job {
	if c.Tool != "read" && c.Tool != "test" {
		return nil
	}
	return &job{c, w.version, now, now + c.duration(), w.execute(c)}
}

func (j *job) adopt(c Call, version int) (string, bool) {
	if j == nil || j.version != version {
		return "", false
	}
	if j.call == c {
		return strings.Join(j.data, "\n"), true
	}
	if j.call.Tool == "read" && c.Tool == "read" {
		off := c.Line - j.call.Line
		if off >= 0 && off+c.Count <= len(j.data) {
			return strings.Join(j.data[off:off+c.Count], "\n"), true
		}
	}
	return "", false
}

func (c Call) String() string {
	if c.Tool == "read" {
		return fmt.Sprintf("read[%d:%d]", c.Line, c.Line+c.Count)
	}
	return fmt.Sprintf("%s[%d]", c.Tool, c.Line)
}

type step struct {
	think int
	call  Call
}
type trace []step

// Only historical examples train the two argument-binding rules. Counts
// include misses, including edits that did not lead to a test.
type frequency struct{ hits, total int }
type patterns map[string]frequency

func candidate(prev, lastTest Call) Call {
	switch prev.Tool {
	case "edit":
		return lastTest
	case "read":
		if prev.Line+prev.Count < 8 {
			return read(prev.Line+prev.Count, 1)
		}
	}
	return Call{}
}

func train(history [][]Call) patterns {
	model := patterns{}
	for _, calls := range history {
		var lastTest Call
		for i, c := range calls {
			if c.Tool == "test" {
				lastTest = c
			}
			if i+1 == len(calls) {
				break
			}
			if guess := candidate(c, lastTest); guess.Tool != "" {
				f := model[c.Tool]
				f.total++
				if guess == calls[i+1] {
					f.hits++
				}
				model[c.Tool] = f
			}
		}
	}
	return model
}

func (p patterns) predict(prev, lastTest Call) (Call, float64) {
	f := p[prev.Tool]
	if f.hits == 0 {
		return Call{}, 0
	}
	return candidate(prev, lastTest), float64(f.hits) / float64(f.total)
}
