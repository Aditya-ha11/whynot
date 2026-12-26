package main

import (
	"strings"
	"testing"
)

func TestOddCharacters(t *testing.T) {
	for text, want := range map[string]string{
		"#!/bin/sh\r\necho\r\n":   "line 1 ends like a Windows file",
		"\ufeff#!/bin/sh\necho\n": "line 1 starts with an invisible mark",
		"a\necho\u00a0hi\n":       "line 2 has a non-breaking space",
		"ls \u200b/tmp\n":         "line 1 has an invisible character",
		"echo “hi”\n":             "line 1 has a curly quote",
		"ls –l\n":                 "line 1 has a long dash",
		"echo \"it’s – fine\u00a0\" # don’t – mind\n": "",
		"#!/bin/sh\necho 'plain – text' – x\n":        "",
		"ls -l --all\n": "",
	} {
		got := strings.Join(oddCharacters("job.sh", text), "\n")
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", text, got)
		}
	}
	if got := oddCharacters("x", strings.Repeat("a\r\n", 9)); len(got) != 1 {
		t.Errorf("repeated: %q", got)
	}
}

// How macOS and Linux word it.
func TestWindowsClue(t *testing.T) {
	for output, want := range map[string]bool{
		"sh: ./c.sh: /bin/bash^M: bad interpreter: No such file or directory": true,
		"job.sh: line 2: $'\\r': command not found":                           true,
		"/usr/bin/env: ‘bash\\r’: No such file or directory":                  true,
		"job.sh: line 2: foo: command not found":                              false,
		"progress 50%\rprogress 100%\r\nfoo: not found":                       false,
	} {
		if got := windowsClue(output) != ""; got != want {
			t.Errorf("%q: got %v", output, got)
		}
	}
}

func TestScriptIsChecked(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("win.sh", "#!/bin/sh\r\necho hi\r\n")
	b.write("copied", "#!/usr/bin/env -S bash -e\ncat\u00a0/etc/hosts\n")
	b.write("tool.py", "#!/usr/bin/env python3\nprint(“hi”)\n")
	b.write("fine.sh", "exit 1\n")
	for _, c := range []struct {
		args       []string
		want, deny string
	}{
		{[]string{"./win.sh"}, "win.sh line 1 ends like a Windows file", ""},
		{[]string{"./copied"}, "copied line 2 has a non-breaking space", ""},
		{[]string{"sh", "copied"}, "shellcheck " + b.dir + "/copied", ""},
		{[]string{"./fine.sh"}, "shellcheck " + b.dir + "/fine.sh", "look at this"},
		{[]string{"./tool.py"}, "", "shellcheck"},
		{[]string{"/bin/ls", "/no/such"}, "", "shellcheck"},
	} {
		out, code := b.whynot(side{}, append([]string{"cron", "--yes", "--"}, c.args...)...)
		if code != 3 || !strings.Contains(out, c.want) || (c.deny != "" && strings.Contains(out, c.deny)) {
			t.Errorf("%v: exit %d\n%s", c.args, code, out)
		}
	}
	// A script that works is left alone.
	b.write("ok.sh", "#!/bin/sh\ntrue “x”\n")
	if out, code := b.whynot(side{}, "cron", "--yes", "--", "./ok.sh"); code != 0 || strings.Contains(out, "curly") {
		t.Errorf("exit %d\n%s", code, out)
	}
}
