package main

import (
	"strings"
	"testing"
)

func TestSudoClue(t *testing.T) {
	for output, want := range map[string]string{
		"sudo: a terminal is required to read the password; either use the -S option": "nobody can type one",
		"sudo: a password is required":                                       "nobody can type one",
		"sudo: no tty present and no askpass program specified":              "nobody can type one",
		"sudo: sorry, you must have a tty to run sudo":                       "nobody can type one",
		"su: must be run from a terminal":                                    "nobody can type one",
		"dev is not in the sudoers file.":                                    "may not use sudo",
		"Sorry, user dev is not allowed to execute '/bin/x' as root on box.": "may not use sudo",
		"sudo: faketool: command not found":                                  "can miss `faketool`",
		"install.sh: This script must be run as root":                        "wants to run as root",
		"you must be root":                                                   "wants to run as root",
		"E: Could not open lock file - are you root?":                        "wants to run as root",
		"error: the root folder must be set":                                 "",
		"this page needs rooting out":                                        "",
		"sudo works":                                                         "",
	} {
		if got := sudoClue(output); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

func TestSudoIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("inner.sh", "#!/bin/sh\necho 'sudo: a password is required' >&2\nexit 1\n")
	b.write("job.sh", "#!/bin/sh\n./inner.sh\n")
	out, code := b.whynot(side{}, "cron", "--yes", "--", "./job.sh")
	if code != 3 || !strings.Contains(out, "A clue, not proven: something in the command uses sudo") {
		t.Errorf("exit %d\n%s", code, out)
	}
	b.write("log.txt", "sudo: faketool: command not found\n")
	if out, _ = b.whynot(side{}, "summary", "--exit", "1", "log.txt"); !strings.Contains(out, "sudo uses its own PATH") {
		t.Error(out)
	}
	// Never suggest putting a password on the command line.
	b.write("ask.sh", "#!/bin/sh\nprintf '[sudo] password for dev: '\nread -r a\n")
	out, code = b.whynot(side{tty: true}, "cron", "--yes", "--timeout", "4s", "--", "./ask.sh")
	if code != 3 || !strings.Contains(out, "root's crontab") || strings.Contains(out, "--input") {
		t.Errorf("exit %d\n%s", code, out)
	}
}
