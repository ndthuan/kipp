# Builds

What a build is, what it keeps, and where to read it.

- [Statuses](#statuses)
- [Pages and ids](#pages-and-ids)
- [Logs](#logs)
- [The queue](#the-queue)
- [Building again](#building-again)
- [Keeping a build](#keeping-a-build)
- [Test results](#test-results)
- [Artifacts](#artifacts)
- [Cache](#cache)

Numbers a build measures are on a page of their own: [Metrics](metrics.md).

## Statuses

A build is `queued`, then `running`, and ends as `success`, `unstable`,
`failed`, `cancelled`, `timeout` or `lost`. A stage is `pending`, then
`running`, and ends as `success`, `unstable`, `failed`, `skipped` or
`cancelled`.
A build leaves the queue as `running`, but it starts, and its time is
counted, when its first stage is placed on a runner or given an executor;
a stage starts when it is placed. A running stage that waits for a lock or
for a runner has not started, and the page says `waiting` and what for. A
build that placed no stage shows when it was queued and when it ended,
with no start and no time taken. The job's `timeout` runs from when the
build leaves the queue.
A stage with `reuse` that found a green run of its tree ends `success`
without running: no exit code, no time, and the page says
`success, reused from <job> #<n>`
([Reusing a green run](jobs.md#reusing-a-green-run-reuse-and-fingerprint)).

The log of a stage that was stopped ends with a line that says why:
`kipp: cancelled by <user>`, `kipp: the job's timeout of <d> passed`, or
`kipp: the server stopped while this ran`.

A server that is stopped ends its running builds as `lost` and kills
their stages. One that crashes kills nothing; the next `kipp serve` on
the data directory does, before it runs anything, for every stage whose
shell (or what it became by `exec`) is still running. On Linux it tells
them by `KIPP_MARK`, so a stage that runs its command under `env -i` is
left running. Lost builds are not run again; queued ones are. To restart
the server without losing builds, see
[Restarting without losing builds](operations.md#restarting-without-losing-builds).

A user with `cancel` on the job cancels a queued or running build on its
page, or with `POST /api/v1/builds/<id>/cancel`.

## Pages and ids

A build's page is under its job, by its number there:
`/jobs/<name>/<number>`. It shows the stages as a graph with their times,
the log of each, the test results, the artifacts and the metrics. The
API names a build by its id, unique on the server
(`/api/v1/builds/<id>`), or by its number in the job
(`/api/v1/jobs/<name>/builds/<number>`); `/builds/<id>` redirects to the
page.

A job's page lists its newest 50 builds, with a link to the older ones,
50 at a time. `GET /api/v1/jobs/<name>/builds` answers the same, paged
([Lists](api.md#lists)).

The job list shows, after each job's last build, a dot for each of its
five newest finished builds, newest first, each a link to its build:
round and green for `success`, round and amber for `unstable`, `timeout`
and `lost`, square and red for `failed`, round and grey for `cancelled`.
Queued and running builds have no dot; they are in the queue.

The list has tabs for the status of the jobs: **All**, **Failing**,
**Unstable**, **Running** and **Disabled**, on a group's list as well. A
click loads that list in place and the address never changes, so a reload
goes back to All; a link to `/jobs?status=<name>` still opens that tab. The
list refreshes itself on the open tab, and the name filter's text is applied
to each list that loads. The tabs move with the arrow keys, Home and End.

## Logs

Each stage has a log, and a build has three more of its own: `prepare`
(what went wrong before a stage ran), `clone` (the clone of a `source`
job or a multibranch child) and `hooks` (`on_success`, `on_failure`, and
commit statuses that could not be posted).

- A build's page shows the last 1 MiB of each log, 5000 lines at most,
  and follows it within those two bounds, dropping lines from the top (a
  single line longer than 1 MiB is shown alone). The whole log is the
  download beside it.
- kipp keeps when each line of a log began, beside the log, which stays
  as the build wrote it. The page shows the time of day before each line,
  hidden or shown again with the Timestamps box, which the browser
  remembers; a copy of the log leaves the times out.
- The page draws the colours and the bold, dim, italic and underline a
  build printed (SGR escape sequences, the 16 colours; a 256-colour or
  true-colour one is shown as the nearest of the 16). Every other control
  sequence is left out of what is shown; the download is the log as the
  build wrote it.
- Every secret the job lists is masked as `***`
  ([Masking](accounts.md#masking)).

Over the API:

| Request | Answer |
|---|---|
| `GET /api/v1/builds/<id>/stages/<stage>/log?offset=<n>` | One chunk of the log from byte `n`, with the log's size in `X-Kipp-Size`. This is how `kipp run --wait` reads it. |
| `GET /api/v1/builds/<id>/stages/<stage>/log?download=true` | The whole log. With `&timestamps=true` each line begins with its time (`2026-01-02T15:04:05.000Z`, RFC 3339 in UTC). |
| `GET /api/v1/builds/<id>/stages/<stage>/log/events` | A stream of server-sent events: each line as it is written, as `id:` (the offset after the line) and `data:`, closed by `event: end` once the build's logs are complete. With `?timestamps=true`, an `event: time` with the line's time comes before each line. `Last-Event-ID` or `?offset=` resumes it. |

A line that kipp kept no time for has none.

## Problems in a log

The page counts the problems of each log and walks from one to the next
(Previous problem, Next problem). kipp builds any language and knows no
toolchain, so a line is a problem only on a sign that holds for every
language, or on a pattern the stage gives:

- a line drawn in red or yellow (SGR 31, 33, 91, 93, or a 256-colour or
  true-colour one nearest to them);
- an `::error` or `::warning` line ([Workflow commands](#workflow-commands));
- the form compilers and linters share, `<path>:<line>[:<col>]: error:`,
  `warning:`, `fatal:` or `fatal error:`;
- a level word, `error`, `warning`, `fatal` or `panic` in any case, as
  the first word of the line (after spaces, a timestamp such as
  `2026-01-02T15:04:05Z` or `15:04:05`, or a `[`), followed by `:`, `]`
  or a space: `error: ...`, `[ERROR] ...`, `2026-01-02 15:04:05 ERROR ...`;
- a structured log whose level is a field, not a word:
  - logfmt: a `level=`, `lvl=` or `severity=` pair anywhere in the line;
  - JSON lines: a line that is one JSON object (after spaces or a
    timestamp) with a level in `level`, `lvl`, `severity`, `levelname`
    (Python), `log.level` or `log: {level}` (Elastic ECS) or `@l`
    (Serilog). A line that is JSON is read by its level alone: a level
    word inside a value (`"msg": "error ..."`) does not count;
  - the level `error`, `err`, `fatal`, `critical`, `crit`, `panic`,
    `alert` or `emergency` (any case) is an error, `warn` or `warning` a
    warning, any other none; a number on the scale of bunyan and pino is
    an error at 50 or 60 and a warning at 40;
- the last line of a stage that failed, so the walker lands on the
  failure even when no rule marked a line.

No word anywhere else in a line counts: `TestParseError`, `errors.go`,
`0 errors`, `on error, retry`, `DVTAssertions: Warning in`, `--fail-fast`
are ordinary output.

A stage adds its own patterns, and can turn the word rules off, with
`problems` ([Stages](jobs.md#stages)):

```yaml
stages:
  test:
    run: go test ./...
    problems:
      match: ['^--- FAIL:', '^FAIL\t', '^panic: ']
```

- `match` is a list of regular expressions; a line any of them matches is
  a problem. They are read on the line as shown, without its colours.
- `builtin: false` turns off the rules that read a line's words (the
  compiler form, the level word, logfmt and JSON lines). Colours,
  `::error`, `::warning` and the last line of a failed stage stay.
- A pattern is checked when the job is loaded: one that does not compile,
  or that the page would read differently, is refused with the stage and
  the pattern named. The page runs them in the browser, so keep to the
  syntax both share: no `\A`, `\z`, `\Q...\E`, `\p`, `\a`, `\x{...}`,
  a backslash before a digit, `[[:alpha:]]`, a class that starts with `]`,
  `(?P<name>...)` or inline flags, except a `(?i)` at the very start,
  which ignores case.
- The browser's regular expressions backtrack, so a pattern can take
  minutes on one line: `(a+)+$` on a line of `a`s that ends in another
  character, but also patterns with no nested repeat, such as `a*a*a*a*x`,
  which takes about a minute on a line of 256 `a`s. A refusal at load
  could not catch every such pattern, and a cap on the line's length would
  not bound them either, so the page runs the patterns in a worker of
  their own, apart from the page. When the worker fails or leaves a line
  unanswered for 3 seconds, the page stops it and says beside the log that
  the stage's `problems.match` patterns are turned off; the lines they
  marked stay marked, and the other rules go on marking problems. A stages
  file in a repository, from a fork's pull request too, can set
  `problems`, and this is what keeps such a pattern from hanging the page
  of whoever opens the build.

Some patterns, as examples and not built in:

| Toolchain | `match` |
|---|---|
| Go | `'^--- FAIL:'`, `'^FAIL\t'`, `'^panic: '` |
| Rust (cargo) | `'^error\[E\d+\]'` |
| Jest, Vitest | `'^ *FAIL '` |
| pytest | `'^FAILED '` |
| xcodebuild | `'\*\* (BUILD\|TEST) FAILED \*\*'` |

Lines dropped from the top of a long log (the 1 MiB and 5000 line bounds)
are not searched, and a section or a `::stop-commands::` that began
before them is not known.

## Workflow commands

kipp reads the workflow commands of GitHub Actions a stage prints: a line
`::<command> <key>=<value>,...::<message>`, the command at the very start
of the line. Tools that print them already (golangci-lint's
`github-actions` format, ruff's `github`, eslint's GitHub formatter,
actionlint) mark their findings with no setting in kipp. A line ended by
carriage returns is read as the page shows it, the text after the last
one; in a message `%25`, `%0D` and `%0A` are `%`, a carriage return and a
newline, and in a value `%3A` and `%2C` are `:` and `,` too.

- `::error` and `::warning` are problems; `::notice` and `::info` (the
  same) are information, drawn as such and not counted. Each is shown as
  its level, its `title` if it has one, its message and
  `<file>:<line>[:<col>]` when `file` is given (`line`, `col`, `endLine`
  and `endColumn` are the other keys), not as the `::` text; the download
  is the log as it was written.
- `::debug` lines are hidden; Show debug, beside the log once it has one,
  shows them. They are never problems.
- `::group::<title>` and `::endgroup::` make the lines between a section
  that opens and closes on its title: open while it is written, closed
  once it ends. Its title counts the problems inside, and the walker opens
  a section to show the problem it lands on. Sections do not nest: a
  second `::group` ends the first, and one with no `::endgroup` ends with
  the log.
- `::add-mask::<value>` masks the value from that line on, on the server
  ([Masking](accounts.md#masking)).
- `::stop-commands::<token>` acts on no command until a line that is
  `::<token>::` alone: the lines between are plain text, whatever they say.
  The server and the page read this alike, so a mask and what the page
  draws never disagree.
- A command kipp does not know, or a line that is not well formed, is
  plain text.

GitHub's files (`GITHUB_ENV`, `GITHUB_OUTPUT`, `GITHUB_STEP_SUMMARY`) and
`::save-state` are not read; `KIPP_ENV` and `KIPP_METRICS` are kipp's.

## The overview

The front page, `/`, says what needs a look; the whole job list, grouped as
before, is at `/jobs` (and `/jobs?group=<name>` for one group), linked from
the header. An old link to `/?group=<name>` still works: it leads on to
`/jobs?group=<name>`.

The page is one section of four tabs, **Now**, **Failing**, **Unstable** and
**Flaky**, then a strip of three graphs. Each tab carries its count, so a red
count shows on a tab that is not open. A click on a tab loads that panel
alone and the browser remembers it (the cookie `kipp_overview_tab`), so the
next visit opens on the tab picked last, on Now when none was, whatever is
failing. The address never changes; `/?tab=<name>` opens that tab over the
remembered one. The page refreshes itself every minute and when the queue
changes, and keeps the open tab and range. A row of Failing, Unstable and the queue is two lines on a phone: the
job or build with its number or a cross that cancels it, then its state and
time (`red 3h 5m`, `running 9m 42s`) with the dots or why it waits. A run of
dots is newest first everywhere: the word `newest` stands at that end and the
newest dot wears a ring. A control beside the graphs sets how far back they
look (the lists above them are what is true now, and do not follow it):
**24 hours** (the default) or **7 days**; it loads the graphs alone and
leaves the address as it is, and a reload shows the 24 hours. Without
script `/?window=7d` is the address of the week and the default tab is the
only panel; an address with any other window shows the 24 hours.

The graphs are drawn by the server as SVG, so they need no script, and each
comes with its numbers as text for a screen reader:

- **Builds over time**: the builds that ended in each hour (each six hours
  for the week), stacked by how they ended: success, unstable, failed
  (`failed`, `timeout` and `lost`) and cancelled.
- **Running and queue**: the most builds running at once in each column,
  and under it how long the builds that started in the column waited in the
  queue, the median and the longest. It draws no limit: each runner has its
  own ([Each runner has its own limit](runners.md#each-runner-has-its-own-limit)),
  and the queue's heading tells an admin each one's load.
- **Pass rate by group**: for each group, the share of the builds that ended
  green in the window, how many builds that is of, and the change against
  the window before it of the same length ("92% (+4) of 130"). A group with
  no finished build in either window is left out.

The tabs are:

- **Failing**: every job whose newest finished build is red (see the
  note on pull requests and side branches below), with how
  long it has been red, the run of its recent builds as dots, and a `flaky`
  tag when it also flips as often as a flaky job does. The job that has
  been red for the shortest time is first.
- **Unstable**: every job whose newest finished build is `unstable`, with
  how long the run of unstable builds it ends has lasted and its recent
  builds as dots. Unstable is still green everywhere else: in the groups,
  in Flaky and in the pass rate. A job that was unstable and then failed is
  in Failing only.
- **Flaky**: a job that is green now but changed colour at least four times
  between consecutive builds among its last 20 finished ones (at least 5
  needed), with its share of red builds ("20% failed (4/20)") and its flips.
  `kipp serve --flaky-flips <n>` sets the four; 0 hides the section. A job
  whose newest 5 finished builds are all green (unstable counts as green) is
  not flaky, and loses the Flaky tag in Failing and Unstable too, however
  many flips its window holds; `kipp serve --flaky-quiet <n>` sets the five,
  and 0 turns the rule off.

and **Now**: the queue, as below, and under it **Recent**, a table of its own
with the 10 newest ended builds. A job's next run is on its own page and in
the job list.

Failing, Unstable and Flaky list the jobs that are the trunk: a job of
a file, the child of a multibranch job that builds the repo's default branch
and the child that builds its tags. A pull request (`pr` or `pr-head`) and a
branch other than the default one are somebody's work in progress, so they are
left out of the three lists, and no count of them is shown. A
child of a repo whose default branch kipp does not know yet is listed. The
groups, the graphs and every job's own page count all of them, and there is
no setting to list them.

**Groups** comes last across the full width: one line per group, linking to
its list, with how many jobs are green, red, never built, running and
disabled.

Green is a build that ended `success` or `unstable`; red is `failed`,
`timeout` or `lost`; `cancelled`, `skipped`, queued and running builds are
neither and are passed over (a cancelled build is only in the first graph).
Only jobs that build themselves are counted: a multibranch job and an owner
job (and its repos) stand for their children. Jobs removed from the job
files and disabled jobs are in no list, and a disabled job is counted in its
group's line. The graphs count the builds still kept (`keep` in
[Jobs](jobs.md#concurrency-locks-timeout-and-retention)), so a job that
builds more than 100 times a week needs a larger `keep.builds` for the
week's graphs to be whole. A user sees only the jobs they may view.
`GET /api/v1/overview?window=24h|7d` gives the same as JSON ([API](api.md)).

![The overview: tabs for what runs now and for the failing, unstable and flaky jobs, the builds that just ended, then a strip of graphs (builds over time, slots and queue, pass rate by group) below; a group's row of the pass-rate graph says how many of its jobs are never built or disabled](screenshots/overview.png)

## The queue

What runs and what waits is at the top of the overview and the job list,
and on its own page, `/queue`, which the header links to from every page with a count
("2 running, 1 queued", or "idle").

- A running build shows the stages it runs, and for a stage that waits
  for a lock (`waiting for lock <name>`, with the build that holds it), or
  to be placed on a runner or an engine, what it waits for.
- A queued one says why it waits: behind a build of its job, for a lock
  and the build that holds it (or whose stage waits for it, and so takes
  it first), for a free executor of the built-in runner to prepare on, or
  that its job is gone and it will not start. A build that holds a lock is
  named only to whoever may view its job; anyone else reads "another
  build". Anyone who may view the build is told which lock it or its stage
  waits for.
- How busy each runner is, the built-in runner first, is told to an admin
  alone, in the queue's heading: to anyone else
  a build waiting for a free executor is "waiting to start", since which
  it is would tell whether builds of other jobs hold every executor.
- On the overview and on `/queue` the same table goes on under the running
  and waiting builds with the 10 builds that ended last, of every status
  (`success`, `unstable`, `failed`, `timeout`, `lost`, `cancelled`), newest
  end first, each with how long it took and when it ended. They are the
  builds of the jobs the viewer may view, and the job list does not show
  them. The API and the MCP tools list only what runs and waits.

`GET /api/v1/queue` answers the same: `running`, each with
`waiting_stages` (a line by stage) and `waiting_stage_locks` (by stage,
of those, the ones that wait for a lock: `lock` and `blocker`, the build
that holds it, null to whoever may not view its job); `queued`, each with `waiting` (`job`, `lock`,
`executor`, `nothing` or `gone`, and `start` in place of `executor` and
`nothing` for whoever is not an admin), `lock` and `blocker`; and to an
admin `executors` and `busy` (the built-in runner's) and `runners`, each
place that runs stages with its `kind` (`built-in`, `runner` or
`engine`), `busy`, `limit` (0 for none) and `state` (`online`, `offline`
or `disabled`), which anyone else gets as `null`.

`GET /api/v1/queue/events` is a stream of server-sent events: one called
`changed` each time the queue its user may see changes, so a change to a
job the user may not view is never told. The event carries nothing; the
client reads the queue again. The pages follow it, so the queue, the
header's count and the job list change within a moment of a build being
queued, starting, moving to another stage or ending; while the stream is
down they ask every 30 seconds instead.

## Building again

A build that has ended can be built again: the button "Build again" on
its page, for a user with `build` on the job, or
`POST /api/v1/builds/<id>/again`.

- The new build has the same params (a param the job no longer has is
  dropped, one it gained takes its default).
- Where the original had a checkout, it has the same one: a webhook
  build's commit, branch or tag and default branch, so that
  `KIPP_COMMIT`, `KIPP_BRANCH`, `KIPP_TAG`, `KIPP_DEFAULT_BRANCH` and
  `when: {branches, tags, default_branch}` are as in the original; and a
  child's commit, pull request and base, the pull request's merge being
  redone against the base commit the original recorded and not the
  base's tip.
- Its trigger is `web` or `api` (what `when: {triggers}` reads), its
  `trigger_detail` is `again #<number>` of the original, and the job's
  activity says `#13 built again from #12 by alice`. A build made again
  from an `after` build has no upstream.
- It is refused as the Build button is: a job that is disabled, a server
  that is quiet, a trigger the job's concurrency drops; and by the API,
  409 while the build has not ended. A commit the git host no longer
  serves fails the new build in `prepare`, as any clone failure does.

## Keeping a build

A build that has ended can be kept out of retention: the button "Keep"
on its page, for a user with `build` on the job, or
`PUT /api/v1/builds/<id>/keep`. A kept build is never removed by the
job's `keep`, by the rule for removed jobs or by `--artifacts-max`, and
does not count toward `keep.builds`.

"Stop keeping" and `DELETE /api/v1/builds/<id>/keep` put it back under
the rules, which remove it as soon as one reaches it. The page says who
kept it and when, the job's list of builds tags it `kept`, the API's
build has `kept` (`{by, at}`, or null) and the job's activity says
`#12 kept by alice`. A build that has not ended is 409; keeping a kept
build changes nothing, and it stays kept by the first user.

A build of a pushed tag by a multibranch or owner job that ends `success`
or `unstable` is kept by `kipp` itself, as the record of a release, and
its job's activity says `#3 kept by kipp: the build of tag v1.2.0`; a red
one is under the job's `keep` as any build is. "Stop keeping" puts a
tag's build back under the rules too ([Tags](multibranch.md#tags)). A job
whose `tags` has a `keep` is kept nothing by kipp: its rule holds the tag
builds, and those kipp kept before are put back under it
([Keeping tag builds](multibranch.md#keeping-tag-builds)).

## Test results

A stage's `junit:` is a glob of JUnit XML files in the stage's directory,
read once its command exits, wherever the stage ran. The cases are under
Results on the build's page, the failed first, and across the job's last
20 builds on the job's page. `tests_failed` decides whether a failed case
changes how the stage ends ([How a stage ends](jobs.md#how-a-stage-ends)).

`GET /api/v1/builds/<id>/results` answers the cases, paged: `stage`,
`suite`, `name`, `status` (`passed`, `failed`, `skipped`), `duration_ms`
and `message`.

## Artifacts

A stage keeps files with its build by naming them, as GitHub's
`upload-artifact` does:

```yaml
stages:
  unit:
    run: make test
    artifacts:
      paths: ["coverage/*", report.html, dist]  # globs inside the stage's directory
      max_size: 200MB                          # default 1GiB, at most 10GiB
```

- `paths` are `path.Match` globs inside the stage's directory (its
  `workdir`, else the build's): a `*` stops at a slash, and a match that
  is a directory keeps every file under it. A glob that climbs out with
  `..` or is absolute is refused by `kipp check`. A link is kept as the
  file it leads to inside the directory; a link that leads out of it ends
  the stage `failed` with
  `kipp: artifacts: <path> leads outside the stage's directory`, and a
  link to a directory is not followed. A glob that matches nothing keeps
  nothing and is no error.
- The files are kept once the stage's command has ended, however it
  ended: a failed build's report is the one looked for first. They are
  kept file by file in the data directory, under
  `artifacts/<job>/<number>/<stage>/<path>`, and go with their build
  under its job's `keep`.
- `max_size` is the most a stage's matches may come to (sizes like
  `500`, `64KiB`, `200MB`, `1.5GiB`; KB, MB, GB are powers of 1000, KiB,
  MiB, GiB of 1024). A stage whose matches come to more ends `failed`
  with `kipp: artifacts: <n> bytes over the stage's max_size of <m>` and
  keeps none of them.
- `serve --artifacts-max` (default `50GB`) bounds every build's artifacts
  together: when a build ends and they come to more, the artifacts of the
  oldest ended builds are removed until they fit, each removal a row of
  the audit (actor `kipp`, action `artifacts.remove`). A running build's
  are never removed, nor are a kept build's: kept artifacts can hold the
  total over the limit.
- A stage on a runner or in a container sends its files when its command
  ends, as a tar. The server takes only plain files inside the stage's
  directory, refuses a link, an absolute name or one with `..` in it, and
  stops reading at `max_size`. A refused upload ends the stage `failed`,
  saying why, and keeps none.

A stage is given what stages before it kept by naming them in
`artifacts_from`, as GitHub's `download-artifact` does:

```yaml
stages:
  build: {run: make dist, artifacts: {paths: [dist]}}
  deploy:
    needs: [build]
    artifacts_from: [build]
    run: rsync -a "$KIPP_WORKSPACE/.kipp/artifacts/build/dist/" /srv/site/
```

- Each stage named is put under `$KIPP_WORKSPACE/.kipp/artifacts/<stage>/`
  before the command starts, at the paths it kept them under, and the
  same path holds on the server, on a runner and in a container.
  Whatever was there before is replaced.
- `artifacts_from` names only stages the stage needs, directly or
  through others; `kipp check` refuses any other, and a name given
  twice. A stage named that kept nothing is an empty directory, so that
  the directory is there either way.

The build's page lists the files under Artifacts: stage, file, size, each
a download, and a zip of each stage's. The API, with `view` on the job:

| Request | Answer |
|---|---|
| `GET /api/v1/builds/<id>/artifacts` | Per stage: each file's `path`, `size`, `sha256` and `url`, and the stage's zip. |
| `GET /api/v1/builds/<id>/stages/<stage>/artifacts` | One stage's list, the same rows. |
| `GET /api/v1/builds/<id>/stages/<stage>/artifacts/<path>` | One file. |
| `GET /api/v1/builds/<id>/stages/<stage>/artifacts.zip` | A stage's files as one zip, made as it is sent. |
| `GET /api/v1/jobs/<job>/artifacts/latest?stage=<s>[&status=...][&path=<p>]` | A redirect (302) to the newest such build's stage, or with `path` to that file. |

`latest` takes one or more statuses, comma-separated or `status=` given
again, of an ended build (`success`, `unstable`, `failed`, `cancelled`,
`timeout`, `lost`; default `success`), and finds the newest build of the
job that ended so and whose stage kept something, or kept `path`; none is
404.

A download is always a download: `Content-Disposition: attachment`,
`Content-Type: application/octet-stream`, `X-Content-Type-Options:
nosniff` and `Content-Security-Policy: sandbox`, an HTML report included.
An HTML file opened as a page of the server would run with its origin,
with the session of whoever opened it; to view a report in the browser,
download it and open the file.

## The build's token

A build is given `KIPP_TOKEN`, a token of its own that calls the API back
within the job's `permissions:`, by default `view` on the job alone, ending
with the build. A build another build started is recorded as started by
`build <job>#<number>`. See
[The build's token](jobs.md#the-builds-token-permissions).

## Cache

A stage that names `cache_scopes` keeps files from one build to the next
(a package cache, a built dependency tree) under a key it chooses, in the
server's data directory, and gets them back with one command in its
`run`:

```yaml
stages:
  deps:
    cache_scopes: [site]
    run: |
      key="deps-$("$KIPP_BIN" cache hash go.sum)"
      "$KIPP_BIN" cache restore --key "$key" --restore-key deps- --path .cache/mod || true
      make deps
      "$KIPP_BIN" cache save --key "$key" --path .cache/mod
```

- `cache_scopes` is a list of names (lower-case letters, digits, `.`,
  `-` and `_`) that the stage's token reaches, and nothing else: a scope
  is how two jobs agree to share a cache (`acme` for a family of repos)
  and how all the others stay out of it. The stage is given
  `KIPP_CACHE_URL`, `KIPP_CACHE_TOKEN` and `KIPP_CACHE_SCOPE` (the first
  scope, which `--scope` overrides). The token is made for the build,
  lives in memory and ends with it; a server restart ends it too.
- `kipp cache restore --key K [--restore-key PREFIX]... --path P...`
  unpacks the entry of key `K`, and failing that the newest one whose key
  starts with a `--restore-key` prefix, tried in order. Exit 0 is an exact
  hit. Exit 1 is a miss, which includes a prefix hit (restored all the
  same, the log says which key), a server that cannot be reached and an
  entry that is damaged: a cache that does not answer slows a build, it
  does not fail it, so the stage chooses what a miss costs (`|| true`
  above). A command line that is wrong is exit 2.
- `kipp cache save --key K --path P...` packs the paths as `tar.zst` and
  sends them. A key is immutable: the first save wins, and a save of an
  existing key keeps the entry and says so, exit 0. Put what the entry
  depends on in the key (`kipp cache hash FILE...` prints a SHA-256 of
  the files named, in the order given). Exit 2 is a save that did not
  happen (no token, an entry over 10 GiB, the server refused).
- A key is 1 to 512 letters, digits and `.`, `_`, `+`, `=`, `-`.
- A path is relative to the stage's directory, absolute, or `~/` for the
  home of the user the stage runs as. An archive is unpacked only into
  the paths the command names: a member outside them, a `..`, a hard link
  or a device file is refused, and nothing is written below a symbolic
  link.

A stage can declare its caches instead, and its `run` then says nothing
of them: kipp restores each before the command and saves each after one
that ended `success` or `unstable`, as the commands above do (a miss is a
line of the log and no failure, and a failed stage saves nothing).

```yaml
stages:
  deps:
    cache:
      - key: "deps-${KIPP_BRANCH}"
        restore_keys: ["deps-"]
        paths: [.cache/mod]
        scope: site              # default: the first cache_scopes, else the job's name
    run: make deps
```

`${NAME}` in a key is read from the job's params and env and from
`KIPP_JOB`, `KIPP_BUILD`, `KIPP_TRIGGER`, `KIPP_BRANCH`,
`KIPP_DEFAULT_BRANCH`, `KIPP_TAG`, `KIPP_COMMIT`, `KIPP_PR`,
`KIPP_BASE_BRANCH`, `KIPP_BASE_COMMIT`, `KIPP_UPSTREAM_BUILD`,
`KIPP_UPSTREAM_STATUS`, `KIPP_UPSTREAM_COMMIT`, `KIPP_UPSTREAM_TAG` and `KIPP_STAGE`. A secret, or a name that is none
of these, is refused when the job file is read; a key that is no key once
expanded (a branch with a slash in it) skips that cache and says so in
the log. On a runner and in a container the runner restores and saves.

**Namespaces keep a pull request from poisoning the main branch's
cache.** A build reads its own namespace, then `default`, and writes its
own. A webhook build of the default branch writes `default`; a webhook
build of another branch writes that branch's; any other build (cron, by
hand, `after`, a pushed tag) writes its job's, since nothing says what
code it ran. A job that knows every build of it runs default-branch code
sets `cache_writes_default: true` and writes `default`.

- `serve --cache-max` (default `20GB`) bounds all entries together. Past
  it, and for an entry not restored in 7 days, the least recently
  restored go, each a row of the audit (actor `kipp`, action
  `cache.remove`).
- An admin sees and clears the caches on the Cache page (`/admin/cache`,
  in the menu under their name): the entries by scope with their size,
  when each was saved and last restored, and a button that removes one or
  a whole scope after a confirmation; it does not ask for the password
  again ([Sudo mode](accounts.md#sudo-mode)).
  `GET /api/v1/admin/cache` lists them for an admin's token, and
  `kipp cache ls` and `kipp cache rm` do the same on the server's machine
  ([Commands](cli.md#kipp-cache)). Each removal is a row of the audit.
- A stage on a runner reaches the cache at `serve --runner-url`, which
  must be given explicitly: a default would be an address the runner may
  not reach, and the stage fails saying so. Inside a container,
  `kipp-runner cache` is the same command as `kipp cache`, and
  `$KIPP_BIN` names it.
