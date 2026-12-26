package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/term"
)

type printer struct {
	w     io.Writer
	color bool
}

func newPrinter(f *os.File) printer {
	return printer{f, term.IsTerminal(int(f.Fd())) && os.Getenv("NO_COLOR") == ""}
}

func (p printer) style(code, s string) string {
	if !p.color {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}
func (p printer) bold(s string) string { return p.style("1", s) }
func (p printer) f(format string, a ...any) {
	fmt.Fprintf(p.w, format, a...)
}

// clean makes a value safe to print: recordings can come from other machines.
func clean(s string, limit int) string {
	r := []rune(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, s))
	if len(r) > limit {
		return string(r[:limit]) + "..."
	}
	return string(r)
}

var plainWord = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

func shellQuote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (f Factor) show(v *string) string {
	if v == nil {
		return "not set"
	}
	if f.Kind == "env" && isSecret(f.Name, *v) {
		return "set (hidden)"
	}
	if *v == "" {
		return "empty"
	}
	if f.Kind == "cwd" {
		return clean(*v, 400) // both ends of a path matter
	}
	return clean(*v, 70)
}

func (p printer) list(factors []Factor, untested []string) {
	if len(factors)+len(untested) == 0 {
		p.f("No differences found.\n")
		return
	}
	p.f("%-24s %-34s %s\n", "", p.bold("works"), p.bold("fails"))
	for _, f := range factors {
		p.f("%-24s %-34s %s\n", clean(f.Name, 23), clean(f.show(f.Good), 30), clean(f.show(f.Bad), 30))
	}
	p.untested(untested)
}

func (p printer) untested(u []string) {
	if len(u) == 0 {
		return
	}
	p.f("\nDifferences whynot cannot test here:\n")
	for _, s := range u {
		p.f("  - %s\n", clean(s, 160))
	}
}

func lastLines(s string, n int) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, "  | "+clean(l, 150))
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return strings.Join(out, "\n")
}

func (p printer) cause(f Factor, lost string) string {
	switch {
	case f.Name == "PATH" && f.Kind == "env" && len(f.Add) > 0:
		s := "PATH is missing " + strings.Join(f.Add, " and ")
		if f.Front {
			s = "PATH needs " + strings.Join(f.Add, " and ") + " first, so a different version of a program gets used"
		} else if lost != "" {
			s += fmt.Sprintf(", so `%s` is not found", lost)
		}
		return s
	case f.Kind == "env" && f.Name == "PATH":
		return "PATH lists folders in a different order, so a different version of a program gets used"
	case f.Kind == "env" && f.Bad == nil:
		return f.Name + " is not set where it fails"
	case f.Kind == "env" && f.Good == nil:
		return fmt.Sprintf("%s is set where it fails (%s), but not where it works", f.Name, f.show(f.Bad))
	case f.Kind == "env":
		return fmt.Sprintf("%s is %s where it fails, but %s where it works", f.Name, f.show(f.Bad), f.show(f.Good))
	case f.Kind == "cwd":
		return fmt.Sprintf("it runs in %s instead of %s", f.show(f.Bad), f.show(f.Good))
	case f.Kind == "tty":
		if strings.HasPrefix(*f.Bad, "no") {
			return "there is no terminal where it fails, and the command needs one"
		}
		return fmt.Sprintf("the terminal is different (%s, but %s where it works)", *f.Bad, *f.Good)
	}
	return fmt.Sprintf("%s is %s where it fails, but %s where it works", f.Name, f.show(f.Bad), f.show(f.Good))
}

// fix suggests a change in the format the failing place uses.
func fix(f Factor, place string, fixed Context) string {
	value := ""
	if f.Good != nil {
		value = *f.Good
	}
	if f.Name == "PATH" && f.Kind == "env" {
		value = fixed.Env["PATH"]
	}
	secret := f.Kind == "env" && isSecret(f.Name, value)
	switch f.Kind {
	case "env":
		if f.Good == nil {
			return "unset " + f.Name + "   (before the command)"
		}
		if secret {
			value = "<your value>"
		}
		value = clean(value, 2000)
		switch place {
		case "cron":
			return fmt.Sprintf("add this line at the top of your crontab:\n       %s=%s", f.Name, value)
		case "github":
			if len(f.Add) > 0 && f.Name == "PATH" {
				var l []string
				for _, d := range f.Add {
					l = append(l, fmt.Sprintf(`echo %s >> "$GITHUB_PATH"`, shellQuote(d)))
				}
				return "add a step before this one:\n       " + strings.Join(l, "\n       ")
			}
			if secret {
				return fmt.Sprintf("add it to the step's env:\n       %s: ${{ secrets.%s }}", f.Name, f.Name)
			}
			return fmt.Sprintf("add it to the step's env:\n       %s: %q", f.Name, value)
		case "systemd":
			return fmt.Sprintf("add to [Service]:\n       Environment=%q", f.Name+"="+value)
		}
		if secret {
			return "export " + f.Name + "=<your value>"
		}
		return "export " + f.Name + "=" + shellQuote(value)
	case "cwd":
		return "cd " + shellQuote(value) + " && ...   (before the command)"
	case "umask":
		return "umask " + value + "   (before the command)"
	case "nofile":
		return "ulimit -n " + value + "   (before the command)"
	case "tty":
		return "use the command's non-interactive option, if it has one"
	case "command":
		return "use the same command: " + clean(value, 200)
	}
	return ""
}

func (p printer) report(r Report, recordedExit int) {
	switch r.Status {
	case "found":
		lost := lostProgram(r.Failure.Output, r.Fixed)
		word, verb := "causes", "it"
		if len(r.Causes) > 1 {
			word, verb = "together cause", "all of them"
		}
		p.f("%d differences found. %s\n\n", r.Total, p.bold(fmt.Sprintf("%d %s the failure:", len(r.Causes), word)))
		for _, f := range r.Causes {
			p.f("  %s %s\n", p.style("31", "x"), p.bold(p.cause(f, lost)))
		}
		if t := lastLines(r.Failure.Output, 3); t != "" {
			p.f("\nThe error it gives:\n%s\n", t)
		} else if r.Failure.TimedOut {
			p.f("\nIt hangs and never finishes.\n")
		}
		p.f("\n%s fixed %s and nothing else, and the command passed (%d test runs)\n", p.style("32", "Proof:"), verb, r.Runs)
		if recordedExit != 0 && !r.Failure.TimedOut && r.Failure.Code != recordedExit {
			p.f("Note:  the recorded failure was exit %d, but it was exit %d here, so this may be a different failure.\n", recordedExit, r.Failure.Code)
		}
		p.f("\n%s\n", p.style("36", "Fix:"))
		for _, f := range r.Causes {
			p.f("     - %s\n", fix(f, r.BadPlace, r.Fixed))
		}
		return
	case "same":
		p.f("Nothing whynot can test is different between the two runs.\n")
	case "good-fails":
		p.f("The run that worked before fails now, so there is nothing to compare against.\n")
		p.f("Check that it still works, then record it again.\n")
		if r.Detail != "" {
			p.f("  %s\n", clean(r.Detail, 200))
		}
		if t := lastLines(r.Failure.Output, 5); t != "" {
			p.f("\n%s\n", t)
		}
	case "bad-passes":
		if recordedExit == 0 {
			p.f("%s with cron's default setup too (%d test runs).\n", p.style("32", "It works"), r.Runs)
		} else {
			p.f("Not explained. With the failing run's setup recreated here, the command still passes.\n")
			p.f("So the cause is something else, like a file, the time, the network, or the machine.\n")
		}
	case "bad-unusable":
		p.f("Not explained. The failing setup could not be recreated: %s\n", clean(r.Detail, 200))
	case "flaky":
		p.f("Not explained. The same setup gave different results, so this command passes and fails at random\nor changes something each time it runs.\n")
	case "limit":
		p.f("Not explained within %d runs. Try a higher --max-runs.\n", r.Runs)
	case "stopped":
		p.f("Stopped after %d runs.\n", r.Runs)
	}
	p.untested(r.Untested)
	if len(r.Unchecked) > 0 {
		p.f("\nThese hold hidden values, so whynot could not tell if they differ:\n  %s\n", clean(strings.Join(r.Unchecked, ", "), 300))
	}
}
