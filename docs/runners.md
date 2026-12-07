# Runners and engines

A stage runs on the server's machine unless it says `runs_on`. Then it
runs on one of two kinds of runner, both of which dial the server, never
the other way round, so that a runner behind a NAT or in a container
takes part:

- **A container on a Docker engine**, for a stage with `runs_on` and
  `image`.
- **A standing runner**, a `kipp runner` process on another machine, for a
  stage with `runs_on` and no `image`.

```yaml
stages:
  unit: {runs_on: [linux, arm64], image: "golang:1.27", run: go test ./...}
  package: {runs_on: macos, run: ./package.sh}
```

- [Engines](#engines)
- [Standing runners](#standing-runners)
- [Managing them](#managing-them)
- [Placement](#placement)
- [What a stage on a runner gets](#what-a-stage-on-a-runner-gets)
- [The server's flags](#the-servers-flags)
- [Security](#security)

## Engines

An admin registers a Docker engine once, with labels and how many
containers it runs at once:

```sh
kipp engine add builder --docker 'ssh://ci@192.0.2.10?socket=/run/user/1000/docker.sock' \
    --labels linux,arm64,docker --max 2 --data <dir>
kipp engine add local --docker unix:///var/run/docker.sock --labels linux,amd64 --max 4 --data <dir>
```

The URL is one of:

- `unix:///path/to/docker.sock`;
- `tcp://host:2376` with `--tls-ca`, `--tls-cert` and `--tls-key`. Plain
  `tcp://` is refused: the Docker API is root on that machine;
- `ssh://user@host[:port]` to the engine's socket there
  (`/var/run/docker.sock` unless `?socket=` says otherwise). The host's
  key must already be in the server user's `known_hosts`; the key is
  `--ssh-key`, else the server's `--ssh-key`, else the user's own under
  `~/.ssh`; and the ssh server must allow stream-local forwarding.

No `docker` CLI is needed on either end. The first stage of a build with
a given `image` on an engine starts a container of it, pulled when the
engine does not have it; the build's later stages of the same image run
in the same container, and it is removed when the build ends. kipp puts
its own static Linux runner into it (for the engine's architecture,
`amd64` or `arm64`), so any Linux image with a shell will do (git too,
for a stage that clones). Nothing of the host is mounted, no port is
published and no privilege is given.

An engine's URL is checked when it is added, not dialled: an engine that
is asleep is one a stage waits for, not a mistake.

### Keys and certificates from secrets

`--ssh-key`, `--tls-ca`, `--tls-cert` and `--tls-key` each take a file on
the server, or `secret:<NAME>`: a file secret of kipp's
([Secrets](accounts.md#secrets)), so no key need lie on the server's disk.

```sh
kipp secret set BUILDER_SSH --file ~/.ssh/kipp_builder --data <dir>
kipp engine add builder --docker 'ssh://ci@192.0.2.10' --labels linux,arm64 \
    --ssh-key secret:BUILDER_SSH --data <dir>
```

- When the engine is added or the field changed, the secret must be set,
  a file secret, and what the field stands for: an ssh private key with
  no passphrase, a PEM certificate, or a PEM private key; a client
  certificate and key that are both secrets must be a pair. Otherwise it
  is refused, and says why.
- When kipp dials the engine it unseals the secret in memory; it is never
  written to disk. A secret set again takes effect at the next dial
  (after the engine is unreachable, at the next reload that changes the
  engine, or at a restart).
- No stage is given a secret an engine reads: a build whose job names
  one in `secrets:` ends before it starts and says so, whatever the
  secret's scope.
- The server's own `--ssh-key` may be `secret:<NAME>` too.

The Runners page's Add an engine form offers the file secrets for each of
these fields; an engine already there changes its key with
`kipp engine set <name> --ssh-key secret:<NAME>`.

## Standing runners

A standing runner runs on any Linux or macOS machine with a POSIX shell.
Register it on the server's data directory, which prints its token once:

```sh
kipp runner add build-1 --labels linux,amd64 --executors 2 --data <dir>
```

and start it on its own machine, with that token in `KIPP_RUNNER_TOKEN`:

```sh
kipp runner --url https://ci.example.com --workdir /var/lib/kipp-runner/work
```

- The runner is told its name and labels by the server; `--executors` is
  how many stages it runs at once (default 1).
- `--token -` reads the token from stdin. `--token <token>` works too,
  but is seen by every user in `ps`.
- `--shell` is the shell a stage's command runs with (default `sh`).
- `--workdir` is where the builds' directories go: `<job>/<number>/`,
  with a workspace inside it for each stage, removed when the build ends.
- It exits 3 when the server refuses its token, and 5 when the server is
  another kipp version: a runner runs the server's own version.

[`examples/systemd/kipp-runner.service`](../examples/systemd/kipp-runner.service)
runs one under systemd, its token in an environment file.

## Managing them

On the data directory, as `kipp secret` does; a running server takes the
change at its next reload:

| Command | Does |
|---|---|
| `kipp engine add <name> --docker <url> --labels <a,b> [--max N] ...` | Registers an engine (`--max` default 1). |
| `kipp engine set <name> [--docker ...] [--labels ...] [--max N] [--disable \| --enable]` | Changes one. A disabled engine takes no new container; what runs finishes. |
| `kipp engine rm <name>` / `kipp engine ls` | Removes one / lists them. |
| `kipp runner add <name> --labels <a,b> [--executors N] [--weight N]` | Registers a standing runner and prints its token once. |
| `kipp runner set <name> [--name <new>] [--labels ...] [--executors N] [--weight N] [--disable \| --enable]` | Changes one; `--name` renames it: kipp knows a runner by an id of its own, so it keeps its token, stays connected and finishes what it runs; `--executors 0` is no limit; `--weight` is its [rank in placement](#placement). `--disable` drains it: it takes nothing new, and what it runs finishes. `kipp runner set built-in --executors N` sets the [built-in runner's](#each-runner-has-its-own-limit) limit. |
| `kipp runner token <name>` | Gives it a new token and ends the old one. |
| `kipp runner rm <name>` / `kipp runner ls` | Removes one / lists them, each with its executors and weight. |

An admin does the same on the **Runners** page (`/admin/runners`, in the
menu under their name), and a change made there takes effect at once.
Adding an engine or a standing runner and giving a runner a new token ask
for the password ([sudo mode](accounts.md#sudo-mode)); changing,
enabling, disabling or removing one, and the built-in runner's limit, do
not. The page shows each engine and
runner with its labels, whether it is online or reachable, its version
and what it runs now. Each row's Edit, in its last column, opens a form
over the page that sets a standing runner's name, labels, executors (0 for no limit) and weight, with the same checks as
`kipp runner set`, or an engine's labels and containers at once. A
runner busy past a lowered limit finishes what it runs and takes nothing
new until it is under. Labels are entered as tags: type one and press
Enter or a comma, pick one the other runners and engines carry from the
suggestions, and remove one with its x. `GET /api/v1/admin/engines` and
`GET /api/v1/admin/runners` answer the same for an admin's token.

To upgrade: drain each standing runner, upgrade the server
([Upgrading](install.md#upgrading); an upgrade of the server does not touch
the runners), upgrade and restart the runners, then enable them again.
Containers take the server's own runner at their next start.

## Placement

A stage runs where every label it names is carried: an engine for a
stage with `image`, a standing runner for one without. Among those that
have a free executor, a container of the build's own first, then:

- for runners, the highest **weight** (an integer, default 0, negative
  allowed), and among equal weights the one idle longest. Set it with
  `kipp runner add --weight N`, `kipp runner set <name> --weight N` or the
  Runners page's Edit form; the Runners page, the queue's heading and
  `kipp runner ls` show it. A runner that is busy, offline or disabled is
  not a candidate, so a weight never makes a stage wait: when every runner
  of a higher weight is busy, one of a lower weight takes the stage. To
  keep a stage off a machine, give it labels the stage does not name; a
  weight only orders the runners that carry them all.
- for engines, the most room. An engine has no weight.

- When nothing registered carries the labels, the stage fails at once
  with `no runner or engine carries labels [...]`.
- When what carries them is busy, offline or cannot be reached (a laptop
  asleep), the stage waits, and its log and the queue say for what, until
  the job's `timeout`.
- When a runner goes offline with a stage it was given and had not yet
  taken, nothing of the stage ran, so it is placed again as above, with a
  line in its log. A stage the runner had taken fails with `the runner
  went offline`.

### Fallback: fallback_runs_on

A stage may name a second set of labels for when its own places are not
there at all:

```yaml
stages:
  gate:
    runs_on: linux
    fallback_runs_on: macos
    run: |
      if [ "${KIPP_FALLBACK-}" = 1 ]; then exec ./run-elsewhere.sh; fi
      make test
```

- The stage goes by `fallback_runs_on` only when no place that carries its
  `runs_on` is online and enabled: none registered, every one offline, or
  every one disabled (`kipp runner set <name> --disable`). One that is
  online and enabled but busy is waited for, as without a fallback.
- The choice is made each time kipp looks for a place, until the stage
  starts: while the stage waits for a fallback place, a place of its own
  labels that comes online or is enabled takes it.
- A stage placed by its fallback gets `KIPP_FALLBACK=1`, and its log says
  so: `kipp: no runner with labels [linux] is online and enabled, so the
  stage runs on one with labels [macos] (fallback_runs_on)`. What it then
  runs is the command's choice; kipp runs the same command.
- `fallback_runs_on` without `runs_on`, or with the same labels, is
  refused. With an `image`, both name engines.

## What a stage on a runner gets

- Its environment: the runner's own environment, then the server's
  variables `serve --runner-env` names (exact names), then the job's
  variables, params and secrets, then the `KIPP_*` variables, with
  `KIPP_WORKSPACE` its workspace there and `KIPP_RUNNER` the runner's name
  (`<engine>/<n>` for a container).
- A workspace of its own: `<job>/<number>/<stage>/` under the runner's
  `--workdir` (`<stage>/` under the container's), so stages of one build
  that run there at once never write into each other's files. A stage
  that `needs` exactly one stage, and is the only stage that needs it,
  is given that stage's workspace instead, with what it left there when
  it ran on the same runner. The build's directory goes when the build
  ends ([Stages](jobs.md#stages)).
- No files of the server's: one that needs the repo clones it (from
  `KIPP_REPO` and `KIPP_COMMIT`), and artifacts of earlier stages come
  through `artifacts_from`.
- A `file` secret of its job is written by the runner, under a directory
  of its own in the machine's temporary directory (outside the
  workspace), and removed when the stage ends; a runner that starts
  removes what one that died left.
- Its `junit` and metrics files are read on the runner and sent back, and
  its `KIPP_METRICS` is written there. Its artifacts are sent as a tar
  when its command ends ([Artifacts](builds.md#artifacts)).
- Its caches go through `serve --runner-url` ([Cache](builds.md#cache)).

## The server's flags

| Flag | Does |
|---|---|
| `--executors N` | The built-in runner's limit: stages the server runs itself at once, each build's prepare counted while it runs (default 4), until one is set on the Runners page. `0` runs none: a stage that names no `runs_on` goes where `--default-runs-on` says, or fails. Hooks and the clone of a `source` job still run on the server, four builds' prepares at once; a hook's variables are the server's, which a repo's file and a stage's `KIPP_ENV` add to and never change ([Hooks](jobs.md#hooks)). |
| `--default-runs-on <labels>` | Where a stage with no `runs_on` goes on a server with `--executors 0`. |
| `--runner-env <names>` | The server's variables, by exact name, that a stage on a runner is also given. |
| `--runner-url <url>` | The URL a container's runner dials (default `--base-url`), and where a stage on a runner reaches the cache. |
| `--runner-listen <addr>` | A second listener that serves `/api/v1/runner/` and `/api/v1/cache/` and nothing else; `/api/v1/runner/` is then not on `--listen`. |
| `--ssh-key <file>` | The key for `ssh://` engines that name none, or `secret:<NAME>` for a file secret. |

### Each runner has its own limit

The server's own executors are the **built-in runner**, one runner among
the others: `--executors` is its limit, as `--executors` of `kipp runner
add` is a standing runner's and `--max` an engine's. No limit counts builds
across them, so a stage waits only for a free executor on a place that
matches it.

A build's prepare (the clone, or the merge of a pull request, on the
server) holds one of the built-in runner's executors while it runs, so
clones stay within the server's own capacity: a build whose prepare finds
every one taken waits in the queue (`waiting for a free executor`). Each
stage the server runs holds one too. A stage on a runner or an engine
holds nothing of the server's, and a build whose stages all wait to be
placed holds nothing either; it still holds its job's place among the
running builds and its locks. A stage that waits for one of its own
`locks` holds no executor or place either: it takes its locks first, and
only then waits for an executor or a place. A started build's stage that
waits for the built-in runner gets the first executor to free, before a
build queued later.

The built-in runner's limit is changed on the Runners page, or with
`kipp runner set built-in --executors N` (a running server takes that at
its next reload). It takes effect at once, and is kept in the data
directory: from then on it, not `--executors`, is the limit, across
restarts, and the server's log says so at start when the two differ.
Until it is set, `--executors` is the limit. It is at least 1: a server
that runs no stage itself is one started with `--executors 0`, which no
stored limit overrides, and its page has nothing to change.

`--builds`, a limit of builds across every runner, is gone: `kipp serve`
refuses it, naming `--executors` and the runners' limits.

The queue's heading tells an admin each runner's load, the built-in
runner first: `built-in 1/8`, then `build-1 1/2` and `docker-1 0/3`, a
middle dot between them. An offline or disabled one says so instead of a
count, and a limit of 0 reads `no limit`.
`GET /api/v1/queue` carries the same as `runners`.

## Security

- The stage's environment, secrets included, travels on the runner's
  connection: give it TLS, as the web UI has, anywhere but a network of
  your own. `--runner-listen` is for a server whose proxy should not carry
  runners.
- A stage on a standing runner runs as the runner's user, so it can read
  the runner's token (from `/proc`, whatever the stage's environment says)
  and with it claim any stage later placed on that runner, with that
  stage's secrets. Put on one standing runner only jobs that may see each
  other's secrets, and give the token in `KIPP_RUNNER_TOKEN` or on stdin.
- A container's token is good for its own build alone. A stage in a
  container runs beside its runner and can write what the runner sends, so
  the server checks every upload from a runner as it would an
  untrusted one.
