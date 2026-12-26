package main

import (
	"os"
	"strings"
	"testing"
)

// How macOS, Debian, Alpine, Python, Node and zsh word it.
func TestMissingClue(t *testing.T) {
	b := newBox(t)
	b.write("real/file", "")
	for link, to := range map[string]string{"dead": "/no/such/target", "odd": "/no/`x`", "good": "real", "deaddir": "gone"} {
		if err := os.Symlink(to, b.dir+"/"+link); err != nil {
			t.Fatal(err)
		}
	}
	for output, want := range map[string]string{
		"sh: 1: cannot create logs/out.txt: Directory nonexistent":                  "no folder `logs` where the command started. If the command should fill it, create it first: `mkdir -p 'logs'`",
		"sh: line 0: can't create logs/out.txt: nonexistent directory":              "no folder `logs`",
		"sh: logs/out.txt: No such file or directory":                               "no folder `logs`",
		"cp: cannot create regular file 'logs/x/y': No such file or directory":      "mkdir -p 'logs/x'",
		"FileNotFoundError: [Errno 2] No such file or directory: 'my logs/out.txt'": "`my logs`",
		"Error: ENOENT: no such file or directory, open 'logs/x'":                   "`logs`",
		"zsh: no such file or directory: logs/x":                                    "`logs`",
		"cat: /no-such-folder/x/y: No such file or directory":                       "the folder `/no-such-folder` does not exist here",
		"cat: real/none/x: No such file or directory":                               "`real/none`",
		"cat: dead: No such file or directory":                                      "`dead` is a link to `/no/such/target`, which does not exist here. A link with a full path",
		"cat: deaddir/x: No such file or directory":                                 "`deaddir` is a link to `gone`, which",
		"cat: odd: No such file or directory":                                       "`odd` is a link to something",
		"cat: config.txt: No such file or directory":                                "",
		"cat: real/x: No such file or directory":                                    "",
		"cat: good/file: No such file or directory":                                 "",
		"cat: real/file: No such file or directory":                                 "", // it is there after all
		"cat: real/file/x: No such file or directory":                               "",
		"cat: lo`gs/x: Permission denied":                                           "",
	} {
		if got := missingClue(output, b.dir); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", output, got)
		}
	}
}

func TestMissingClueIsShown(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\necho x > logs/out.txt\n")
	out, code := b.whynot(side{}, "cron", "--yes", "--", "./job.sh")
	if code != 3 || !strings.Contains(out, "A clue, not proven: there is no folder `logs`") {
		t.Errorf("exit %d\n%s", code, out)
	}
	b.write("log.txt", "sh: 1: cannot create logs/out.txt: Directory nonexistent\n")
	if out, _ = b.whynot(side{}, "summary", "log.txt"); !strings.Contains(out, "**A clue, not proven:** there is no folder `logs`") {
		t.Error(out)
	}
}
