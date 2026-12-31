package env

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// A swarm is several agents on one machine. Each one brings its own environment
// up, runs a suite in it many times and takes it down. They wait for each other
// once, before the first run, so that all of them are really there; after that
// each goes at its own pace. An agent uses only the command line, and every
// verdict comes from a server log.
type swarm struct {
	cli     func(result any, args ...string) error
	root    string
	names   []string
	runs    int
	timeout time.Duration
	// sampling is how often memory is measured.
	sampling time.Duration
	// upArgs are the flags of `up` besides the name.
	upArgs func(name string) []string
	// request is the script event an agent sends for a run.
	request func(runID string) string
	// beforeDown sees an environment whose runs are over.
	beforeDown func(Info)
}

type swarmReport struct {
	agents []*swarmAgent
	runs   int
	took   time.Duration
	// left is what is still there after every agent took its environment down.
	left []string
	// strays are the processes among left that no environment had on record.
	strays []process
	memory *memoryLog
}

type swarmAgent struct {
	info Info
	// ready is how long `up` took.
	ready time.Duration
	runs  []swarmRun
	// err is why the agent stopped early.
	err error
	// evidence is the end of the logs when the agent's first run failed. Ten
	// runs later nothing of that would be left in them.
	evidence string
}

type swarmRun struct {
	id   string
	took time.Duration
	err  error
	// memory is what the environment held when the run ended.
	memory memoryUse
}

func (s swarm) run() *swarmReport {
	report := &swarmReport{runs: s.runs, memory: newMemoryLog(s.root)}
	stopSampling := report.memory.start(s.sampling)
	started := time.Now()
	var wg, up sync.WaitGroup
	up.Add(len(s.names))
	for _, name := range s.names {
		agent := &swarmAgent{info: Info{Name: name}}
		report.agents = append(report.agents, agent)
		wg.Go(func() { agent.err = s.work(agent, &up) })
	}
	wg.Wait()
	report.took = time.Since(started)
	stopSampling()

	for _, agent := range report.agents {
		if agent.info.Dir == "" {
			continue // `up` failed
		}
		for _, what := range leftovers(agent.info) {
			report.left = append(report.left, agent.info.Name+": "+what)
		}
	}
	entries, err := os.ReadDir(filepath.Join(s.root, "envs"))
	if err != nil {
		report.left = append(report.left, err.Error())
	}
	for _, entry := range entries {
		report.left = append(report.left, "folder "+entry.Name())
	}
	for _, p := range processesBelow(s.root) {
		if slices.ContainsFunc(report.agents, func(a *swarmAgent) bool { return slices.Contains(processes(a.info), p.PID) }) {
			continue // listed already
		}
		report.strays = append(report.strays, p)
		cmdline, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", p.PID))
		report.left = append(report.left, fmt.Sprintf("process %d: %s", p.PID, bytes.ReplaceAll(cmdline, []byte{0}, []byte{' '})))
	}
	return report
}

func (s swarm) work(agent *swarmAgent, up *sync.WaitGroup) (err error) {
	name := agent.info.Name
	started := time.Now()
	var info Info
	err = s.cli(&info, append([]string{"up", "--name", name}, s.upArgs(name)...)...)
	up.Done()
	if err != nil {
		return fmt.Errorf("up: %w", err)
	}
	agent.info, agent.ready = info, time.Since(started)
	defer func() {
		if s.beforeDown != nil {
			s.beforeDown(info)
		}
		if downErr := s.cli(nil, "down", "--name", name); downErr != nil {
			err = errors.Join(err, fmt.Errorf("down: %w", downErr))
		}
	}()
	up.Wait()
	for n := range s.runs {
		run := swarmRun{id: fmt.Sprintf("%s-run-%02d", name, n+1)}
		started := time.Now()
		answered, err := s.once(info, run.id)
		run.took, run.err = time.Since(started), err
		run.memory = memoryOf(info.PIDs)
		agent.runs = append(agent.runs, run)
		if err != nil && agent.evidence == "" {
			agent.evidence = logTail(info.Logs)
		}
		if !answered {
			// The suite may still be busy, so another request would be ignored.
			return fmt.Errorf("stopped after %s: the server reported no result", run.id)
		}
	}
	return nil
}

// once starts one run and waits for the server's verdict on it. It says whether
// there was one.
func (s swarm) once(info Info, id string) (answered bool, err error) {
	log, err := os.Open(info.Logs.BDS)
	if err != nil {
		return false, err
	}
	defer log.Close()
	// Only what the server writes from here on is about this run.
	if _, err := log.Seek(0, 2); err != nil {
		return false, err
	}
	if err := s.cli(nil, "exec", "--name", info.Name, s.request(id)); err != nil {
		return false, fmt.Errorf("exec: %w", err)
	}
	var text bytes.Buffer
	for deadline := time.Now().Add(s.timeout); ; {
		if _, err := text.ReadFrom(log); err != nil {
			return false, err
		}
		if verdict := resultLine.FindStringSubmatch(text.String()); verdict != nil {
			return true, checkRun(text.String(), id, strings.TrimSpace(verdict[1]))
		}
		if _, err := startTime(info.PIDs.BDS); err != nil {
			return false, errors.New("the server is gone")
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("no result after %s", s.timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

var (
	resultLine  = regexp.MustCompile(`GOTESTBDS_E2E_RESULT: (.*)\n`)
	runComplete = regexp.MustCompile(`run (\S+) complete: (\d+) passed, (\d+) failed, (\d+) skipped`)
)

// checkRun returns nil when the log shows that run id passed in full.
func checkRun(log, id, verdict string) error {
	if verdict != "PASS" {
		return errors.New(verdict)
	}
	complete := runComplete.FindStringSubmatch(log)
	switch {
	case complete == nil:
		return errors.New("the server did not say which run passed")
	case complete[1] != id:
		return fmt.Errorf("the server reported run %s", complete[1])
	case complete[2] == "0" || complete[3] != "0" || complete[4] != "0":
		return errors.New(complete[0])
	}
	return nil
}

// problems lists everything that keeps the check from passing.
func (r *swarmReport) problems() []string {
	var out []string
	for _, agent := range r.agents {
		for _, run := range agent.runs {
			if run.err != nil {
				out = append(out, fmt.Sprintf("%s: %v", run.id, run.err))
			}
		}
		if agent.err != nil {
			out = append(out, fmt.Sprintf("%s: %v", agent.info.Name, agent.err))
		}
	}
	for _, what := range r.left {
		out = append(out, "left behind: "+what)
	}
	if most := r.memory.mostAtOnce; most != len(r.agents) {
		out = append(out, fmt.Sprintf("only %d of %d environments ran at the same time", most, len(r.agents)))
	}
	return out
}

// markdown is the report for people, in the form a GitHub job summary shows.
func (r *swarmReport) markdown() string {
	var out strings.Builder
	passed := 0
	var rows strings.Builder
	for _, agent := range r.agents {
		var times []time.Duration
		ok := 0
		for _, run := range agent.runs {
			times = append(times, run.took)
			if run.err == nil {
				ok++
			}
		}
		passed += ok
		slices.Sort(times)
		spread := "-"
		if len(times) > 0 {
			spread = fmt.Sprintf("%.0f / %.0f / %.0f s", times[0].Seconds(), times[len(times)/2].Seconds(), times[len(times)-1].Seconds())
		}
		peak := r.memory.peaks[agent.info.Name]
		fmt.Fprintf(&rows, "| %s | %d of %d | %.0f s | %s | %s | %s | %s |\n", agent.info.Name, ok, r.runs,
			agent.ready.Seconds(), spread, mib(peak.server), mib(peak.bot), mib(peak.total()))
	}
	left := "nothing left behind"
	if len(r.left) > 0 {
		left = fmt.Sprintf("%d things left behind", len(r.left))
	}
	fmt.Fprintf(&out, "## Swarm: %d of %d runs passed, %s\n\n", passed, r.runs*len(r.agents), left)
	out.WriteString("| Agent | Passed | Ready after | Run time (min / median / max) | Peak server | Peak bot | Peak environment |\n")
	out.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	out.WriteString(rows.String())
	fmt.Fprintf(&out, "\n- Up to %d environments at once, %s in total\n", r.memory.mostAtOnce, r.took.Round(time.Second))
	fmt.Fprintf(&out, "- Peak memory of all environments together: %s\n", mib(r.memory.peakTotal))
	fmt.Fprintf(&out, "- The machine went from %s to %s in use, of %s\n", mib(r.memory.machineBefore), mib(r.memory.machinePeak), mib(r.memory.machineTotal))
	if problems := r.problems(); len(problems) > 0 {
		out.WriteString("\n### Problems\n\n")
		for _, p := range problems {
			fmt.Fprintf(&out, "- %s\n", strings.ReplaceAll(p, "\n", "\n  "))
		}
	}
	return out.String()
}

// mib prints a size given in KiB.
func mib(kib int) string { return fmt.Sprintf("%d MiB", kib/1024) }

// memoryUse is what the processes of one environment hold, in KiB. Memory that
// several processes share is split between them, so the numbers can be added up.
type memoryUse struct{ supervisor, server, bot int }

func (m memoryUse) total() int { return m.supervisor + m.server + m.bot }

func memoryOf(pids PIDs) memoryUse {
	return memoryUse{
		supervisor: kibField(fmt.Sprintf("/proc/%d/smaps_rollup", pids.Supervisor), "Pss"),
		server:     kibField(fmt.Sprintf("/proc/%d/smaps_rollup", pids.BDS), "Pss"),
		bot:        kibField(fmt.Sprintf("/proc/%d/smaps_rollup", pids.Bot), "Pss"),
	}
}

// kibField reads one "Name: 123 kB" line. A process that is gone holds nothing.
func kibField(path, name string) int {
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	for lines := bufio.NewScanner(file); lines.Scan(); {
		if value, ok := strings.CutPrefix(lines.Text(), name+":"); ok {
			n, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(value, "kB")))
			return n
		}
	}
	return 0
}

// memoryLog keeps the highest values it saw below one root.
type memoryLog struct {
	manager *Manager
	// peaks holds, by environment, the sample with the highest sum for the
	// environment, and the highest value of the server and the bot on their own.
	peaks      map[string]memoryPeak
	peakTotal  int
	mostAtOnce int

	machineTotal, machineBefore, machinePeak int
}

type memoryPeak struct{ server, bot, sum int }

func (p memoryPeak) total() int { return p.sum }

func newMemoryLog(root string) *memoryLog {
	return &memoryLog{
		manager:       &Manager{Root: root},
		peaks:         map[string]memoryPeak{},
		machineTotal:  kibField("/proc/meminfo", "MemTotal"),
		machineBefore: machineInUse(),
	}
}

func machineInUse() int {
	return kibField("/proc/meminfo", "MemTotal") - kibField("/proc/meminfo", "MemAvailable")
}

// start samples until the returned function is called.
func (l *memoryLog) start(every time.Duration) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			l.sample()
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

func (l *memoryLog) sample() {
	l.machinePeak = max(l.machinePeak, machineInUse())
	// Unreadable while one of them is being removed; the next sample will do.
	infos, err := l.manager.List()
	if err != nil {
		return
	}
	sum, running := 0, 0
	for _, info := range infos {
		use := memoryOf(info.PIDs)
		sum += use.total()
		if info.Status == StatusRunning && info.BotRunning {
			running++
		}
		peak := l.peaks[info.Name]
		l.peaks[info.Name] = memoryPeak{max(peak.server, use.server), max(peak.bot, use.bot), max(peak.sum, use.total())}
	}
	l.peakTotal = max(l.peakTotal, sum)
	l.mostAtOnce = max(l.mostAtOnce, running)
}

// processesBelow finds every process that runs a program from root or works in
// it, whether or not an environment has it on record.
func processesBelow(root string) []process {
	var found []process
	links, _ := filepath.Glob("/proc/[0-9]*/cwd")
	for _, cwd := range links {
		dir := filepath.Dir(cwd)
		pid, _ := strconv.Atoi(filepath.Base(dir))
		for _, link := range []string{cwd, filepath.Join(dir, "exe")} {
			// A removed folder still shows here, followed by " (deleted)".
			target, err := os.Readlink(link)
			if err != nil || !strings.HasPrefix(target, root+string(filepath.Separator)) {
				continue
			}
			if p, err := identify(pid); err == nil {
				found = append(found, p)
			}
			break
		}
	}
	return found
}

// TestLiveSwarm is the final check that agents can share a machine: four of
// them test the add-on in testdata/example-pack at once on a real BDS, ten times
// each. It needs GOTESTBDS_LIVE_BINARY and GOTESTBDS_LIVE_PACK like
// TestLiveFourEnvironments, and the add-on in GOTESTBDS_LIVE_ADDON.
// GOTESTBDS_SWARM_RUNS changes the ten.
func TestLiveSwarm(t *testing.T) {
	binary, pack, addon := os.Getenv("GOTESTBDS_LIVE_BINARY"), os.Getenv("GOTESTBDS_LIVE_PACK"), os.Getenv("GOTESTBDS_LIVE_ADDON")
	if binary == "" || pack == "" || addon == "" {
		t.Skip("set GOTESTBDS_LIVE_BINARY, GOTESTBDS_LIVE_PACK and GOTESTBDS_LIVE_ADDON to run against a real BDS")
	}
	runs := 10
	if value := os.Getenv("GOTESTBDS_SWARM_RUNS"); value != "" {
		var err error
		if runs, err = strconv.Atoi(value); err != nil || runs < 1 {
			t.Fatalf("GOTESTBDS_SWARM_RUNS=%q is not a number of runs", value)
		}
	}
	root := t.TempDir()
	cli := commandLine(binary, root)
	report := swarm{
		cli:      cli,
		root:     root,
		names:    []string{"agent-1", "agent-2", "agent-3", "agent-4"},
		runs:     runs,
		timeout:  6 * time.Minute, // the suite's own limits add up to less
		sampling: time.Second,
		upArgs:   func(string) []string { return []string{"--pack", pack, "--pack", addon} },
		request: func(id string) string {
			return `scriptevent gotestbds:run {"runId":"` + id + `","bots":1,"suites":["example"]}`
		},
		beforeDown: func(info Info) { keepLogs(t, []Info{info}) },
	}.run()

	for _, agent := range report.agents {
		for _, run := range agent.runs {
			verdict := "passed"
			if run.err != nil {
				verdict = "FAILED"
			}
			t.Logf("%s %s in %.1fs, then server %s, bot %s", run.id, verdict, run.took.Seconds(), mib(run.memory.server), mib(run.memory.bot))
		}
		if agent.evidence != "" {
			t.Logf("%s when its first run failed:%s", agent.info.Name, agent.evidence)
		}
	}
	summary := report.markdown()
	t.Log("\n" + summary)
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if err := appendFile(path, summary); err != nil {
			t.Error(err)
		}
	}
	for _, problem := range report.problems() {
		t.Error(problem)
	}
}

func appendFile(path, text string) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	return errors.Join(err, file.Close())
}

// The check is only worth something if it notices what it is there for, so each
// agent but the first has one thing go wrong, on stand-in servers.
func TestSwarmReportsWhatGoesWrong(t *testing.T) {
	s := newSandbox(t)
	run := func(faults map[string]string) *swarmReport {
		report := swarm{
			cli:      commandLine(os.Args[0], s.Root),
			root:     s.Root,
			names:    []string{"fine", "fail", "skip", "foreign", "silent"},
			runs:     3,
			timeout:  3 * time.Second,
			sampling: 50 * time.Millisecond,
			upArgs: func(name string) []string {
				args := []string{"--bds-dir", s.bdsDir}
				if fault := faults[name]; fault != "" {
					args = append(args, "--property", fault)
				}
				return args
			},
			request: func(id string) string { return `scriptevent gotestbds:run {"runId":"` + id + `"}` },
		}.run()
		t.Cleanup(func() {
			for _, p := range report.strays {
				_ = p.kill()
			}
		})
		return report
	}

	if report := run(nil); len(report.problems()) != 0 || !strings.Contains(report.markdown(), "15 of 15 runs passed, nothing left behind") {
		t.Errorf("a clean swarm:\n%s", report.markdown())
	} else if report.memory.peakTotal == 0 {
		t.Error("no memory was measured")
	}

	report := run(map[string]string{
		"fine": "fake-stray=true", "fail": "fake-fail-run=2", "skip": "fake-skip-run=1",
		"foreign": "fake-foreign-run=3", "silent": "fake-silent-run=2",
	})
	got := strings.Join(report.problems(), "\n")
	for _, want := range []string{
		"fail-run-02: FAIL chest: empty",
		"skip-run-01: run skip-run-01 complete: 3 passed, 0 failed, 1 skipped",
		"foreign-run-03: the server reported run somebody-else",
		"silent-run-02: no result after 3s",
		"left behind: process ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if n := len(report.problems()); n != 7 { // the silent agent also stops early, and each server boot leaves a stray
		t.Errorf("%d problems:\n%s", n, got)
	}
	if evidence := report.agents[1].evidence; !strings.Contains(evidence, "fail-run-02") || strings.Contains(evidence, "fail-run-03") {
		t.Errorf("the logs are not from the first failure:\n%s", evidence)
	}
	// 3 + 2 + 2 + 2, and one before the silence.
	if !strings.Contains(report.markdown(), "10 of 15 runs passed, 2 things left behind") {
		t.Error(report.markdown())
	}
}
