package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

type shellFuzzProcess struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
	mu    sync.Mutex
}

func startShellFuzzProcess(path string) (*shellFuzzProcess, error) {
	cmd := exec.Command(path, "-s")
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &shellFuzzProcess{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout)}, nil
}

func (s *shellFuzzProcess) roundTrip(script string, values []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := io.WriteString(s.stdin, "(\n"); err != nil {
		return err
	}
	if _, err := io.WriteString(s.stdin, script); err != nil {
		return err
	}
	if _, err := io.WriteString(s.stdin, "\n)\nprintf '__whynot_fuzz_end__\\000';\n"); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		done <- s.readResponse(values)
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		if err := s.cmd.Process.Kill(); err != nil {
			return fmt.Errorf("shell response timed out (kill shell: %v)", err)
		}
		return fmt.Errorf("shell response timed out")
	}
}

func (s *shellFuzzProcess) readResponse(values []string) error {
	var mismatch string
	for i := 0; i <= len(values); i++ {
		got, err := s.out.ReadBytes(0)
		if err != nil {
			return err
		}
		got = got[:len(got)-1]
		if i == len(values) {
			if string(got) != "__whynot_fuzz_end__" {
				return fmt.Errorf("missing end marker: got %q", got)
			}
		} else if string(got) == "__whynot_fuzz_end__" {
			return fmt.Errorf("shell ended the batch after %d of %d values", i, len(values))
		} else if string(got) != values[i] && mismatch == "" {
			mismatch = fmt.Sprintf("value %d: got %q, want %q", i, got, values[i])
		}
	}
	if mismatch != "" {
		return fmt.Errorf("%s", mismatch)
	}
	return nil
}

func (s *shellFuzzProcess) close() error {
	closeErr := s.stdin.Close()
	waitErr := s.cmd.Wait()
	if closeErr != nil {
		return closeErr
	}
	return waitErr
}

// FuzzShellValue batches NUL-separated values through each available shell.
// It starts with TestShellValue's cases and skips intentional placeholders.
func FuzzShellValue(f *testing.F) {
	f.Add([]byte(strings.Join([]string{"plain", "", "a b", "it's", "one\ntwo", "tab\tand \\n 50%\n'x'", "\n", "ends\n\n", "caf\xe9", "\x1b[31mred", "a\u202eb\u00a0", "日本\n語", "$(x) `y` $z\n!", "-\xe30", "+\x01", strings.Repeat("x", 3000)}, "\x00")))
	shells := make(map[string]*shellFuzzProcess)
	for _, sh := range []string{"sh", "bash", "zsh"} {
		path, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		process, err := startShellFuzzProcess(path)
		if err != nil {
			f.Fatalf("start %s for fuzzing: %v", sh, err)
		}
		shells[sh] = process
	}
	defer func() {
		for sh, process := range shells {
			if err := process.close(); err != nil {
				f.Errorf("close %s fuzz shell: %v", sh, err)
			}
		}
	}()
	f.Fuzz(func(t *testing.T, batch []byte) {
		if len(batch) > 64*longestCopy {
			batch = batch[:64*longestCopy]
		}
		values := strings.Split(string(batch), "\x00")
		valid := values[:0]
		for _, v := range values {
			if len(valid) == 64 {
				break
			}
			if len(v) > longestCopy {
				continue
			}
			valid = append(valid, v)
		}
		for _, sh := range []string{"sh", "bash", "zsh"} {
			process, ok := shells[sh]
			if !ok {
				continue
			}
			var script strings.Builder
			var want []string
			for _, v := range valid {
				text, note := shellValue(v)
				if text == missing || note == tooLong || (note == needsBash && sh == "sh") {
					continue
				}
				if !printable(text) {
					t.Errorf("%q: %q can change a terminal", v, text)
				}
				script.WriteString("export V=")
				script.WriteString(text)
				script.WriteString("; printf '%s\\000' \"$V\";\n")
				want = append(want, v)
			}
			if script.Len() == 0 {
				continue
			}
			if err := process.roundTrip(script.String(), want); err != nil {
				t.Fatalf("%s: batch round-trip failed: %v", sh, err)
			}
		}
	})
}

// FuzzCrontabValue starts with the values that normal tests cover. cron does
// not need to be running: a quoted line is read by removing matching outer
// quotes, while an unquoted line keeps all of its characters.
func FuzzCrontabValue(f *testing.F) {
	for _, v := range []string{"a b", "50%", "it's \"ok\"", "a # b", `a\`, "", "  x", `"a" b`, "'a'", "x ", "a\nb", "\tx", `"it's"`} {
		f.Add(v)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if strings.IndexByte(v, 0) >= 0 {
			return
		}
		line, ok := crontabValue(v)
		if !ok {
			return
		}
		if strings.ContainsAny(line, "\r\n") {
			t.Errorf("%q: line %q has a line break", v, line)
		}
		read := line
		if len(read) >= 2 && ((read[0] == '"' && read[len(read)-1] == '"') || (read[0] == '\'' && read[len(read)-1] == '\'')) {
			read = read[1 : len(read)-1]
		}
		if read != v {
			t.Errorf("%q: line %q reads back %q", v, line, read)
		}
	})
}

// What a person copies has to hold the same value.
func TestShellValue(t *testing.T) {
	for _, v := range []string{"plain", "", "a b", "it's", "one\ntwo", "tab\tand \\n 50%\n'x'", "\n", "ends\n\n", "caf\xe9", "\x1b[31mred", "a\u202eb\u00a0", "日本\n語", "$(x) `y` $z\n!", "-\xe30", "+\x01"} {
		text, note := shellValue(v)
		if !printable(text) {
			t.Errorf("%q: %q can change a terminal", v, text)
		}
		shells := []string{"sh", "bash", "zsh"}
		if note == needsBash {
			shells = shells[1:]
		}
		for _, sh := range shells {
			path, err := exec.LookPath(sh)
			if err != nil {
				continue
			}
			out, err := exec.Command(path, "-c", "export V="+text+"; printf '%s.' \"$V\"").Output()
			if err != nil || string(out) != v+"." {
				t.Errorf("%s: %q as %s gives %q, %v", sh, v, text, out, err)
			}
		}
	}
	if text, note := shellValue(strings.Repeat("x", 3000)); text != missing || note != tooLong {
		t.Errorf("%.80q %q", text, note)
	}
}

// Checked against cron on Debian 13 and cronie on Fedora 45.
func TestCrontabValue(t *testing.T) {
	for v, want := range map[string]string{
		"a b": "a b", "50%": "50%", "it's \"ok\"": "it's \"ok\"", "a # b": "a # b", `a\`: `a\`,
		"": `""`, "  x": `"  x"`, `"a" b`: `'"a" b'`, "'a'": `"'a'"`,
		"x ": "none", "a\nb": "none", "\tx": "none", `"it's"`: "none",
	} {
		got, ok := crontabValue(v)
		if !ok {
			got = "none"
		}
		if got != want {
			t.Errorf("%q: got %s, want %s", v, got, want)
		}
	}
}

func TestFixesForUnusualValues(t *testing.T) {
	long := strings.Repeat("x", 3000)
	for _, c := range []struct {
		name, value, place, want string
	}{
		{"NOTE", "one\ntwo", "github", `NOTE: "one\ntwo"`},
		{"NOTE", "one\ntwo", "systemd", `Environment="NOTE=one\ntwo"`},
		{"NOTE", "one\ntwo\n", "terminal", `export NOTE=$'one\ntwo\n'`},
		{"NOTE", "a ${{ b }}", "github", `NOTE: "a ${{ '${{' }} b }}"`},
		{"NOTE", " a", "cron", `NOTE=" a"`},
		{"NOTE", "a ", "cron", "export NOTE='a '"},
		{"NOTE", long, "cron", "too long to show here"},
		{"NOTE", long, "github", "too long to show here"},
		{"BASH_FUNC_greet%%", "() {  echo hi }", "cron", "define the function greet in the script itself"},
		{"BASH_FUNC_greet%%", "() {  echo hi }", "github", "define the function greet in the script itself"},
		{"BASH_FUNC_$(x)%%", "() {  echo hi }", "ssh", "define the function in the script itself"},
	} {
		got := fix(Factor{Kind: "env", Name: c.name, Good: ptr(c.value)}, c.place, Context{}, "")
		if !strings.Contains(got, c.want) || strings.Contains(got, long) {
			t.Errorf("%s for %.20q: %.300s", c.place, c.value, got)
		}
	}
	shell := Factor{Kind: "env", Name: "SHELL", Good: ptr("/usr/bin/zsh"), Bad: ptr("/bin/bash")}
	if got := fix(shell, "github", Context{Script: "true"}, ""); !strings.Contains(got, "shell: zsh {0}") || !strings.Contains(got, "install it") {
		t.Error(got)
	}
	shell.Good = ptr("/bin/bash")
	if got := fix(shell, "clean-ci", Context{Script: "true"}, ""); !strings.HasSuffix(got, "\n       shell: bash") {
		t.Error(got)
	}
	command := strings.Repeat("a", 500) + " END\nsecond line"
	if got := fix(Factor{Kind: "command", Good: &command}, "terminal", Context{}, ""); !strings.Contains(got, " END\n       second line") {
		t.Error(got)
	}
}

func TestPathCauses(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("old/tool", "#!/bin/sh\nexit 1\n")
	b.write("new/tool", "#!/bin/sh\nexit 0\n")
	b.write("tool2", "#!/bin/sh\nexit 0\n")
	b.write("job.sh", "#!/bin/sh\ntool\n")
	b.write("job2.sh", "#!/bin/sh\ntool2\n")
	for _, c := range []struct {
		script, good, bad string
		want              []string
	}{
		{"./job.sh", "@/new:/usr/bin:/bin", "@/old:@/new:/usr/bin:/bin", []string{"PATH also has @/old where it fails", "export PATH=@/new:/usr/bin:/bin"}},
		{"./job.sh", "@/new:@/old:/usr/bin:/bin", "@/old:@/new:/usr/bin:/bin", []string{"PATH lists folders in a different order"}},
		{"./job2.sh", "/usr/bin:/bin:", "/usr/bin:/bin", []string{"PATH is missing the current folder (an empty part), so `tool2` is not found", "export PATH=/usr/bin:/bin:\n"}},
	} {
		at := func(s string) string { return strings.ReplaceAll(s, "@", b.dir) }
		b.whynot(side{env: []string{"PATH=" + at(c.good)}}, "record", "-o", "good.json", "--", c.script)
		b.whynot(side{env: []string{"PATH=" + at(c.bad)}}, "record", "-o", "bad.json", "--", c.script)
		out, code := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
		for _, w := range c.want {
			if code != 0 || !strings.Contains(out, at(w)) {
				t.Errorf("%s with %s: exit %d, missing %q\n%s", c.script, c.bad, code, w, out)
			}
		}
	}
	mixed := Factor{Kind: "env", Name: "PATH", Good: ptr("/a:/b"), Bad: ptr("/b:/c")}
	if got := (printer{}).cause(mixed, "", "cron", false); strings.Contains(got, "order, so") {
		t.Error(got)
	}
}

// A script that reads its next result from a list, so that luck can be planned.
func TestLuckIsNotProof(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\nread -r r rest < list || exit 0\necho \"$rest\" > list\nexit \"${r:-0}\"\n")
	for name, c := range map[string]struct {
		results string
		found   bool
	}{
		// works, fails, works with everything, then the check: works, fails.
		"passes every other time": {"0 1 0 0 1 0 1 0 1 0 1 0 1 0 1 0 1 0 1 0 1", false},
		"lucky at first":          {"0 1 0 0 1 1 1 0 1 0 0 1", false},
		"lucky for long":          {"0 1 0 0 1 1 0 1 0 0 1 1 0 0", false},
		"never fails to fail":     {"0 1 0 0 1 1 0 1 0 0 1 1 0 0 1 0 1 1 0", true},
	} {
		b.write("list", "0\n")
		b.whynot(side{env: []string{"FOO=1"}}, "record", "-o", "good.json", "--", "./job.sh")
		b.write("list", "1\n")
		b.whynot(side{}, "record", "-o", "bad.json", "--", "./job.sh")
		b.write("list", c.results+"\n")
		out, _ := b.whynot(side{}, "explain", "--yes", "good.json", "bad.json")
		if strings.Contains(out, "Proof:") != c.found || strings.Contains(out, "gave different results") == c.found {
			t.Errorf("%s:\n%s", name, out)
		}
	}
}

// The same setup is no reason to promise anything without a try.
func TestSameSetupIsTried(t *testing.T) {
	t.Parallel()
	if systemZone() != "UTC" {
		t.Skip("this machine's time zone is never the same as in CI")
	}
	b := newBox(t)
	b.write(".git/HEAD", "")
	shell := "/bin/bash"
	if !executable(shell) {
		shell = "/bin/sh"
	}
	ci := side{setup: "umask 022", env: []string{"CI=true", "GITHUB_ACTIONS=true", "LANG=C.UTF-8", "SHELL=" + shell,
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}}
	if out, code := b.whynot(ci, "ci", "--yes", "--", "true"); code != 0 || !strings.Contains(out, "It works there too: that setup is the same as this one (1 test run)") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if out, code := b.whynot(ci, "ci", "--yes", "--", "false"); code != 3 || !strings.Contains(out, "fails here too") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

func TestClueOnlyNamesPrograms(t *testing.T) {
	f := failing{code: 1, c: Context{Cwd: "/", Env: map[string]string{"PATH": "/usr/bin:/bin"}}}
	for output, want := range map[string]string{
		"user sam: not found":                     "",
		"page index.html: not found":              "",
		"No such file or directory: 'config.txt'": "",
		"bash: ls: command not found":             "", // it is there
		"bash: faketool: command not found":       "`faketool` is not installed there",
	} {
		if got := clue(output, f); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
	f.code = 127
	if got := clue("sh: 1: faketool: not found", f); !strings.Contains(got, "`faketool`") {
		t.Error(got)
	}
}

func TestBashClue(t *testing.T) {
	b := newBox(t)
	b.write("bash.sh", "#!/bin/bash\n")
	b.write("env.sh", "#!/usr/bin/env bash\n")
	b.write("plain.sh", "#!/bin/sh\n")
	b.write("tool.py", "#!/usr/bin/env python3\n")
	const sure, unsure = "x: 2: [[: not found", "x: line 2: syntax error near unexpected token `('"
	for _, c := range []struct {
		argv         []string
		script       string
		output, want string
	}{
		{[]string{"./plain.sh"}, "", sure, "Try `#!/bin/bash` as the first line of the script."},
		{[]string{"./bash.sh"}, "", sure, "This is run with `bash`, so look for something in it that runs `sh`"},
		{[]string{"./bash.sh"}, "", unsure, ""}, // bash says that about a mistake
		{[]string{"./env.sh"}, "", unsure, ""},
		{[]string{"sh", "bash.sh"}, "", sure, "`sh` ignores the first line of a script it is given, so run it with `bash`"},
		{[]string{"sh", "-e", "bash.sh"}, "", sure, "`sh` ignores the first line"},
		{[]string{"./tool.py"}, "", sure, "Use `bash` there"},
		{nil, "[[ 1 ]]", sure, "bash -c"},
		{nil, "", sure, "If it is there already"},
	} {
		f := newFailing(Context{Argv: c.argv, Script: c.script, Cwd: b.dir, Env: map[string]string{"PATH": "/usr/bin:/bin"}}, 2)
		got := bashClue(c.output, f)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%v %q, %q: got %q", c.argv, c.script, c.output, got)
		}
	}
}

func TestDumbTerminalHasNoEscapeCodes(t *testing.T) {
	t.Parallel()
	b := newBox(t)

	out, code := b.whynot(side{tty: true, env: []string{"TERM=dumb"}}, "cron", "--yes", "--", "true")
	if code != 0 {
		t.Fatalf("TERM=dumb: exit %d\n%s", code, out)
	}
	if strings.Contains(out, "\033") {
		t.Errorf("TERM=dumb: output contains escape codes:\n%q", out)
	}

	out, code = b.whynot(side{tty: true, env: []string{"TERM=xterm"}}, "cron", "--yes", "--", "true")
	if code != 0 {
		t.Fatalf("TERM=xterm: exit %d\n%s", code, out)
	}
	if !strings.Contains(out, "\033[") {
		t.Errorf("TERM=xterm: expected ANSI escape codes in TTY output:\n%q", out)
	}
}
