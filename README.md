# Speculative tool execution

A coding agent runs a test, edits a file, then spends four seconds deciding to run the same test again. If you can guess what's coming, why wait four seconds to start it?

I wrote about that idea in [Speculative Tool Execution](https://prasadjs.me/blog/speculative-tool-execution) after reading [the PASTE paper](https://arxiv.org/html/2603.18897v4). This little Go runtime lets you try it and ask the harder question. **If the guess is right, can starting early still slow other agents down?**

The runtime replays scripted agents on a virtual clock. They read, edit and check their own in-memory documents, but compete for the same tool workers. You can change the scheduling policy while keeping the agents' decisions and tool durations fixed. Everything runs offline with the Go standard library.

## Try it

You'll need [Go 1.23 or newer](https://go.dev/dl/).

```sh
git clone https://github.com/Prasad-178/speculative-tool-execution.git
cd speculative-tool-execution
go run . -case repair -agents 1 -policy exact -explain
```

The first test fails. The agent fixes the broken line. Watch the last two events.

```text
  1500ms  agent 0  request test[1], queue 0ms, due 7500ms
  8300ms  agent 0  request edit[1], queue 0ms, due 8550ms
  9550ms  agent 0  start test[1] at v1, due 15550ms
 12550ms  agent 0  adopt test[1] for test[1], wait 3000ms
```

At 9.55 s the runtime starts the previous test on the edited document. At 12.55 s the agent asks for that exact test. The runtime joins the job already in progress. Three of its six seconds have already elapsed, so the agent waits only three more.

Now give four agents a single worker.

```sh
go run . -workers 1
```

| Policy | Mean finish | Last finish | Worker time | Guesses used |
| --- | ---: | ---: | ---: | ---: |
| `serial` | 19,587.5 ms | 26,650 ms | 22,500 ms | 0 of 0 |
| `exact` | 20,025 ms | 24,450 ms | 22,500 ms | 1 of 1 |

The only prediction was correct. It saved one agent 3 seconds, but an 800 ms read arrived while the test held the worker. That reader waited an extra 4.75 seconds. The other two agents were unaffected.

The batch finished **2.2 seconds earlier**, yet the average agent finished **437.5 ms later**. Which schedule would you choose for a batch job? What if each agent had a different person waiting for it?

## How it works

### 1. Replay the same decisions

[main.go](main.go) defines a trace as a sequence of turns. Each turn gives the time the model spends deciding and the tool call it eventually issues. For example, `repair` waits 1,500 ms, checks line 1, waits 800 ms after the result, edits that line, then spends 4,000 ms deciding to check it again.

[replay.go](replay.go) keeps a clock for each session. It schedules at most two events per turn, one opportunity to predict and one actual request. The loop jumps straight to the earliest event across all sessions. At the same timestamp, confirmed requests go first, then lower session IDs win ties. There are no sleeps or goroutines. A worker is just a timestamp saying when it will be free.

### 2. Predict a concrete call

[tools.go](tools.go) has two hand-written rules. After an edit, try the last test from **this session**. After a read, try the next line. Seven separate example traces provide success counts. The test rule gets 2 of 3 opportunities right. The read rule gets 2 of 4.

Those tiny counts make the decisions easy to inspect. Only the `oracle` policy gets to peek at the next call. The ordinary predictor sees completed calls and binds their arguments at runtime, so different agents can reuse the same rule with different line numbers.

### 3. Decide whether to start

`pool.start` checks the earliest free worker and the minimum time between tool starts. A confirmed request may reserve a future slot. A guess must start immediately or give up. Once a job starts, it occupies the worker until it finishes, even if the agent asks for something else.

| Policy | What it does |
| --- | --- |
| `serial` | Each agent waits for its own decision. Separate agents can still run concurrently. |
| `exact` | Try one predicted read or test if a worker is free. The prediction can be wrong. |
| `budget` | Require at least 60% historical accuracy, leave one worker free and skip speculation when a start gap is set. |
| `wide` | Like `exact`, but read up to three lines at once. Extra lines cost time. |
| `oracle` | Know the next read or test in advance. Still start greedily, so even perfect foresight about the call can give a poor schedule. |

### 4. Validate before returning anything

Each session owns eight lines and a version counter. An edit increments the version. Only reads and the toy line check can run early. A real test command might write files or contact a service, so it would need stronger isolation.

A pending job stores the call, document version, result and finish time. The simulator computes the value immediately on a copy. The agent can only receive it once the job has finished **and** the agent has requested it.

- Same version and same call? Reuse the result, waiting if necessary.
- Same version and a fully contained read? Return just the requested lines. A read of `[2:5]` can answer `[3:4]` but cannot answer `[4:6]`.
- Otherwise, discard the guess and schedule the requested work normally. Discarding the answer does nothing to free the worker.

Every run also replays the workload with `serial` and compares every tool response in order for each agent. The program stops if any response differs. [The tests](replay_test.go) also check stale versions, partial overlaps, timing and write exclusion.

## An experiment in scheduling luck

```sh
go run . -workers 2 -case mixed   -policy budget -explain
go run . -workers 2 -case swapped -policy budget -explain
```

Find the events at **10,050 ms**. Two agents have just followed the same test → edit sequence. Both predict another test with the same confidence. Two workers are free, but the policy keeps one in reserve. The lower session ID gets the other one.

| Order of the first two agents | Mean finish | Unused work |
| --- | ---: | ---: |
| `repair`, `miss` | 11,375 ms | 0 ms |
| `miss`, `repair` | 12,125 ms | 6,000 ms |

In the second run, the winner asks for a read instead. The reserved worker handles it immediately, so the mean ties the serial baseline even though a whole test went to waste. **The reserve protected latency. The tie-break decided whether speculation helped.**

When comparing policies, try multiple arrival orders and measure both time saved and work spent. A single deterministic replay can reward a lucky ordering.

## More experiments

```sh
# A wrong guess blocks the same agent's read for five seconds.
go run . -case miss -agents 1 -workers 1 -policy exact -explain

# A wider read answers a narrower request with no further wait.
go run . -case range -agents 1 -policy wide -explain

# Compare all policies with a shared rate limit and earlier predictions.
go run . -agents 100 -workers 8 -gap 250 -delay 500

go test -race ./...
go vet ./...
```

Run `go run . -h` for all flags. By default four agents (`repair`, `miss`, `range`, `next`) start together with four workers. The sequence repeats for larger groups. `-delay` defaults to 1,000 ms from the start of each turn. `-gap` defaults to zero and applies globally to all tool starts, including edits.

<details>
<summary>How to read the output</summary>

All times are virtual milliseconds. A test takes 6,000 ms, an edit 250 ms and a read 600 ms plus 200 ms per line.

| Column | Meaning |
| --- | --- |
| `mean`, `p95`, `p99` | Session finish times from the common start. With four sessions, both nearest-rank percentiles equal the last finish. |
| `wait` | Sum of time from actual request to response, including queueing. |
| `queue` | Sum of start delays for fresh confirmed calls. Joining a running job adds no queue time. |
| `work` | Total worker time, including abandoned jobs. |
| `unused` | Worker time spent on wholly discarded predictions. Extra lines in a reused read are excluded. |
| `hits/started` | Adopted predictions divided by launched predictions. Skipped guesses never enter this count. |
| `sliced` | Narrow reads served from wider results. |

</details>

## Where the ideas came from

- [My article, Speculative Tool Execution](https://prasadjs.me/blog/speculative-tool-execution) introduces the coding agent example and walks through PASTE.
- [PASTE, Parallelizing Tool Execution and LLM Generation for Low-Latency Agent Serving](https://arxiv.org/html/2603.18897v4) covers pattern analysis, speculative scheduling and GPU contention. Sections 4.1 and 4.2 are a good starting point.
- [Speculate Wide, Answer Narrow](https://arxiv.org/html/2612.00940v1) explores when a larger speculative result can safely serve a smaller request. Sections 3.2–3.4 inspired the `wide` example.

This is a small independent simulation. There is no live LLM, shell execution, GPU queue, external writer or cancellation. The traces and timings are synthetic. They show how a scheduling decision can help or hurt under specific conditions. They cannot tell you how often that happens in production or reproduce either paper's performance numbers.
