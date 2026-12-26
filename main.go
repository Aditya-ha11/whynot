// whynot finds out why a command works in one place and fails in another.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
)

var version = "dev"

const usage = `whynot: find out why a command works here but not there

  whynot cron -- ./backup.sh       check a command against cron's setup, right now
  whynot record -- ./backup.sh     run a command and remember how it was run
  whynot explain                   compare the last pass and the last fail

  whynot explain good.json bad.json
  whynot list                      show recordings
  whynot clean                     delete all recordings

Use -c for shell code:             whynot cron -c 'source .env && ./run'

explain and cron run your command many times (often 10 to 40). They ask first.
Do not use them on something like a deploy. Try 'whynot explain --list' to
compare two recordings without running anything.

Options for record:   -o FILE      save the recording to FILE
Options for explain and cron:
  --yes                do not ask before running
  --list               only list the differences, run nothing
  --timeout 30s        stop each run after this long
  --max-runs 100       give up after this many runs
`

func main() { os.Exit(run(os.Args[1:])) }

func fail(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "whynot: "+format+"\n", a...)
	return 2
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Print(usage)
		return 2
	}
	switch args[0] {
	case "record":
		return cmdRecord(args[1:])
	case "explain":
		return cmdExplain(args[1:])
	case "cron":
		return cmdCron(args[1:])
	case "list":
		return cmdList()
	case "clean":
		return cmdClean()
	case "version", "--version", "-v":
		fmt.Println("whynot", version)
		return 0
	case "help", "--help", "-h":
		fmt.Print(usage)
		return 0
	}
	return fail("unknown command %q. Try 'whynot help'.", args[0])
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func cmdRecord(args []string) int {
	fs := newFlags("record")
	out := fs.String("o", "", "")
	script := fs.String("c", "", "")
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
	}
	if (*script == "") == (fs.NArg() == 0) {
		return fail("give one command, like: whynot record -- ./backup.sh")
	}
	s, err := capture(fs.Args(), *script)
	if err != nil {
		return fail("%v", err)
	}
	record(&s)
	code := s.ExitCode
	s.redact()
	path, err := s.save(*out)
	if err != nil {
		// Never turn a working job into a failing one.
		fmt.Fprintf(os.Stderr, "whynot: could not save the recording: %v\n", err)
		return code
	}
	word := "passed"
	if code != 0 {
		word = fmt.Sprintf("failed (exit %d)", code)
	}
	fmt.Fprintf(os.Stderr, "whynot: %s, recorded in %s\n", word, path)
	return code
}

type explainFlags struct {
	yes, list bool
	timeout   time.Duration
	maxRuns   int
}

func (x *explainFlags) add(fs *flag.FlagSet) {
	fs.BoolVar(&x.yes, "yes", false, "")
	fs.BoolVar(&x.list, "list", false, "")
	fs.DurationVar(&x.timeout, "timeout", 0, "")
	fs.IntVar(&x.maxRuns, "max-runs", 100, "")
}

func sameCommand(a, b Context) bool {
	if a.Script != "" || b.Script != "" {
		return a.Script == b.Script
	}
	return filepath.Base(a.Argv[0]) == filepath.Base(b.Argv[0]) &&
		strings.Join(a.Argv[1:], "\x00") == strings.Join(b.Argv[1:], "\x00")
}

func pickPair(all []Snapshot) (good, bad Snapshot, err error) {
	if len(all) == 0 {
		return good, bad, fmt.Errorf("no recordings yet. Start with: whynot record -- ./your-command")
	}
	for _, b := range all {
		if b.ExitCode == 0 {
			continue
		}
		for _, g := range all {
			if g.ExitCode == 0 && sameCommand(g.Context, b.Context) {
				return g, b, nil
			}
		}
	}
	return good, bad, fmt.Errorf("need one passing and one failing recording of the same command. See: whynot list")
}

func cmdExplain(args []string) int {
	fs := newFlags("explain")
	var x explainFlags
	x.add(fs)
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
	}
	var good, bad Snapshot
	var err error
	switch fs.NArg() {
	case 0:
		var all []Snapshot
		if all, err = loadAll(); err == nil {
			good, bad, err = pickPair(all)
		}
	case 2:
		if good, err = load(fs.Arg(0)); err == nil {
			bad, err = load(fs.Arg(1))
		}
		if err == nil && good.ExitCode != 0 && bad.ExitCode == 0 {
			good, bad = bad, good
		}
	default:
		err = fmt.Errorf("give two recordings, or none to use the latest ones")
	}
	if err != nil {
		return fail("%v", err)
	}
	if good.ExitCode != 0 || bad.ExitCode == 0 {
		return fail("need one passing and one failing recording, but these both %s",
			map[bool]string{true: "passed", false: "failed"}[good.ExitCode == 0])
	}
	return investigate(good, bad, x)
}

// cronContext is what cron gives a job on macOS, Debian and Ubuntu by default.
func cronContext(c Context) Context {
	n := c.clone()
	home := c.Env["HOME"]
	if home == "" {
		home = "/"
	}
	n.Env = map[string]string{"HOME": home, "SHELL": "/bin/sh", "PATH": "/usr/bin:/bin"}
	for _, k := range []string{"LOGNAME", "USER"} {
		if v := c.Env[k]; v != "" {
			n.Env[k] = v
		}
	}
	n.Cwd, n.TTY, n.Umask = home, [3]bool{}, 0o022
	return n
}

func cmdCron(args []string) int {
	fs := newFlags("cron")
	var x explainFlags
	x.add(fs)
	script := fs.String("c", "", "")
	if err := fs.Parse(args); err != nil {
		return fail("%v", err)
	}
	if (*script == "") == (fs.NArg() == 0) {
		return fail("give one command, like: whynot cron -- ./backup.sh")
	}
	good, err := capture(fs.Args(), *script)
	if err != nil {
		return fail("%v", err)
	}
	bad := good
	bad.Context, bad.Place = cronContext(good.Context), "cron"
	code := investigate(good, bad, x)
	if strings.Contains(good.Context.command(), "%") {
		fmt.Println(`Also: cron treats % as a line break. Write \% in your crontab.`)
	}
	return code
}

func investigate(good, bad Snapshot, x explainFlags) int {
	host, _ := os.Hostname()
	now := currentEnv()
	p := newPrinter(os.Stdout)
	if x.list {
		_, _, factors, untested, _ := compare(good, bad, host, now)
		p.list(factors, untested)
		return 0
	}
	if good.Host != host && bad.Host != host {
		return fail("both recordings are from other machines, so this one cannot test them.\nRun explain on one of those machines, or use --list to see the differences")
	}
	if x.timeout <= 0 {
		x.timeout = max(10*time.Second, 3*time.Duration(max(good.DurationMS, bad.DurationMS))*time.Millisecond)
	}
	if !x.yes {
		if !term.IsTerminal(0) {
			return fail("explain runs your command many times. Add --yes if that is safe, or --list to only compare")
		}
		fmt.Printf("This runs the command below many times (often 10 to 40). Only continue if that is safe.\n\n  %s\n\nRun it? [y/N] ", clean(good.Context.command(), 300))
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Println("Nothing was run.")
			return 2
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	e := &experiment{ctx: ctx, timeout: x.timeout, maxRuns: x.maxRuns}
	if term.IsTerminal(2) {
		e.progress = func(n int) { fmt.Fprintf(os.Stderr, "\rtest run %d...", n) }
	}
	rep := explain(e, good, bad, host, now)
	if e.progress != nil {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
	p.report(rep, bad.ExitCode)
	if rep.Status == "found" {
		return 0
	}
	return 1
}

func cmdList() int {
	all, err := loadAll()
	if err != nil {
		return fail("%v", err)
	}
	if len(all) == 0 {
		fmt.Println("No recordings yet.")
	}
	for _, s := range all {
		word := "pass"
		if s.ExitCode != 0 {
			word = "FAIL"
		}
		fmt.Printf("%s  %s  %-8s  %s\n", s.ID, word, s.Place, clean(s.Context.command(), 80))
	}
	return 0
}

func cmdClean() int {
	d, err := storeDir()
	if err != nil {
		return fail("%v", err)
	}
	files, _ := filepath.Glob(filepath.Join(d, "*.json"))
	n := 0
	for _, f := range files {
		// Only delete files that really are recordings.
		if _, err := loadFile(f); err == nil && os.Remove(f) == nil {
			n++
		}
	}
	fmt.Printf("Deleted %d recordings.\n", n)
	return 0
}
