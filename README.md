# whynot

**It works in your terminal. It fails in cron. whynot tells you why, and proves it.**

![whynot finds the one difference that breaks a script in cron](demo/demo.gif)

Your terminal and cron differ in dozens of ways. Most do not matter. whynot
runs your command with different mixes of those differences until it finds the
smallest set that makes it pass.

## Install

**Mac** (Apple Silicon; use `whynot-darwin-amd64` on Intel):

```
curl -fLo whynot https://github.com/thecodeworm/whynot/releases/latest/download/whynot-darwin-arm64
chmod +x whynot && sudo mv whynot /usr/local/bin/
```

**Linux** (use `whynot-linux-arm64` on ARM):

```
curl -fLo whynot https://github.com/thecodeworm/whynot/releases/latest/download/whynot-linux-amd64
chmod +x whynot && sudo mv whynot /usr/local/bin/
```

**With Go:** `go install github.com/thecodeworm/whynot@latest`

It is one file and needs nothing else. Checksums are on the
[releases page](https://github.com/thecodeworm/whynot/releases).

## Use it

**Will this work in cron?** You do not have to wait for cron to run:

```
whynot cron -- ./backup.sh
```

**It works in one place and fails in another.** Record it in both, then ask:

```
whynot record -- /full/path/backup.sh     # where it works
whynot record -- /full/path/backup.sh     # where it fails (cron, an editor, an AI agent)
whynot explain
```

In a crontab, use the full path to whynot, because cron has a very short PATH.
`record` passes through your command's output and exit code.

**Shell code:** use `-c`, as in `whynot cron -c 'source .env && ./run'`. It runs
with whatever `$SHELL` is set to.

## Careful: it runs your command many times

Often 10 to 40 times. Do not use `explain` or `cron` on a deploy, a payment, or
anything that should happen once. whynot asks before running anything.
`--list` compares two recordings and runs nothing.

## What it checks

Environment variables, PATH folders and their order, the starting folder, the
shell (with `-c`), whether there is a terminal, umask, and the open-file limit.

## What it cannot do

- **Find causes outside that list,** such as a missing file, the network, or
  different program versions on two machines. It says "Not explained" instead
  of guessing.
- **Fully compare two machines.** You can copy a recording over from CI
  (`record -o run.json`) and run `whynot explain good.json bad.json`, but
  settings that only make sense on the other machine are listed, not tested.
- **Run on Windows.**

## Secrets

Values that look like passwords, tokens or keys are never saved or printed.
This works by pattern, so it can miss some. The command itself is saved as you
typed it. Check a recording before you share it, and only run `explain` on
recordings you trust, because it runs the command inside them.

Recordings stay in `~/.whynot`, readable only by you. `whynot clean` deletes
them. Nothing is ever sent anywhere.

## Build

With Go: `go build`. With only Docker: `./build.sh`, then look in `dist/`.
Run the tests with `./build.sh test`.

## How it works

It uses [delta debugging](https://en.wikipedia.org/wiki/Delta_debugging), the
idea behind `git bisect`, on the differences between two runs. Before giving an
answer, it runs both the broken and the fixed setup again to rule out luck.

MIT license.
