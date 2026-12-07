# Job files

A job is one YAML file, `<name>.yml`, in the jobs directory the server
is started with (`kipp serve --jobs <dir>`), or the same YAML created or
changed through kipp and kept in its database
([Changing jobs through kipp](#changing-jobs-through-kipp)). This page is
the reference for that file.

- [The file](#the-file)
- [An example](#an-example)
- [Params](#params)
- [Triggers](#triggers)
- [Concurrency, locks, timeout and retention](#concurrency-locks-timeout-and-retention)
- [Stages](#stages)
- [Conditions: when](#conditions-when)
- [How a stage ends](#how-a-stage-ends)
- [Hooks](#hooks)
- [Stages from a repo: source](#stages-from-a-repo-source)
- [Variables](#variables)
- [The variables kipp sets](#the-variables-kipp-sets)
- [Secrets in a stage](#secrets-in-a-stage)
- [The build's token: permissions](#the-builds-token-permissions)
- [Reloading](#reloading)
- [Changing jobs through kipp](#changing-jobs-through-kipp)
  - [Job policy](#job-policy)

Two more kinds of job have pages of their own:
[multibranch jobs](multibranch.md), which build every branch and pull
request of a repo, and [organization folders](organization-folders.md),
which build every repo of a GitHub user or organization.

## The file

- The file is called `<name>.yml`, where `<name>` is the job's `name`:
  lower-case letters, digits, `.`, `-` and `_`. A file that ends in
  `.yaml` is an error, so that it is not silently ignored.
- `name` is required, and exactly one of `stages`, `source`
  ([below](#stages-from-a-repo-source)), `multibranch` and `owner`.
- An unknown key is an error. So is a file with more than one YAML
  document in it.
- `_vars.yml` at the top of the directory is no job: it holds variables
  for many jobs ([Variables](#variables)). Subdirectories and files that
  do not end in `.yml` are ignored.
- One bad file refuses the whole directory: `kipp check <dir>` lists
  every error without starting anything, and a running server that is
  asked to reload keeps the jobs it had.

## An example

```yaml
name: site-smoke              # lower-case letters, digits, . - _
group: site                   # the job list groups jobs by it
description: Smoke tests of the site.
disabled: false               # true: no trigger starts it and nobody can build it
params:                       # each is an environment variable of every stage
  TIER: {type: choice, options: [quick, full], default: quick}
  DRY_RUN: {type: bool, default: true}
  TARGET: {default: staging}  # type string: one line
  SECONDS:
    description: "Seconds to run for, 30 to 300. Empty is 120."
  NOTES: {type: text}         # any number of lines
timezone: Europe/Paris        # the zone the cron is read in; default the server's
triggers:
  cron: "H 3 * * *"
  webhook: {repo: acme/site, branches: [main, "release-*"]}
  after: [site-build]         # runs when that job succeeds or ends unstable
concurrency: queue            # queue (default), drop, parallel or supersede
locks: [checkout]             # no two builds holding the same lock run together
timeout: 2h
keep: {builds: 50, days: 30}  # either or both; default is 100 builds
env: {FOO: bar}               # plain values, not secrets
secrets: [CHAT_TOKEN]         # set with kipp secret set, masked in the logs
workdir: /srv/site            # default: the build's own workspace
metrics:                      # see metrics.md
  store: site
stages:
  lint: {run: make lint}
  unit:
    env: {GOFLAGS: -count=1}  # this stage's alone
    run: make test
    junit: "reports/*.xml"
    tests_failed: unstable
    artifacts: {paths: ["coverage/*", report.html], max_size: 200MB}
  smoke: {needs: [lint, unit], run: make smoke TIER=$TIER, retries: 2}
  linux: {runs_on: linux, image: "golang:1.27", workdir: src, run: go test ./...}
  deploy:
    needs: [smoke]
    artifacts_from: [unit]    # unit's files, under $KIPP_WORKSPACE/.kipp/artifacts/unit/
    when: {default_branch: true, params: {DRY_RUN: [false]}}
    locks: [production]       # held while this stage runs, not the whole build
    run: ./deploy.sh
  cleanup: {needs: [deploy], when: {needs_status: always}, run: ./cleanup.sh}
on_failure: {run: ./notify.sh}
on_success: {run: ./notify.sh}
```

[`examples/jobs/`](../examples/jobs) has more, each read by `kipp check`.

![The job list: the jobs of a group, each with its last build, its recent builds as dots, its schedule and next run](screenshots/job-list.png)

![A job's page: its group and name, its description, its schedule and next build, the metrics store it reports into, Build and Disable buttons, and its builds with status, trigger, start time and duration](screenshots/job.png)

The top-level keys:

| Key | What it is |
|---|---|
| `name` | The job's name, the file's name without `.yml`. Required. |
| `group` | A name the job list groups jobs by, and a secret's or a variable's scope can name. |
| `description` | A line shown on the job's page. |
| `disabled` | `true` keeps the job, its history and its file, and takes it out of use. |
| `params` | Build parameters ([Params](#params)). |
| `side_builds` | `{params: {<param>: [<values>]}}`: a build whose params hold for it starts no `after` job and, in a [multibranch job](multibranch.md#side-builds), posts no commit status. |
| `timezone` | The IANA zone the cron is read in. |
| `triggers` | `cron`, `webhook` and `after` ([Triggers](#triggers)). |
| `concurrency` | `queue` (default), `drop`, `parallel` or `supersede`. |
| `locks` | Names of locks a build holds while it runs. |
| `stage_locks` | With `source`, `multibranch` or `owner`: the locks a stage of the stages file in the repo may take ([locks](#concurrency-locks-timeout-and-retention)). |
| `timeout` | How long a build may run, a duration like `30m` or `2h`. None is no limit. |
| `keep` | `{builds, days}`: how many builds, and for how long, are kept. |
| `env` | Plain variables for every stage ([Variables](#variables)). |
| `secrets` | Names of secrets the stages are given ([Secrets in a stage](#secrets-in-a-stage)). |
| `workdir` | Where the stages run: a directory of the machine, or with `source` a path inside the clone. Default the build's workspace. |
| `stages` | The stages ([Stages](#stages)). |
| `source` | Read the stages from a file in a repo instead ([source](#stages-from-a-repo-source)). |
| `multibranch` | Build a repo's branches and pull requests ([Multibranch jobs](multibranch.md)). |
| `owner` | Build every repo of a GitHub owner ([Organization folders](organization-folders.md)). |
| `on_success`, `on_failure` | Hooks run once the build has ended ([Hooks](#hooks)). |
| `metrics` | The store the builds' numbers go to, and what it remembers ([Metrics](metrics.md)). |
| `cache_writes_default` | `true` lets every build write the cache's `default` namespace ([Cache](builds.md#cache)). |
| `rerun_on_restart` | `true` says stopping a build of this job midway and running it again from the start is safe, e.g. a job that waits for a pull request: a safe restart does not wait for it, and runs it again after the start ([Restarting without losing builds](operations.md#restarting-without-losing-builds)). Default `false`; the children of a multibranch job or an owner job have their parent's. |

## Params

Each param is an environment variable of every stage, with the value the
build was started with, or its default.

| `type` | Value |
|---|---|
| `string` (the default) | One line. |
| `text` | Any number of lines. |
| `bool` | `true` or `false`; the default must be one of them. |
| `choice` | One of `options`; a `default` must be one of them. |

`default` is the value when none is given, and `description` is what the
build form says under the name: what to type, and what an empty field
means. A param's name is one a shell takes; it may not be `csrf` (the
build form's own field), start with `KIPP_`, be `CI`, or be the name of a
secret the job lists.

Params are fixed when a build is queued: a reload that changes a job's
params does not change the builds already waiting. Values are given with
`kipp run <job> -p KEY=VALUE` (or `--param-file KEY=FILE` for a value
that is a whole file), in the body of `POST /api/v1/jobs/<name>/builds`,
or on the job's Build form.

## Triggers

### cron

Five fields, as cron has them, with Jenkins' `H`: a value hashed from the
job's name (`H`, `H/15`, `H(0-29)`), so that jobs with the same line do
not all start in the same minute. As in Jenkins, and unlike cron, when
both day fields are restricted both must match.

A cron is read in a time zone: the job's `timezone`, else the server's
`--timezone`, else the host's (`TZ`, or the zone `/etc/localtime` links
to). A zone is an IANA name (`Europe/Paris`, `America/New_York`, `UTC`);
`Local`, an offset like `+07:00`, and a `timezone` on a job without a
cron are refused. A time the clocks skip (02:30 on the night they go
forward) fires once, at the first minute after the skip; a time they
repeat fires the first time only. The job's page shows the next build in
that zone, and `GET /api/v1/jobs/<name>` says the zone in `timezone`.

### webhook

```yaml
triggers:
  webhook: {repo: acme/site, branches: [main, "release-*"]}
  # or a pushed tag, for a release:
  # webhook: {repo: acme/site, tags: ["v*"]}
```

A push to GitHub starts a build. `repo` is `owner/name`. The webhook to
add on GitHub is:

- Payload URL: `<base-url>/api/v1/hooks/github/<job>`
- Content type: `application/json`
- Secret: the value of the kipp secret `GITHUB_WEBHOOK_<JOB>`, the job's
  name in upper case with `-` and `.` as `_` (`site-smoke` reads
  `GITHUB_WEBHOOK_SITE_SMOKE`). Set it with
  `kipp secret set GITHUB_WEBHOOK_SITE_SMOKE --data <dir>` or on the
  Secrets page.
- Events: the push event.

The Server page lists each webhook's payload URL and whether its secret
is set.

`branches` lists the branches a push builds: each an exact name or a
pattern as Go's `path.Match` reads it, where `*` matches within one part
of the name and stops at a slash: `branches: [main, "APP-*",
"epic/APP-*"]` builds `APP-12-fix` and `epic/APP-3-big` but not
`feature/APP-1-x`. A pattern `path.Match` cannot read is an error. With
no `branches` every branch builds, unless the job has `tags`. A push that
deletes a branch builds nothing.

`tags` says which tags' push builds, by the [tag filter](#tag-filters)
every tag-building job shares: a list (`tags: ["v*"]` builds `v1.2.0`;
`release/*` does not build `release/a/b`), or `{include: [...], exclude:
[...]}` where an exclude wins. With no `tags` an ordinary job builds no
tag. Publishing a GitHub release pushes its tag, so this is
how a release deploys: `branches: [main]` in one job for staging and
`tags: ["v*"]` in another for production, or both keys in one job and
`when: {branches: [main]}` and `when: {tags: ["v*"]}` on its stages. A job
with `tags` and no `branches` builds no branch; a branch push never
matches `tags` and a tag push never matches `branches`. A push that
deletes a tag builds nothing, nor does a ref that is neither a branch nor
a tag.

The build's `KIPP_COMMIT` is the commit the push names. For an annotated
tag GitHub's `after` is the tag object, so kipp takes the push's
`head_commit.id`, which GitHub sets to the tagged commit, and `after`
only when the push has none (a stage that needs the commit then reads
`git rev-parse "$KIPP_COMMIT^{commit}"`).

Each delivery is built once: its `X-GitHub-Delivery` id and a SHA-256 of
the job's name and the body are kept for 30 days, and either one again is
answered 409, GitHub's Redeliver button included. To build that commit
again, use Build again on the build's page ([Builds](builds.md#building-again)).
A delivery kipp answered 503 (busy or quiet), 500, 408 or 401 was not kept,
and its id is forgotten, so it may be sent again. One that arrives while the server is quiet before a restart is kept
and answered 202, and built when quiet ends
([Restarting](operations.md#restarting-without-losing-builds)). What the endpoint does with an unsigned or oversized
request is in [Security](accounts.md#security).

A webhook build does not clone anything by itself: a `stages` job's
stages check the commit out themselves (from `KIPP_REPO` and
`KIPP_COMMIT`), and a `source` job clones it ([source](#stages-from-a-repo-source)).

### Tag filters

Every key that says which pushed tags build reads the same way:
`triggers.webhook.tags` of a job, `multibranch.tags` of a
[multibranch job](multibranch.md#tags) and `owner.tags` of an
[owner job](organization-folders.md).

```yaml
tags: ["v*"]                                  # a list: the include alone
tags: {include: ["v*"], exclude: ["*-rc*"]}   # v1.2.0 builds, v1.2.0-rc1 does not
tags: {exclude: ["nightly-*"]}                # every tag but these
tags: {include: ["v*"], keep: {builds: 2, days: 1}}   # multibranch and owner jobs only
tags: true                                    # every tag
tags: false                                   # no tag
```

Each pattern is a name or a pattern Go's `path.Match` reads, as for
`branches`. A tag builds when some `include` pattern matches it (every
tag when there is no `include`) and no `exclude` pattern does: an
exclude wins. An empty list, like `false`, builds no tag; an empty
`include`, a key other than the two, and a pattern `path.Match` cannot
read are refused. With no `tags` key an ordinary job builds no tag, and a
multibranch or owner job builds every tag. `keep`, the retention of tag
builds ([Keeping tag builds](multibranch.md#keeping-tag-builds)), is a
multibranch or owner job's alone; under `triggers.webhook.tags` it is
refused, and the job's own `keep` holds its tag builds.

### after

`after: [site-build]` starts a build when a build of `site-build` ends
`success` or `unstable`. Every job named must exist, a job cannot run
after itself, and a loop among jobs is refused. The build gets
`KIPP_UPSTREAM_BUILD` (`job#number`), `KIPP_UPSTREAM_STATUS`, so that
it can refuse an unstable upstream, `KIPP_UPSTREAM_COMMIT`, the
commit the upstream build built (empty when it built none), so that a
deploy needs no API call to learn what to deploy, and `KIPP_UPSTREAM_TAG`,
the tag the upstream build was pushed for (empty for a branch's build).

A name in `after` may also be a [multibranch job](multibranch.md) or a
repo of an [owner job](organization-folders.md), `<owner job>.<repo>`
(`after: [acme.site]`): either fires when the build of its default
branch's child, or of a pushed tag ([tags](multibranch.md#tags)), ends
`success` or `unstable`, and never for another branch or a pull request.
`KIPP_UPSTREAM_BUILD` then names that child's build (`acme.site.main#46`,
`acme.site.tags#3`), and `KIPP_UPSTREAM_TAG` is the tag for a tag's build
and empty for the default branch's, so a job that wants one kind alone
tests it (`[ -n "$KIPP_UPSTREAM_TAG" ] || exit 0`). A repo the owner job has not indexed yet is
accepted, and the job runs after it once a scan or a webhook has indexed
it. A name that can never fire is refused, with the name to use: a
branch or a pull request (`acme.site.main`, `site.pr-12`) and the owner
job itself (`acme`).

A side build ([side_builds](multibranch.md#side-builds)) of the job, or of
its default branch's child, starts no job that runs after it.

### By hand

A user with `build` on the job starts one from the job's page (with a
form for its params), with `kipp run <job>`, or with
`POST /api/v1/jobs/<name>/builds`. Its trigger is `web` or `api`.

## Concurrency, locks, timeout and retention

- `concurrency: queue` (the default) runs a job's builds one after
  another, and drops a cron trigger while one is already waiting. `drop`
  drops every trigger while the job has a build queued or running.
  `parallel` runs them side by side. `supersede` queues like `queue`, and
  each new build cancels the builds of the same job and the same ref,
  queued or running: the same branch for a branch push, the same tag for a
  tag push, and for a build with no ref (cron, by hand, API) the other
  no-ref builds. A running one is cancelled as a by-hand cancel is (its
  stage processes are stopped, its hooks run) and ends `cancelled`. A push
  to `main` never cancels a tag build, nor one branch's build another's, and
  a `rebuild_on_base` build is the same ref as the pull request build it
  rebuilds. The job's activity says which build took their place. On a
  multibranch child that posts commit statuses, a build superseded by one of
  the same commit posts nothing more (GitHub has no cancelled state, and its
  `error` could land over the replacement's `pending`): the replacement posts
  `pending` as soon as it is queued and then its own verdict. One superseded
  by a build of another commit posts `error`, as a by-hand cancel does. It fits a
  check, whose newest run of a ref makes the older ones pointless; a job
  that changes a live system, such as a deploy, uses `queue` so that no run
  is cut midway.
- `locks` are names shared across jobs: no two builds holding the same
  lock run at once, whatever their jobs. A build waits for its locks
  before it starts, and holds them until its hooks have ended.
- A stage's `locks` are the same names, held only while that stage runs:
  a deploy that locks `production` in its `deploy` stage leaves the lock
  free while its build and tests run. Job locks and stage locks exclude
  each other: a stage waits while another build holds the name as a job
  lock or another stage holds it, and a queued build waits while a stage
  holds it. A stage takes all its locks at once, just before it runs and
  before it is given an executor or a place on a runner or an engine;
  while it waits it holds none of them, nor an executor, and reads
  `waiting` on the build's page, naming the lock and the build that holds
  it. It gives them back as it ends, however it ends (cancelled and timed
  out too), before the stages that need it start. A stage that names a
  lock its build holds as a job lock has it already; two stages of one
  build that name one lock take turns. A started build's stage that waits
  for a lock takes it before a queued build that wants it. Cancelling the
  build ends the wait at once.
- Two builds could each hold a job lock the other's stage waits for, and
  neither would end: the stage whose wait would close that circle fails
  at once, saying which build holds its lock, and the other build goes
  on once the failed one has ended.
- A stage in a stages file of a repo (a `source` job's file, a multibranch
  job's `.kipp.yml`) may take only the locks its job names in
  `stage_locks`; a build whose file names another fails before any stage
  runs, naming the stage and the lock. Without it, whoever pushes a branch
  could hold back what the job's owner deploys under that lock. A stage of
  the job file itself takes any lock. A job lock is no grant: a name in
  `locks` and not in `stage_locks` is refused in the file.
- `timeout` ends a build that runs longer as `timeout`. Without it a
  build may run for ever.
- `keep: {builds, days}` removes a job's oldest ended builds, with their
  logs, artifacts, test results and metrics history, beyond the newest
  `builds` (default 100) or older than `days`. A build kept on its page
  ([Keeping a build](builds.md#keeping-a-build)) is never removed and
  does not count toward `builds`. The tag builds of a multibranch or owner
  job with `tags.keep` are held by that instead
  ([Keeping tag builds](multibranch.md#keeping-tag-builds)). The sweep
  runs daily at 03:30 in the server's zone, and after each build. The
  daily sweep also holds each job's activity to its newest 1,000 lines.
- `disabled: true` ignores cron, webhook and `after`, refuses a build
  asked for by hand, and fails a build that was queued when a reload
  disabled the job.
- A job whose file is removed keeps its builds and logs, to read: its
  `keep` goes with its file, and from then on each build of it is kept
  for 7 days from when it was queued, and no more than the newest 100.
  The 7 days do not start when the file is removed: a build queued more
  than 7 days before goes at the next daily sweep. A jobs directory that
  is empty by mistake (a volume not mounted) looks the same as every job
  removed, so the sweep removes nothing of the jobs without a file when
  the job set is empty, or when more of them have builds to lose than
  the job set has jobs: it logs `retention sweep` as an error that says
  so, every day until the job set holds at least as many jobs again or
  an admin removes those jobs' builds with Remove now
  ([Recommendations](operations.md#recommendations)). The jobs that have a
  file are swept by their `keep` all the same. The activity of a job
  without a file goes with its last build.
  An admin finds such a job, and a job deleted through kipp, in Deleted
  jobs, in the user menu; anyone who may view it keeps its page by address.

## Stages

`stages` is a map of stage name to stage, in the order written. A stage
name is lower-case letters, digits, `.`, `-` and `_`, and may not be
`prepare`, `clone` or `hooks`, which are the build's own logs.

| Key | What it is |
|---|---|
| `run` | The shell command, run as `<shell> -c <run>` (`serve --shell`, default `sh`). Required. |
| `needs` | Stages that must end first. |
| `when` | The condition the stage runs under ([Conditions](#conditions-when)). |
| `env` | Variables of this stage alone. |
| `workdir` | A path inside the build's directory, made if it is not there. |
| `junit` | A glob of JUnit XML files, read once the command exits ([Test results](builds.md#test-results)). |
| `tests_failed` | `unstable` or `failed`: how a stage ends when its JUnit files hold a failed case, or cannot be read. |
| `unstable_exit` | Exit codes that end the stage `unstable` instead of `failed`. |
| `retries` | How many more times to run a failing command, 0 to 10. |
| `artifacts` | Files kept with the build ([Artifacts](builds.md#artifacts)). |
| `artifacts_from` | Stages whose artifacts are put in this stage's workspace. |
| `cache_scopes`, `cache` | The keyed caches the stage reaches ([Cache](builds.md#cache)). |
| `metrics` | Numbers the stage reports, and guards on them ([Metrics](metrics.md)). |
| `runs_on` | Labels of the runner or engine the stage runs on ([Runners and engines](runners.md)). |
| `fallback_runs_on` | With `runs_on`, the labels the stage runs on instead when no place that carries its `runs_on` is online and enabled ([Fallback](runners.md#fallback-fallback_runs_on)). |
| `image` | With `runs_on`, the image of the container the stage runs in. |
| `reuse` | Ends the stage `success` without running it when a green run of the same tree exists ([Reusing a green run](#reusing-a-green-run-reuse-and-fingerprint)). |
| `locks` | Locks held while the stage runs, taken all at once before it starts ([locks](#concurrency-locks-timeout-and-retention)). In a stages file of a repo, only those the job's `stage_locks` names. |
| `problems` | `match:` regular expressions of lines the build's page marks as problems, and `builtin: false` to turn off its rules that read a line's words ([Problems in a log](builds.md#problems-in-a-log)). |

- Stages form a DAG through `needs`. Those that are ready run at once, up
  to the server's `--executors` (and a runner's executors). A stage is
  kipp's step: there is no level of steps inside one.
- All stages of a build that run on the server share one workspace,
  `$KIPP_WORKSPACE`, removed when the build ends. On a runner, or in a
  container, the build has a directory, removed when the build ends, and
  each stage a workspace inside it named after the stage: two stages of
  one build that run there at once never share one. A stage that `needs`
  exactly one stage, and is the only stage that needs it, carries on in
  that stage's workspace instead, so a line of stages (a checkout, then a
  deploy from it) finds what the one before it left when both land on the
  same runner. Stages may land on different runners, so what a stage
  must have from another comes through `artifacts_from`.
- A stage's `workdir` is a path inside the directory its build runs in
  (the job's `workdir`, or the workspace; on a runner, the stage's
  workspace there). One that leads out of it is refused.
- A stage is over when its command exits. What it left running in the
  background is killed 2 seconds later; a daemon a stage means to leave
  running must detach itself (`setsid`).
- `runs_on` sends a stage to a runner: a label, or a list of them
  (`[linux, arm64]`), each lower-case letters, digits, `.`, `-` and `_`.
  With `image` it runs in a container of that image on a Docker engine
  that carries the labels; without, on a standing runner that carries
  them. An `image` without `runs_on` is refused.

## Conditions: when

`when` is the condition a stage runs under, like `if:` in a GitHub
workflow. Every key given must hold:

```yaml
when:
  default_branch: true        # true: the repo's default branch; false: any other
  branches: ["release-*"]     # the pushed branch, names or path.Match patterns
  tags: ["v*"]                # the pushed tag (KIPP_TAG), names or patterns
  target_branches: [main]     # a pull request's base branch (KIPP_BASE_BRANCH)
  triggers: [webhook, cron]   # KIPP_TRIGGER is one of these
  params: {TIER: [full]}      # each named param's value is one of those listed
  needs_status: failure       # success (default), failure or always
```

A stage whose condition does not hold is skipped before anything runs,
and so is every stage that needs it under `success`. A skipped stage
fails nothing, so one job can check every branch and deploy only the
default one ([`examples/jobs/app-flow.yml`](../examples/jobs/app-flow.yml)).

- `default_branch` reads the default branch the push names
  (`repository.default_branch`, kept with the build as
  `KIPP_DEFAULT_BRANCH`). A build not started by a push (cron, api, web,
  after) counts as on the default branch and has no pushed branch, so
  `branches` never holds for it. A build of a pushed tag has no branch:
  `branches` never holds for it, `tags` holds for nothing else, and it is
  not on the default branch.
- `target_branches` holds only for a pull request's build
  ([Multibranch jobs](multibranch.md)).
- `triggers` names `cron`, `api`, `web`, `webhook`, `after` or `scan`.
- `params` names params of the job, each with the values it runs for; a
  bool param is `true` or `false`, and a param's default counts as its
  value. A name that is not a param of the job, a value a choice param
  does not offer and an empty list are refused.
- `needs_status` says how the stages a stage needs must have ended for it
  to run, like `if: failure()` and `if: always()` in a GitHub workflow:
  `success` (the default) once every need succeeded or ended unstable;
  `failure` once every need has ended and at least one failed, or was
  skipped because a stage before it failed; `always` once every need has
  ended, however. A stage skipped because its own `when` did not hold
  neither failed nor succeeded: `always` runs after it, `failure` does
  not. A cancel or the job's timeout still starts nothing new, `always`
  included. A stage that runs after a failure ends as it ran, and a green
  one does not make a failed build green
  ([`examples/jobs/app-e2e.yml`](../examples/jobs/app-e2e.yml) tears down
  a test environment however its tests ended). `needs_status` on a stage
  with no `needs` is refused.

Refused as well: `when` with no key, a pattern `path.Match` cannot read,
a trigger kipp does not have, `branches` or `tags` with `triggers` that
leave out `webhook`, and `branches` with `tags` (a push is to a branch or
of a tag, never both). There is no condition on the paths a push changed:
GitHub's push event lists the files of 20 commits at most.

## How a stage ends

A stage ends `success` when its command exits 0 and `failed` otherwise,
unless one of these says more:

- `unstable_exit: [4]` lists exit codes (1 to 255) that end the stage
  `unstable` instead: it ran to its end and has something to report that
  is no reason to stop.
- `tests_failed: unstable` or `failed` (needs `junit`) ends a stage that
  would end `success` or `unstable` as it says when its JUnit files hold
  at least one failed or errored case, or when one of them cannot be
  read, wherever the stage ran; the stage's log says so in one line. A
  stage that failed, was cancelled or timed out is unchanged.
- A metrics `guard` can end it `failed` or `unstable` ([Guards](metrics.md#guards)).
- `retries: 2` runs the command again, in the same workspace and
  directory with the same environment, up to that many more times while
  it exits with a code that would end the stage `failed`. Each later try
  starts with the log line `kipp: try 2 of 3`; the stage's exit code and
  status are the last try's. A cancel, the job's timeout and the server
  stopping start no other try, and a `tests_failed` or guard verdict is
  not retried. The build page says `success, 2 tries`, and the API's
  stage has `tries`. The clone and the hooks are not retried.

What needs an unstable stage runs as after a success. A build with an
unstable stage and no failed one ends `unstable`: `on_success` runs (with
`KIPP_STATUS=unstable`), `on_failure` does not, and the jobs that name it
in `triggers.after` are built. A failed stage, a cancel, the timeout and
a server that stops each win over it.

## Reusing a green run: reuse and fingerprint

A gate that already passed on a tree need not run again on the same tree.
A pull request is built as its head merged into its base
([Multibranch jobs](multibranch.md)), and a squash merge lands that same
tree on the base branch under another commit, so a deploy of the merged
commit can find its gate green in the pull request's build. The key is
the git **tree**, never the commit: a commit hash never survives a squash.

```yaml
name: site-staging
params:
  FULL_GATE: {type: bool}
fingerprint: ["go version", "node --version"]
stages:
  checkout: {run: 'git clone --quiet https://github.com/acme/site.git src && git -C src checkout --quiet "$KIPP_COMMIT"'}
  gate:
    needs: [checkout]
    workdir: src
    run: deploy/gate.sh
    reuse:
      from: [acme.site]          # jobs whose green runs count, each with the jobs under it
      stage: run                 # the stage that must have ended success there
      tree: $KIPP_WORKSPACE/src  # the git work tree the stage gates
      force: FULL_GATE           # a bool param; true runs the stage in full
  ship: {needs: [gate], workdir: src, run: deploy/ship.sh staging}
```

`fingerprint` is a job-level list of shell commands that name the tools a
build runs with. kipp runs each once while the build prepares, before any
clone, in the workspace with the build's environment (`_vars.yml`, the job's
`env`, its secrets and the `KIPP_*` variables), for 30 seconds at most, and
keeps what they printed on their standard output, joined by newlines, and its
SHA-256 with the build. Only the output counts, never the commands, so two
jobs that reach the same tool by different paths match when they print the
same thing (`PATH="$CI_HOST_PATH" go version` and `/opt/homebrew/bin/go
version`). A command that fails or takes too long fails the build in
`prepare` with a line that names it: a fingerprint that could not be taken
never matches. A toolchain upgrade on the machine changes the output, and the
gate runs again. A multibranch or owner job takes its `fingerprint` for every
child build, and `owner.repos.<name>.fingerprint` replaces it for one repo
([Organization folders](organization-folders.md)).

`reuse` on a stage, in a job file or a repo's stages file:

- `from` names jobs. A name stands for that job and every job whose name
  starts with it and a dot: `acme.site` is the repo's node and each of its
  branches and pull requests. Stages named `stage` count there. The stage's
  own job always counts too, by the stage's own name, so a deploy built again
  finds its own earlier green gate.
- `tree` is a git work tree, with `$VARS` expanded from the stage's
  environment, the `KIPP_ENV` of the stages it needs included; a relative
  path is inside the stage's directory. It is required in a job of its own
  stages, which kipp checks nothing out for. In a `source` job and a
  multibranch child it may be left out, and is then the checkout kipp made
  for the build. kipp reads that tree's hash the moment it checks a child or a
  `source` job out (for a pull request, the merge it made) and keeps it with
  the build, so every such build is a green run others can match.
- `force` names a bool param of the job.

Before the stage starts, kipp decides, and says in the stage's log:

1. `force` true: `<stage>: full run forced by <PARAM>`, and the stage runs.
2. Else it reads `git rev-parse HEAD^{tree}` in the work tree. No repo there,
   or one with any change (`git status --porcelain` not empty, kipp's own
   `.kipp` directory in the workspace aside), matches nothing:
   `<stage>: no git work tree at <dir>; running it` or
   `<stage>: the work tree at <dir> has changes; running it`.
3. A job without a `fingerprint` matches nothing:
   `<stage>: the job takes no fingerprint, so no green run can match; running it`.
4. It looks for the newest build still kept, in a job `from` names or in the
   stage's own, whose tree equals this one, whose fingerprint's SHA-256
   equals this build's, and whose stage ended `success` (not `unstable`, and
   not itself reused) on the same runner class: `local` for a stage on the
   server's machine, else the stage's sorted `runs_on` labels and its
   `image`. Found, the stage ends `success` without running, and its log is
   the one line `<stage> skipped: tree <12 hex> green in <job> #<n>`. Not
   found: `<stage>: no green run of tree <12 hex>; running it`.

A stage that runs ends as it ran, and when it ends `success` it is itself a
green run of the tree it read for a later build. A reused stage counts as
`success` for the stages that need it, has no exit code, takes no time and
writes nothing to `KIPP_ENV`. The build page says
`success, reused from <job> #<n>` with a link to that build, and the API's
and MCP's stage carry `reused: {job, number, stage}`. Only the stage with
`reuse` is skipped; every other stage of the build runs as before. A build
in a job without a `fingerprint` is never matched, whether or not it ran
the stage: no fingerprint is not an empty one.

Refused by `kipp check`: `reuse` without `from` or without `stage`, a `stage`
or a `from` that is not a name, a `force` that names no param of the job or
one that is not `bool`, `reuse` with `retries`, `junit`, `metrics` or
`artifacts` (a skipped stage produces none of them), `tree` on a stage with
`runs_on` (the tree is read on the server's machine), `tree` left out in a
job of its own stages, and a `fingerprint` that is not a list of one or more
commands, each a string.

## Hooks

`on_success` and `on_failure` each take a `run`. The hook runs once the
build's status is final, in the build's directory, for 5 minutes at most,
with the variables below and `KIPP_STATUS`. It takes none of the
executors, so a slow one keeps no other build waiting; the job's `locks`
and its place under `concurrency` are held until it ends. Its output is
the build's `hooks` log.

A hook always runs on the server, also when every stage runs on a runner
or in a container, so its variables are the server's first: `serve
--pass-env`, `_vars.yml`, the job file's `env:`, the params, the secrets
and what kipp sets. The `env:` of a stages file and what the stages wrote
to `KIPP_ENV` add names to those and never change one of them, and a name
that steers the hook's shell or the programs it starts is not taken from
them at all: `PATH`, `HOME`, `SHELL`, `ENV`, `IFS`, `CDPATH`, `PS4`,
`SHELLOPTS`, `GLOBIGNORE`, `TMPDIR`, `JAVA_TOOL_OPTIONS`, `_JAVA_OPTIONS`,
a name ending in `_PROXY` in either case, and a name starting with `LD_`,
`DYLD_`, `BASH`, `GIT_`, `SSH_`, `SSL_`, `CURL_`, `XDG_`, `PYTHON`,
`PERL`, `RUBY` or `NODE_`. A stage is given all of them as before.

[`examples/hooks/`](../examples/hooks) has hooks that tell Slack, Telegram
or ntfy, each reading its token from a secret.

## Stages from a repo: source

```yaml
name: site
source: {repo: acme/site, ref: main, path: ci/stages.yml}
secrets: [DEPLOY_KEY]
```

instead of `stages` clones the repo into the workspace and reads the
stages from that file, a file with `stages:` and an optional `env:` and
nothing else. `ref` defaults to `main`. A webhook build checks out the
pushed commit, and every build records the commit it cloned
(`built_commit` in `GET /api/v1/builds/<id>`, and `KIPP_COMMIT`). The
clone's output is the build's `clone` log.

- With `source`, `workdir` is a path inside the clone
  (`workdir: services/api`); one that leads out of it is refused.
- The stages in the file are checked against the job's params when the
  build reads them, and a build whose file names a param the job lacks
  fails before any stage runs; so does one whose stage takes a lock the
  job's `stage_locks` does not name.
- git is never asked for a password: a private repo needs an ssh URL, or
  a credential helper in the server's environment. The clone has the
  server's whole environment, whatever `--pass-env` says. A user and
  password in the URL (`https://user:token@host/...`) are left out of the
  URL wherever kipp shows it, and masked in what git prints.
- Whoever can push to the repo runs commands on the server's machine,
  with the job's secrets.

## Variables

A name is given to a stage in these places, and the later of these wins,
so that one name set in several is the most specific's. From the lowest:

1. `serve --pass-env`, the server's own environment (by default `PATH`,
   `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LC_*`, `TZ` and `TMPDIR`);
   on a runner, the runner's own environment and `serve --runner-env`;
2. `_vars.yml`, `global`;
3. `_vars.yml`, `groups.<group>` (the job's `group`);
4. `_vars.yml`, `jobs.<pattern>`;
5. the job file's top-level `env:`;
6. the top-level `env:` of a stages file (a `source` job's file, or a
   multibranch job's `.kipp.yml`);
7. what the stages it needs wrote to their `KIPP_ENV` files (below);
8. the stage's own `env:`, in the job file or the stages file;
9. the job's params.

Secrets and the variables kipp sets follow, and nothing above overrides
them: a name starting with `KIPP_`, the name `CI` and the name of a
secret the job lists are refused wherever they are declared. All of it is
plain text, shown on the job's page to whoever may view it and never
masked: a value a stage must not show goes into a secret. Values are
literal; `${X}` is not expanded inside one.

### _vars.yml

A file at the top of the jobs directory, beside the job files, read with
them by `kipp check` and by a reload (a bad one fails the reload):

```yaml
global:
  REGISTRY: registry.example.com
groups:
  site:
    DEPLOY_HOST: staging.example.com
jobs:
  "site-*":                      # path.Match, against the job's name
    SMOKE_URL: https://staging.example.com
```

The keys are `global`, `groups` and `jobs`; an unknown key is an error. A
name is one a shell takes and a value is a string of one line or several.
A `jobs` pattern matches the job's name, then the name of the job file it
comes from (a multibranch child its parent's, a repo of an owner job its
owner job's). A job that two patterns both give one name is an error
naming both: for a job of a file, the reload and `kipp check` refuse it;
for a child or a repo, which exist only after a scan, its builds fail
before any stage with the two patterns in the `prepare` log. The same
holds for a variable of `jobs` that names a secret the job lists; one of
`global` or `groups` that does fails only that job's builds. A job's page
lists the variables the files give it, each with the entry it came from.

### Handing variables on: KIPP_ENV

A stage hands variables to the stages after it through `KIPP_ENV`, as
GitHub's `GITHUB_ENV` does. Every stage, on the server or on a runner,
gets `KIPP_ENV`, the path of an empty file of its own. It writes lines
`NAME=value`, or `NAME<<DELIM`, the lines of the value and a line that is
`DELIM` for a value of several lines; blank lines are ignored, and a name
written twice has its last value.

```yaml
stages:
  version:
    run: echo "TAG=$(git describe --tags)" >> "$KIPP_ENV"
  notes:
    needs: [version]
    run: |
      {
        echo "NOTES<<EOF"
        git log --oneline "$(git describe --tags --abbrev=0)..HEAD"
        echo "EOF"
      } >> "$KIPP_ENV"
  publish:
    needs: [notes]
    run: ./publish.sh "$TAG" "$NOTES"
```

- The file is read once the stage has ended `success` or `unstable`. What
  a stage that failed, was cancelled or timed out wrote is ignored; with
  `retries`, the file is emptied before every try.
- A stage's variables reach the stages that need it, directly or through
  others, and not the stages beside it; when two of them wrote one name,
  the one that ended later gives it. A hook is given those of every stage
  that ended, but for a name the server already gives it and a name that
  steers it ([Hooks](#hooks)).
- A name refused in `env:` (`KIPP_*`, `CI`, a secret the job lists), a
  param's name, and a line that is neither form are skipped, each with
  one line `kipp: KIPP_ENV <stage>: ...` in the log of the stage that
  wrote it; the stage's outcome does not change. A file over 64 KiB is
  refused whole.
- Values are not masked, except where one equals a secret.

## The variables kipp sets

The variables under Build, Where it runs (but `KIPP_RUNNER` and
`KIPP_BIN`), Git and History are set in every stage and in a hook, empty
when they have no value, so that a stage under `set -u` reads them; the
others are there where their line says. On a runner the values are the
same, but for the ones under Where it runs, which are the runner's.

- **Build**: `CI` (`true`), `KIPP_JOB`, `KIPP_BUILD` (the job's build
  number), `KIPP_BUILD_ID` (unique on the server), `KIPP_TRIGGER`
  (`cron`, `api` for the API and `kipp run`, `web` for the job's page,
  `webhook`, `after` or `scan`), `KIPP_STARTED_BY` (the user who started
  an `api` or `web` build; empty for the other triggers), `KIPP_URL` (the
  server's `--base-url`, or the address it listens on), `KIPP_BUILD_URL`
  and `KIPP_JOB_URL` (the build's page and the job's; empty without
  `--base-url`).
- **Where it runs**: `KIPP_WORKSPACE`, `KIPP_OS` and `KIPP_ARCH` (`linux`,
  `darwin`, `amd64`, `arm64`), `KIPP_RUNNER` (on a runner only: its name,
  `<engine>/<n>` for a container), `KIPP_BIN` (the path of kipp's own
  binary where the stage runs: the server's, the `kipp` a standing runner
  runs, or in a container the `kipp-runner` kipp put there), and
  `KIPP_TMP`: a directory of the stage's own, empty when it starts,
  outside every workspace, shared by its tries and removed when the stage
  ends however it ends. A hook has its own. `KIPP_FALLBACK` is `1` in a
  stage its `fallback_runs_on` placed, and not set otherwise.
- **Git**: `KIPP_REPO` (`owner/name`: a multibranch job's repo, else the
  repo of the job's `triggers.webhook`, for every build of that job),
  `KIPP_BRANCH` (the branch a webhook build's commit was pushed to, or a
  child's branch), `KIPP_DEFAULT_BRANCH` (the repo's default branch the
  push named), `KIPP_TAG` (the tag a webhook build was pushed for,
  `v1.2.0`; then `KIPP_BRANCH` is empty), `KIPP_REF` (`refs/heads/<branch>`,
  `refs/tags/<tag>`, or a pull request's `refs/pull/<n>/head`; empty when
  the build names none, and never read from a `source` job's `ref:`), and
  `KIPP_COMMIT`: the commit a push named (for a tag, the commit it names),
  else the commit the build checked out, which a `source` job and a
  multibranch child record in `built_commit`; empty for a build that
  cloned nothing and named no commit.
- **History**: `KIPP_PREVIOUS_COMMIT`, the commit of the job's latest
  earlier build that has one, and `KIPP_PREVIOUS_SUCCESSFUL_COMMIT`, the
  same among those that ended `success`; looked up when the build
  prepares, among the builds still kept. `KIPP_ATTEMPT` is `1` for the
  first run of a stage's command and `2`, `3`... as `retries` runs it
  again.
- **A pull request's build**: `KIPP_PR`, `KIPP_BASE_BRANCH`,
  `KIPP_BASE_COMMIT`, `KIPP_PR_TITLE`, `KIPP_PR_URL` and `KIPP_PR_AUTHOR`
  ([Multibranch jobs](multibranch.md#what-a-childs-stages-get)).
- **Upstream**: `KIPP_UPSTREAM_BUILD` (`job#number`),
  `KIPP_UPSTREAM_STATUS` (`success` or `unstable`),
  `KIPP_UPSTREAM_COMMIT` (the commit the upstream build built, empty when
  it built none) and `KIPP_UPSTREAM_TAG` (the tag it was pushed for, empty
  when it was not a tag's build) for a build started by `after`, recorded
  when the build is queued, so they hold after the upstream build is gone.
- **Of a stage**: `KIPP_STAGE`, `KIPP_ENV`, `KIPP_METRICS` for a stage
  that declares `metrics` ([Metrics](metrics.md)), `KIPP_CACHE_URL`,
  `KIPP_CACHE_TOKEN` and `KIPP_CACHE_SCOPE` for a stage with caches
  ([Cache](builds.md#cache)), and in a hook `KIPP_STATUS`. `KIPP_MARK` is
  kipp's own: a random value for each stage, not a secret, by which a
  server started after a crash knows the stage's processes.
- **The build's token**: `KIPP_TOKEN`, a token of the build that calls the
  server's API back within the job's `permissions:`
  ([below](#the-builds-token-permissions)); not set for `permissions:
  none`. It is set after every variable a job, a secret or a param gives,
  so those cannot replace it.

## Secrets in a stage

`secrets: [NAME, ...]` gives the job's stages and hooks those secrets.
A secret is set by an admin ([Secrets](accounts.md#secrets)) and has a
kind, which decides what a stage gets:

- `text` (the default): one line of 8 bytes to 64 KiB. The stage gets
  `NAME` with the value.
- `file`: any bytes, 1 byte to 1 MiB, such as a PEM key, a keystore or a
  service account's JSON. The stage gets `NAME`, the absolute path of a
  copy of the file that only its user reads, in a directory made for that
  stage (and for a hook, for that hook) outside the workspace. The copy is
  removed when the stage ends however it ends, and a server or a runner
  that starts again removes what a stage left when it died.
- `userpass`: a user and a password. The stage gets `NAME_USR`,
  `NAME_PSW` and `NAME` as `user:password`, which is what a basic-auth
  URL takes. The password and `NAME` are masked; the user is not. A job
  that lists `LOGIN` and also gives `LOGIN_USR` or `LOGIN_PSW` as an
  `env:` key, a param or a secret is refused when its build starts.

A secret's scopes decide which jobs may list it. A job that lists a
secret whose scopes do not reach it fails before its first stage, with
`kipp: secret NAME is not in scope for job JOB` in its `prepare` log.

Every value is masked as `***` in every log where it appears as it is,
byte for byte. A stage that prints it encoded, changed or a piece at a
time prints what it printed, so a stage that handles a secret should not
print it at all ([Masking](accounts.md#masking)).

## The build's token: permissions

Every build is given `KIPP_TOKEN`, next to `KIPP_URL`: a token of that
build, with which a stage calls the server's API as the `kipp` command does
(`kipp run`, `kipp ls`, ... read `KIPP_URL` and `KIPP_TOKEN` when no flag or
`--token` says otherwise), and `/mcp`. It is the way for a build to start
another job without a user's long-lived token stored as a secret.

- **By default** the token may `view` the build's own job, which by the
  rules of every grant covers a multibranch or owner job's children, and
  nothing else: any other job is 404 for it as for a user without the
  grant, `build` and `cancel` are 403.
- **`permissions:`** names more, per job, with kipp's own actions `view`,
  `build` and `cancel`, one or a list, or an alias: `read` is `view`,
  `write` is all three. `self` is the job the build belongs to (for a
  child, the child). `view` on `self` is always there.

  ```yaml
  permissions:
    self: [view, cancel]      # the build's own job
    app-e2e: [view, build]    # another job, by name
    app-deploy: read          # alias
  ```

  An unknown action or job is an error for `kipp check`. `permissions:
  none` is the one way to a build with no `KIPP_TOKEN` at all, for a job
  that runs code that should never reach the API.
- **A build never starts its own job**: `kipp check` refuses `build` or
  `write` on `self` or on the job's own name, and the API refuses it at run
  time (403 `forbidden`; for a child, its multibranch job too, which builds
  the default branch's child). A build another build started records
  `build <job>#<number>` as `started_by`, which is `KIPP_STARTED_BY` and
  what the build page shows.
- **Lifetime**: made when the build starts, held in memory and stored as a
  hash only, revoked when the build ends however it ends (success,
  failure, unstable, cancelled, lost), after its hook has run, and gone with the server: a stale
  one is 401. Every build has its own; its stages share it. Its value is
  masked in every log like a secret, and it starts with `kippb_` so that
  one found somewhere is told from a user's `kipp_`, a runner's `kippa_` and
  a cache's `kippc_`.
- **What it reaches**: the routes of `/api/v1` and `/mcp` that take a
  bearer token, as a principal that is never an admin, with exactly its
  grants. Never accounts, tokens, secrets, admin or server routes, the
  runner protocol or the cache (which has its own `KIPP_CACHE_TOKEN`). A
  stage on a runner gets the same `KIPP_TOKEN` and the `KIPP_URL` it gets
  today (`--base-url`); `--runner-listen` serves the runner protocol and
  the cache and no API, so the stage reaches the API at `--base-url`.
- **From a repo**: a `permissions:` in the stages file of a `source` job or
  a multibranch or owner job's `.kipp.yml` (anyone who can push may write
  it) is bounded by the ceiling the server's job file declares with
  `max_permissions:`, written like `permissions:`
  ([Multibranch jobs](multibranch.md#the-builds-token),
  [Organization folders](organization-folders.md#jobs)). A file that asks for
  more than the ceiling fails its build before the first stage, naming
  each permission over it and the job whose `max_permissions:` would have
  to allow it; nothing is cut back silently. For a `source` job the file's
  permissions add to the job's own. `max_permissions:` is refused on a job
  that reads no stages file from a repo, and `none` and `build` on `self`
  are not a ceiling.
- A job that lists a secret named `KIPP_TOKEN` gets a warning from `kipp
  check`: the build's token hides it.

## Reloading

`kipp reload`, `SIGHUP` to the server, or the button on the Server page
re-reads the directory. A directory with an error in it changes nothing:
the server keeps the jobs it had, and the error is on the Server page and
in the log ([Reload lines](operations.md#reload-lines)). A build already
queued keeps its params.
Each reload also reads the jobs kept in the database again, and works out
the conflicts below afresh.

## Changing jobs through kipp

An admin may create, change, delete and restore a job through the API
([Changing jobs](api.md#changing-jobs)), `kipp job`
([Commands](cli.md#kipp-job)) or the web UI ([In the browser](#in-the-browser)). `kipp serve --job-edits` says
what such a change does:

| Mode | A change through kipp | `--jobs` |
|---|---|---|
| `store` (the default) | Is kept in the database, over the job file of the same name if there is one. | Optional: a server with none serves only the jobs of its database. |
| `files` | Writes the job file first (to a temporary file, then renamed over it), and the file is the job. | Required, and writable: the server checks at start that it can create, rename and remove a file there, and refuses to start otherwise. |
| `off` | Is refused (409 `edits_off`). | Required. |

Reading a job's YAML, its versions and the conflicts works in every mode.
`_vars.yml` is changed in its file only. A child of a multibranch job, or
a repo of an owner job, is declared by its repo and is never changed here.

Every change is checked on the whole job set, as `kipp check` checks a
directory, and is refused with every error when the set would not load.
A change sends the `ETag` of the job it read, so that two admins never
overwrite each other unseen.

### Job policy

A site may have rules kipp cannot know (every deploy job names a build
job, no job runs on this host). `kipp serve --job-policy <program>` makes
kipp ask a program before it keeps a change:

- When: on every create, change, delete, rename, restore and keep-the-edit
  resolve through the API, the web UI, MCP and `kipp job`, after the
  whole set passed the check above and before anything is written or
  recorded. The program runs while kipp holds the lock of job changes, so
  a second change waits for it.
- How: kipp writes the set as it would be after the change to a fresh
  temporary directory (one `<job>.yml` per job, and `_vars.yml` when the
  set has one) and runs `<program> <dir>`, then removes the directory.
  The environment is the server's as `--pass-env` filters it, plus
  `KIPP_POLICY_JOB` (the job changed), `KIPP_POLICY_CHANGE` (`create`,
  `replace`, `delete`, `rename`, `restore` or `resolve`; for a rename the
  job is the new name) and `KIPP_POLICY_AUTHOR`
  (who made it).
- Exit 0 accepts. Any other exit, a program that cannot start, and the
  timeout (`--job-policy-timeout`, 60 seconds) refuse: the policy fails
  closed. The refusal lists the program's combined stdout and stderr, a
  line each prefixed `job policy:` and cut at 8 KiB, as the API (422
  `job_refused`), the web UI and the CLI show any other refusal.
- Not run: at start and on `kipp reload` (a broken policy must never stop
  a server serving its jobs), on resolving a conflict by keeping the file
  (it changes no text), and by `kipp job import` (an offline tool with no
  server flags).
- `kipp check <dir> --policy <program>` runs it on a directory first, with
  `KIPP_POLICY_CHANGE=check`.

### History

Every change is a version, kept forever: the YAML as it was given,
comments and all, its decoded hash (the job as kipp reads it, so that a
comment or a reformat is the same job), who made it (a user, `kipp` for a
job file a reload found changed, `cli`) and through what (`api`, `web`,
`mcp`, `import`, `seed`, `files`, `revert`, `resolve`, `rename`). A restore
makes an older version's YAML the newest; it rewrites nothing but the
name, when the version was made before the job was renamed.

### Renaming a job

`kipp job mv <name> <new name>`, `POST /api/v1/jobs/<name>/rename` and
Rename on the job's edit page (an admin, in sudo mode) give a job a new
name and keep its history. In one transaction, everything kept under the
old name moves to the new one:

- the builds, with their numbers, stages, test results, metrics, kept
  artifacts and guards; the next build takes the next number;
- the activity, with a line `renamed from <old>`, and the build counter;
- the versions: the rename is a new version, how `rename`, whose YAML
  says the new name, and the history before it stays the job's;
- the permissions granted on the job, the `job:` scopes of secrets, and
  the job's webhook secret (`GITHUB_WEBHOOK_<NAME>`), sealed again under
  its new name;
- a metric store named after the job (one a file names in
  `metrics.store` keeps its name);
- in the data directory, the job's logs, artifacts and workspaces.

An owner job's repos and a multibranch job's children move with it, each
keeping its builds: renaming the owner job `acme` to `corp` makes
`acme.site.main` `corp.site.main`. A repo of an owner job and a child of
a multibranch job are not renamed on their own.

In `files` mode the job file is renamed; in `store` mode a job file of
the old name stays, with a deletion kept over it. The new set is checked
and the job policy runs, as for any change. Entries of `_vars.yml` under
the old name are not changed.

A rename is refused when the new name is a job, when builds, versions,
metrics or children are still kept under it (remove them first), and
when a build of the job, or of one of its repos or children, is queued or
running: the refusal names it, and nothing is cancelled.

The page and the links by an old name (`/jobs/<old>`, `/jobs/<old>/<n>`)
lead to the new name, and a GitHub webhook delivery to the old name's URL
builds the renamed job; an owner job moves the webhooks it manages to the
new URL at its next scan. What cannot follow: new builds report their
commit statuses as `kipp/<new>`, and the statuses GitHub already holds
stay under `kipp/<old>`. The rename says so.

### When a file and an edit meet

In `store` mode a job file can change after a job was edited through kipp.
Each load compares the edit with the file as it is now; the edit
remembers the hash of the file it was made over, its base:

| The file now | What serves |
|---|---|
| Is still the base | The edit. |
| Says what the edit says | The file; the edit is retired. |
| Differs from the base and from the edit | The file; the edit waits in conflict. |
| Is gone, the edit having been made over it | The file's absence; the edit waits in conflict. |
| Has the name of a job created through kipp, with no base | The file; the edit waits in conflict, never retired. |

A conflict is logged as a warning at each load, counted in
`GET /api/v1/admin/server` (`job_conflicts`), and listed by
`GET /api/v1/admin/job-conflicts`. An admin chooses
the file (the edit is retired) or the edit (made over the file as it is
now), with `kipp job resolve <name> file|edit` or the API. Should an edit make the set fail once a file has changed, the edit
is set aside as a conflict with the check's error and the load goes on; a
job file that is bad itself still refuses the load.

In `files` mode a change is refused with 409 `files_changed`, "reload
first", when the job file changed on disk since kipp read it. A server
started in `files` mode on a database a `store` server left writes the
edits that still apply to their files; the conflicts stay.

### In the browser

An admin sees three tabs on the page of a job of the server's own:
Builds, Edit and History. Every viewer sees where the job comes from
(`file`, `store` or `store over file`) beside its name. Nobody else sees
the tabs or the YAML. Every change asks for the password once more, as a
secret does; then for 2 hours it does not, and a job's text sent
without it comes back in the editor, to be sent again.

- Edit holds the job's YAML in a plain text box. Save sends it with the
  version it was opened at. When the job changed meanwhile, nothing is
  saved: the page shows the job as it is now beside your text, which stays
  in the box, and Save then replaces the newer one. A refusal lists every
  error, by line where it has one, and keeps the text.
- Form, beside YAML above the editor, shows the common fields of the job
  as its text writes them (`1h` stays `1h`, a key left out is empty):
  `description`, `group`, `disabled`, `triggers.cron`, `timeout` and
  `concurrency`, then a table each for `params` (name, type, default,
  options separated by commas, description), `env` and `secrets`, and a
  fieldset for each stage in the order the text holds them (its name,
  `run`, `needs` and `runs_on`, the lists separated by commas), with a
  button to add a row or a stage and one to remove each. Renaming a stage
  renames it in the `needs` of the others; every field of a stage the form
  does not show stays as written, and a `run` of more than one line is
  written as a literal block (`|`). Removing a stage another one needs is
  refused by the job check. Save changes the job's text
  on the server: a field left as it was keeps its line byte for byte, a
  changed one changes only its own line (a comment after the value stays),
  an empty one removes its key (and `triggers` with it when nothing else is
  under it), and a new key goes after `name:` (`description`, `group`,
  `disabled`, in that order) or before `stages:` (`timeout`,
  `concurrency`, `cron` under `triggers:`, and the blocks). A block whose
  rows changed is written again as block YAML in place of its old lines,
  rows in the order sent (new env entries after the others), and a block
  left empty is removed; a comment inside it is lost, and the form says so
  beside each block whose text holds one. A row left empty is dropped; a
  row with no name, or a name twice, is refused. A block a row cannot show
  (a value of more than one line, an option holding a comma) is shown read
  only and stays as written. Every other line, comments included, stays
  as written; everything else is changed in YAML. Switching between Form
  and YAML loads the job again, so what was not saved stays behind. A save is a new
  version like a save of the YAML, sent with the version the form was
  opened at: when the job changed meanwhile, nothing is saved, the page
  shows the job as it is now beside what the form makes of it, and Save
  then applies the form to the newer job. A refusal lists every error and
  keeps the form. A job file the form cannot change line by line (a flow
  mapping at the top, a value on the line below its key, a value of more
  than one line) shows the form read only: use YAML.
- Delete, under Edit, asks first, naming the job.
- Disable, beside Build on the job's page, sets `disabled: true` in the
  job's text as the form does, adding that one line after `name:`, or
  after `description:` or `group:` when the job has them, and changing
  nothing else; Enable, there on a disabled job, removes the line. Each is a new
  version, sent with the version the page was opened at like a save. A
  text kipp cannot change line by line (a flow mapping, a value on the
  next line) is refused: set `disabled` in YAML.
- History lists every version (when, who, through what) with its diff
  against the one before, and Restore on each that would change what
  serves.
- New job, on the Jobs page, opens the form filled from a small template,
  with a field for the job's name; Create the job writes the template with
  the form's fields as Save does. YAML, beside Form, opens the template in
  the text box instead, and the job takes its name from `name:`. A name
  taken or a job refused comes back with the errors and the form or text
  as sent. Deleted jobs, in the user menu, lists
  the jobs whose last version is a deletion and the jobs whose file is gone
  and whose builds stay, with their last build and how many builds are
  kept; the history of one with versions restores it.
- When an edit waits in conflict, the job's page shows the file beside the
  edit and the reason, with Use the file and Keep my edit. The Server page
  shows the mode under Flags and a banner counting the conflicts, each job
  linked.

In `off` mode the page says edits are off, and there is no Edit tab, New
job, Disable, Enable or Restore.

![The Edit tab of a job in Form mode: description, group, disabled, schedule, timeout and concurrency, the params, env and secrets tables and the stages, with the switch to YAML above](screenshots/job-form.png)

![New job in Form mode: the name, the template's description and its one stage, ready to fill in](screenshots/job-new.png)

![The Edit tab of a job: a save refused, with its error on line 4 and the text kept in the box, Save, Cancel and Delete](screenshots/job-edit.png)

![An edit waiting in conflict on a job's page: the job file and the edit side by side, the changed lines marked, with Use the file and Keep my edit](screenshots/job-conflict.png)

### The example jobs

A server in `store` mode, started for the first time on a data directory
that never held a job of the store or a build, and serving no job (no
`--jobs`, or an empty one), creates two jobs of the store, version `seed`,
author `kipp`, and logs `example jobs created`:

- `hello`, built by hand: one stage greets `$WHO`, a param.
- `hello-schedule`, built by `cron` once an hour: one stage says the time.

Their YAML is [examples/jobs/hello.yml](../examples/jobs/hello.yml) and
[examples/jobs/hello-schedule.yml](../examples/jobs/hello-schedule.yml).
Change or delete them like any other job; a deleted one does not come back.
That first start decides for good: a server that served a job then (a job
file, say) never creates them later, and neither does a server that has
built anything, so an upgraded server whose jobs directory is empty for a
moment does not grow them. `files` and `off` never create them.

### Moving file jobs into the store

To keep the jobs of a directory in the database, and change them through
kipp from then on:

```sh
kipp job import ./jobs --data <data-dir>
```

Then restart the server without `--jobs` (and without `--job-edits files`
or `off`, which need it). Every job file has become a job of the store, its
history starting at a version `import`. `kipp job import` refuses the whole
directory when one file has an error or the store already holds a job of
one of its names. Restarted with `--jobs` still given, a job file of the
same name as an imported job wins, and the stored job waits as a conflict
(the last row of the table in
[When a file and an edit meet](#when-a-file-and-an-edit-meet)) until the
file is gone. `_vars.yml` is
not imported: its variables reach the jobs only while `--jobs` names a
directory that holds it. `kipp job export <dir>` goes the other way, and
writes every job the server serves as a file.