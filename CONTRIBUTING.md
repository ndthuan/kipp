# Contributing

Thank you for wanting to help. Before a large change, open an issue to
talk about it first.

[AGENTS.md](AGENTS.md) is the guide for anyone who changes kipp, people
and coding agents alike: the layout, the rules for tests, the style, and
which surfaces others depend on.

## Running it locally

You need Go (the version in `go.mod` or newer), git and a POSIX shell;
node for the page scripts' tests, and shellcheck for the scripts', are
used when they are there.

    make build                  # bin/kipp
    make quality                # the gate
    make help                   # every target

`bin/kipp serve --data ./data --jobs ./examples/jobs` starts a server on
`http://127.0.0.1:8085`; the README's [Quick start](README.md#quick-start) makes its first user.
`scripts/smoke.sh bin bin/kipp` starts a throwaway server and runs a job on
it, and `scripts/smoke.sh image <ref>` does the same with an image built
from the Dockerfile.

## Commit messages

Write them in English: a subject of at most 80 characters, and if there is
a body, an empty second line before it. Commit under your own name and
email.

## Pull requests

- One change per pull request, with a test that failed before it.
- Coverage does not fall: CI fails a pull request whose total coverage is
  more than 0.1 points below `main`'s, and lists what moved per package.
- CI is the check: a pull request is accepted only when it is green, and
  there is no required local pre-push run. CI runs its Go part on Linux and
  macOS and the page scripts' tests once on Linux, at the same time, and
  smoke-runs the archives and the container image built from it.
- An accepted pull request is applied to `main` by a maintainer, who then
  closes it with a comment naming the commit that carries it; that commit
  credits you with a `Co-authored-by` line.
- A change to a public surface (HTTP, the command line, the job file, the
  log lines deploy scripts read, the database) says so, and adds a line
  to `## Unreleased` in `CHANGELOG.md`.
- Security problems go through [SECURITY.md](SECURITY.md), not a pull
  request.
