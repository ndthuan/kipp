# Changelog

What changes in kipp from one release to the next, newest first. The shape
is that of Keep a Changelog (https://keepachangelog.com/en/1.1.0/), and
versions follow Semantic Versioning (https://semver.org/): the job file,
the HTTP API under `/api/v1`, the command line, the server's reload log
lines and the data directory are the public surface.

## Unreleased

The database schema starts again at 1: one migration makes the whole
schema. A data directory made by an earlier build is at a higher schema,
which this build refuses as a newer one's.

Added:

- `kipp auth add|set|secret|list|remove` declares the OpenID Connect
  providers people may sign in through, on the server's machine: the
  issuer (its discovery document is read when it is added), the client id,
  the client secret (sealed with `secret.key`, never shown again), the
  rules of who may sign in (an exact email, an email domain, a claim's
  value; at least one), the emails made admin at sign-in, and whether a
  sign-in may create a user.
- Signing in through those providers: with `serve --base-url`, the login
  page shows "Sign in with <label>" for each, and a user linked to the
  account (by an earlier sign-in, or a pending link to its verified email)
  gets a session. The callback, `<base-url>/login/oidc/<name>/callback`,
  is checked against a signed state cookie before the provider is called;
  the id_token's signature (RS256, ES256), issuer, audience, expiry and
  nonce are checked. A refusal says why in one line and is logged.
- A provider with `--create-users` makes a user, with no password, admin
  or grants, for a sign-in no user is linked to, named after the email;
  `--admin-email` makes the user of a verified email an admin at sign-in.
  A user with no password cannot log in by password and is offered no
  password change.
- When a rule change, an unlink or a removed provider takes sign-in from
  someone, their sessions end, and with no password and no other sign-in
  left their tokens and connected apps are revoked; `kipp auth set`,
  `kipp auth remove` and `kipp user unlink` name them first and need
  `--yes`.
- Sudo mode by a fresh sign-in at the provider: the page that asks for
  the password offers "Confirm with <label>" for each provider the user
  holds an identity of, and the password form only to a user who has a
  password. kipp asks with `max_age=0` and takes only an `auth_time` at
  most 5 minutes old, for the session that started it; the refused form
  is kept meanwhile and made or refilled as after a right password. A
  sign-in straight to the consent page of `--mcp-oauth` counts as sudo
  only with such an `auth_time`.
- `kipp user link <user> --provider <name> --email <e>` links a user
  ahead to the first sign-in through a provider with that verified email;
  `kipp user unlink` removes a user's identities and pending links of a
  provider and ends their sessions; `kipp user list` shows both.
- The Admin page **Sign-in** does in the browser what `kipp auth` does:
  each provider with its rules, how many users are linked to it and the
  redirect URI to register, and forms to add, change, give a new client
  secret and remove, in sudo mode. A user's page lists their identities
  and pending links, with Unlink and a form to link them ahead. A change
  that takes sign-in from someone, and every removal, names who first and
  waits for a confirmation. The Account page lists one's own identities.
- `tags.keep: {builds, days, artifacts_days}` of a multibranch or owner
  job holds its tag builds to a rule instead of kipp keeping every green
  one: the newest `builds` stay whole, any other loses its artifacts after
  `artifacts_days` and is removed after `days`. Tag builds kipp kept
  before are put back under it; one kept by hand stays. The storage report
  of the API has it as `tags_keep`.
- An engine's ssh key and TLS files may be `secret:<NAME>`, a file secret
  of kipp's, from `kipp engine add`/`set`, the server's `--ssh-key` and
  the Runners page, whose Add an engine form now takes TLS too and offers
  the file secrets. The secret is checked when it is set (set, a file
  secret, the key or certificate the field stands for), unsealed in memory
  when kipp dials, and given to no stage: a build whose job names it ends
  before it starts.
- A standing runner is renamed with `kipp runner set <name> --name <new>`
  or the Name field of its Edit form on the Runners page. kipp knows a
  runner by an id of its own, so a renamed runner keeps its token, stays
  connected and finishes what it runs.
- The MCP tool `get_build` lists what each metrics guard of the build found
  (`guards`), so a model can tell why a build ended unstable, and the new
  tool `wait_build` waits up to 60 seconds for a build to end and answers as
  `get_build` does.
- `kipp serve --tls-listen <addr>` adds a listener that serves the same
  pages and API over HTTPS, with `--tls-cert` and `--tls-key`, or else a
  self-signed certificate for `localhost`, `127.0.0.1`, `::1`, its host and
  `--base-url`'s, kept in `<data>/tls/cert.pem` and made anew a month
  before it ends. `--listen` stays plain HTTP.
- Four MCP tools that read: `read_artifact` reads a text file a stage kept,
  by the byte; `search_log` finds the lines of a stage's log that match a
  regular expression, each with the offset `read_log` reads on from;
  `compare_builds` says what changed since an earlier build (parameters,
  commit, stages, tests newly failing and fixed); `test_history` lists a
  job's tests over its last builds, the ones that flip first.

- A stage's `problems` key: `match:` regular expressions of lines the
  build's page marks as problems, and `builtin: false` to turn off the
  rules that read a line's words. A pattern that does not compile, or that
  the page would read differently, fails the load naming the stage. The
  page runs the patterns in a worker apart from the page and turns them
  off when it leaves a line unanswered for 3 seconds, so a pattern that
  backtracks for minutes (as one from a fork's pull request may) cannot
  hang the tab.
- The build's page reads GitHub Actions' workflow commands: `::error` and
  `::warning` are problems, drawn as their level, title, message and
  place; `::notice` and `::info` are information; `::debug` lines are
  hidden behind Show debug; `::group::` and `::endgroup::` make a
  section, closed once it ends, whose title counts its problems and which
  the walker opens. See docs/builds.md.
- A stage masks a value of its own in its log by printing
  `::add-mask::<value>`, the workflow command of GitHub Actions: from that
  line on the value is `***` in every line of the stage, on the server,
  before the bytes are stored, streamed or downloaded, and the line itself
  is kept as `::add-mask::***`. A value shorter than 8 characters is
  refused with a `::warning::` line. No command is acted on between
  `::stop-commands::<token>` and `::<token>::`. See docs/accounts.md.
- `side_builds: {params: {<param>: [<values>]}}` marks the builds of a job
  whose params hold for it as side builds, e.g. a nightly build of the
  default branch with a param that only runs extra stages: such a build
  posts no commit status, so it never paints the commit in place of its
  ordinary build, and starts no job that runs `after:` this one. A
  multibranch job's children and an owner job's repos have their job's
  rule; a rule that holds for a build given no params is refused.
- A standing runner has a weight, an integer that is 0 until set: of the
  runners that match a stage and have a free executor, the highest weight
  takes it, and equal weights keep the runner idle longest first. A stage
  still never waits for a heavier runner that is busy or offline. Set it
  with `kipp runner add --weight N`, `kipp runner set <name> --weight N` or
  the Runners page's Change form; `kipp runner ls`, the Runners page, the
  queue's heading and `GET /api/v1/admin/runners` (`weight`) and
  `GET /api/v1/queue` (`runners[].weight`) show it.
- A job whose newest 5 finished builds are all green is no longer listed as
  flaky on the overview, however often its colour changed before: a fixed
  job leaves the Flaky section as soon as it has been green five times in a
  row. `kipp serve --flaky-quiet <n>` sets the five, 0 turns the rule off.
- A stage takes `locks:` too, held only while it runs: a deploy can lock
  `production` around its `deploy` stage and leave the lock free while its
  build and tests run. Stage locks and job locks are one set of names and
  exclude each other. A stage takes all its locks at once before it is
  given an executor or a place, holds nothing while it waits, gives them
  back as it ends however it ends, and takes a freed lock before a queued
  build. A stage whose wait for another build's job lock would never end,
  since that build waits for one of its own, fails at once. A stages file
  in a repo (`source`, `.kipp.yml`) may take only the locks its job grants
  in the new `stage_locks` key, which an owner job's `owner.repos` can set
  per repo; a build whose file names another fails before any stage runs.
  The queue and the build's page say which lock a stage waits for and who
  holds it; `GET /api/v1/queue` gives a running build's
  `waiting_stage_locks`, and a job's detail its `stage_locks` and
  `locked_stages`. See docs/jobs.md.
- `kipp job mv <name> <new name>`, `POST /api/v1/jobs/<name>/rename` and
  Rename on a job's edit page rename a job and keep its history: builds
  with their numbers, logs, artifacts, test results, metrics, the build
  counter, versions, permissions, secret scopes and the webhook secret
  move in one transaction, and so do an owner or multibranch job's repos
  and children. Links and webhook deliveries by the old name lead to the
  new one. A name in use, or a queued or running build, refuses it. A job
  version's `how` may be `rename`, and a job policy is told
  `KIPP_POLICY_CHANGE=rename`. The schema gains a migration. See
  docs/jobs.md.

Changed:

- Quiet holds nothing back while a build that started before it still
  runs its stages: queued builds start, triggers are taken and webhooks
  are built as usual, and a safe restart, an upgrade, a compact and
  `kipp quiet on --wait` wait for those builds too. Once no build from
  before quiet runs, it holds back as before. One long build no longer
  keeps every other job's builds and deploys waiting, nor a build it
  waits for itself, for as long as it runs.

- A build that is not a release carries 7 hex digits of its commit,
  `latest-r<N>-<commit>`, as `git log --oneline` shows it; it carried 12.
  A name with 12 is still accepted.

- A stage's `ran_on` in a build of the API, and the On column of the
  build's page, is empty for whoever is not an admin, as the queue already
  hides the names of runners and engines; the MCP tool `get_build` leaves
  it out for them.
- A stage with `tests_failed` whose JUnit report cannot be read ends as
  `tests_failed` says, and its log says which file and why; before, it
  counted as no failed test. JUnit files in ISO-8859-1, US-ASCII and
  windows-1252 are read.
- `keep.builds` counts ended builds: one queued or running no longer takes
  the place of one of the newest kept.
- Two jobs that take GitHub deliveries and whose names differ only in
  `-`, `.` and `_` (`a-b` and `a_b`) are refused at load: both would be
  signed with the secret `GITHUB_WEBHOOK_A_B`. A job file whose ending is
  `.yml` in another case (`deploy.YML`) is refused with the name to give
  it instead of being ignored, as `.yaml` is. `source.path` and a stage's
  `junit` that leave their directory, a key of `tags` or `tags.keep`
  written twice, and two `owner.repos` that differ only in case are
  refused at load too. A reload of a jobs directory that holds one of
  these is refused.
- No new user may be called `kipp`, the name kipp keeps its own tag
  builds under.
- An engine stores no file its URL never reads: `kipp engine add`/`set`
  and the Runners page refuse an ssh key on an engine that is not
  `ssh://` and TLS files on one that is not `tcp://`. An engine that has
  one from before is changed again once `--ssh-key ""` or the `--tls-*`
  flag clears it.
- A secret an engine reads is not unset or deleted while the engine names
  it, and is set again only as a file of the kind the engine needs, from
  `kipp secret`, the API and the Secrets page alike. `kipp serve` refuses
  to start when `--ssh-key secret:<NAME>` names no ssh key of kipp's.
- `kipp serve`, `kipp secret set` and `kipp engine` refuse to make a new
  `secret.key` in a data directory whose secrets were sealed with one that
  is missing: a server whose key was lost does not start until the key is
  put back or the secrets are removed.
- A form over the size a page reads is answered 413 and told it is too
  large, not that it is out of date.
- `DELETE /api/v1/admin/storage/jobs/{name}` answers 400 for a name that
  is not one path element (it was 500, with an audit row). `POST
  /api/v1/admin/quiet/rerun` changes no build when one of the list cannot
  run again. A `HEAD` of `/queue/events`, of a stage's `log/events` and of
  a build with `wait=true` answers at once and holds no stream. The
  runner's routes answer 503 when the server could not look a token up or
  is stopping, and the runner asks again.
- The remote `origin` kipp leaves in the workspace of a pull request's
  build is the clone URL without its credentials, and those are masked in
  every log of the build, not the clone's alone.
- The example systemd unit sets `KillMode=mixed`, so that a stop signals
  kipp once.

- The Runners and Secrets pages edit a row from its last column, in a
  form that opens over the page instead of pushing the rows below down,
  and a runner's or engine's labels are entered as tags with an x to
  remove each and suggestions from the labels already in use. Change
  links and buttons say Edit and Update.
- Quiet starts no build, a queued one included: a build queued before
  quiet began stays queued (the Queue page says it is held while kipp is
  quiet, `waiting` is `quiet` in the API) and starts when quiet ends or
  after the restart, through which it stays queued. A safe restart, an
  upgrade, a compact, `kipp quiet on --wait` and `idle` in
  `GET /api/v1/admin/quiet` wait for the running builds alone. Before, a
  queued build still started while quiet, which the banner denied.
- `kipp quiet status` and the banner every page shows while quiet say
  since when the server is quiet.
- An upgrade without a safe restart says that only the running builds end
  as `lost` and the queued ones stay queued; it said the queued ones were
  lost too.
- A build that is not a release is named `latest-r<N>-<commit>`, N being
  the number of commits in its history, so builds sort by age at a glance;
  it was `latest-<commit time>-<commit>`. Building from a shallow clone,
  which cannot count, is refused.
- A build and a stage start when a stage is placed, not when the build
  leaves the queue: a stage's `started_at` is written when it is placed on
  a runner or given an executor, and a build's at its first stage placed.
  A stage that waits for a lock or to be placed keeps a null `started_at`
  (it reads `running`), so its duration and the build's "took", the
  queue-wait chart, the API's `started_at` and the MCP tools'
  `duration_seconds` no longer count the wait. A build that placed no stage
  (it failed in prepare, was cancelled or timed out while it waited) shows
  "queued" and its end, with no "started" or "took"; one whose every stage
  waits shows "queued" on the queue page and its own. The job's timeout
  still runs from when the build leaves the queue. Builds made before keep
  their stamps.
- A line of a log is a problem only on a sign that holds for any
  language: drawn in red or yellow, an `::error` or `::warning`, the
  `<path>:<line>: error:` form of compilers, a level word (`error`,
  `warning`, `fatal`, `panic`) as the line's first word, or a
  level field of a logfmt or JSON line; and the last line of a failed
  stage always is. A word anywhere else in a line (`TestParseError`,
  `errors.go`, `0 errors`, `FAIL`, `WARN`) no longer counts.
- Every login gets the `Secure` cookies `__Host-kipp_session` and
  `__Host-kipp_device`. The cookies `kipp_local_session` and
  `kipp_local_device` that a browser on the server's own machine got over
  plain HTTP are gone and no longer read: Chrome, Firefox and Edge keep the
  `Secure` cookie on `http://127.0.0.1` and `http://localhost`; Safari
  there needs `--tls-listen`. The overview's remembered tab is `Secure` too.
- A refresh token of `serve --mcp-oauth` used again within 30 seconds of
  its first use gets new tokens instead of ending the grant, so a client
  whose answer was lost, or that refreshes twice at once, stays signed in.
  A use after that still ends the grant.
- An MCP call that needs a scope the sign-in lacks is answered `403` with
  a challenge that names every scope the sign-in should hold, the ones it
  has among them (`scope="kipp:read kipp:build"`), so a client that asks
  for just those keeps what it had. An admin's call of a job tool without
  `kipp:jobs` is now such a `403` too, not an unknown tool. A tool the
  sign-in's scopes refuse says which scope it lacks, not that the user
  lacks a grant.
- `GET /oauth/authorize` answers a request with a fault (no PKCE, another
  resource, an unknown scope, a wrong response_type) with a page of its
  own instead of sending the error to the app's address: anyone can
  register an app with any https address, so kipp no longer redirects a
  user there before they chose. Only a denial on the consent page goes
  back to the app, as `access_denied`.
- The MCP tool `list_job_versions` refuses a `limit` outside 1 to 200, as
  the other tools refuse theirs, and the server's instructions tell an
  admin how the job tools are used.

- The MCP job tools refuse the etag `*`, which would change a job nobody
  read, and `read_log` holds a tail to `limit_bytes` (64 KiB by default) as
  it does a byte range, so a tail of long lines no longer fills a model's
  context with 256 KiB.

- The overview opens on the tab picked last in that browser, on Now when
  none was, whatever is failing, and no longer shows the `N failing` /
  `N unstable` / `Nothing failing` line above its tabs: the tab counts say
  it. `/?tab=<name>` still opens that tab.
- The Overview no longer shows the "N pull requests and branches red" line
  under Failing, Unstable and Flaky: it linked to a list that does not show
  them. The `hidden` counts stay in `GET /api/v1/overview` and the MCP
  `overview` tool.
- The job list's status tabs (All, Failing, Unstable, Running, Disabled)
  load their list when clicked, on a group's list too, and the address
  never changes: a reload goes back to All, `/jobs?status=<v>` still opens
  that tab, and the refresh keeps the open tab. The name filter stays and is
  applied to the new list. The tabs are `role="tab"` links that move with the
  arrow keys, Home and End.
- The Metrics page lists its stores in a box that scrolls under a fixed
  header, as the tables of a store already do.
- The overview shows Now, Failing, Unstable and Flaky as the tabs of one
  section, each with its count, and loads a tab's panel when it is clicked;
  it opens on Failing when any job is failing, otherwise on Now, and keeps
  the open tab through its refresh. The 24 hours / 7 days switch of the
  graphs loads the graphs alone. Neither puts anything in the address. The
  ended builds are a table of their own, Recent, under Now here and on the
  queue page. The user menu has one line between the name and the admin
  group and one before Log out.
- Sudo mode lasts 2 hours instead of 10 minutes, still counted from the
  moment the password was given: a change to logins, tokens, grants,
  secrets, GitHub Apps or jobs asks for the password once a sitting.
- Changing, enabling, disabling and removing an engine or a standing
  runner, setting the built-in runner's limit and removing cache entries
  no longer ask for the password: an admin makes them in their own browser
  session. Adding an engine or a runner and a runner's new token still ask;
  an API token still makes none of them.
- The Storage page is the Housekeeping page, at `/admin/housekeeping`; the
  old address leads to it. It opens at once and each section (disk and
  database, compact, recommendations, data directory, tables, jobs,
  self-check, disk floor) loads by itself, so that the walk of a big data
  directory holds back only what needs it. Recommendations, Data
  directory, Database and Jobs are tabs, each table in a box that scrolls
  under its header, and the page remembers the last tab in the browser (a
  link such as `#jobs` opens that one); Compact and Self-check sit side by
  side, one per line on a narrow screen. The API is unchanged.
- In the user menu the name leads to the Account page, and the "Account"
  item and the "Admin" label are gone. Admins find a new Deleted jobs item
  there: the Deleted jobs page now also lists the jobs whose file is gone
  and whose builds stay, with their last build and how many builds are
  kept. The "Removed" menu in the header and the removed jobs at the end of
  the Jobs page are gone, and `/jobs?only=removed` leads to that page. A
  user who is not an admin no longer gets a list of removed jobs, and keeps
  the page of one by its address. The API is unchanged.
- The builds of a job whose file is gone are kept 7 days from when they were
  queued, not 90 (still no more than the newest 100). This covers the builds
  of gone multibranch branches and pull requests too. The next sweep after an
  upgrade removes those older than 7 days; builds kept by hand stay.
- The overview's and `/queue`'s "Now" table, under what runs and waits, lists
  the 10 builds that ended last, of every status, in the jobs the viewer may
  view. Its heading is "Now" with the counts of what runs and waits. The API
  and the MCP tools are unchanged.
- On a phone, an ended build in "Now" says how it ended ("failed 1m ago") in
  the colour of that status, where it said only "ended".
- A hook (`on_success`, `on_failure`, ...) runs on the server, so its
  environment is the server's first: a stages file's `env:` and a stage's
  `KIPP_ENV` values only add names to it and never change one the job,
  `_vars.yml`, `--pass-env`, a param or a secret sets, and `PATH`, `HOME`,
  `LD_*`, `GIT_*` and the like are never taken from them. Stages get what
  they got before.
- A param named twice under `params:` is refused, as a stage named twice is.
- The daily sweep leaves the builds of jobs with no job file alone, and
  logs an error, when the job set is empty or more removed jobs would lose
  builds than the set has jobs: a jobs directory that is empty by mistake no
  longer costs every job its history. Remove now on the storage page still
  removes them.
- Each job keeps its newest 1000 activity lines, and a removed job's
  activity goes with its last build.
- A webhook delivery is read by one of four readers, at most two for one
  client address, and waits up to 3 seconds for a free one before 503.
- `/oauth/register` has a rate of its own: ten registrations in a row for a
  client address, then one a minute, where the wait grew to 15 minutes. A
  full table of clients makes room by removing the client unused longest
  that no grant names.
- A request body must arrive within 30 seconds, but for a runner's and a
  cache's uploads and the webhooks, which have their own bounds.
- The MCP tool `wait_build` counts among a user's 16 open streams and is
  refused past them.
- A second `kipp serve` on a data directory that is being served exits with
  1 before its launcher touches a pending upgrade there.
- Engine containers are labelled `kipp.server` with an id of the data
  directory, not the base URL: two servers that shared a Docker engine and a
  base URL removed each other's build containers. A container started by an
  earlier build is not removed by this one.
- A cache restore prefix matches keys in its own letter case only.
- The image tag `latest` is the build of `main` alone: a release no longer
  moves it.
- `examples/proxy`: nginx and Caddy pass a runner's log on as it comes and
  put no cap on a runner's request.

Fixed:

- A delivery kept while quiet for a job that lost its `triggers.webhook`
  before quiet ended no longer stops the server at the replay, and at
  every start after it.
- A job could be given the secret the server's `--ssh-key` names. A build
  that asks for no secret no longer fails when the engines cannot be
  listed.
- A runner whose token the server could not look up, the database being
  busy, was refused as if the token were wrong: it ended what it ran and
  exited. A runner whose `done` was answered into a lost connection said
  it again, was told the stage was gone and removed the workspace the
  build's next stage needed. Workspaces to remove that a claim could not
  be written with are in the next claim.
- A build kept by hand while a sweep was removing its job's old builds
  was removed with them. A password's hash renewed at login could undo a
  reset made at the same moment. Free disk room was miscounted on a Linux
  file system whose block and fragment sizes differ. Under the disk floor,
  an empty job set no longer has every workspace removed.
- `systemctl reload` (SIGHUP) while a new version is being tried no longer
  calls off the return to the old one when the new one never serves, and
  one during a migration no longer ends the server. What an install that
  was cut short left in `<data>/bin` is removed after a week.
- Two adds of one runner, engine or user name at once: one wins and the
  other is a conflict (a runner's or engine's was replaced, a user's was a
  500). An edit of a runner keeps a token set meanwhile, and an edit of a
  runner or engine removed meanwhile does not bring it back.
- A form posted with its CSRF token in the `X-CSRF-Token` header was read
  as empty by the pages that take lists (a user's grants, a secret's
  scopes). An App made at GitHub is no longer lost when kipp cannot keep
  its key: the key's directory is tried before GitHub is asked.
- The check a stage's `reuse` makes of its work tree ran git with the
  server's whole environment and with whatever program the work tree's
  own git config named; it now runs with a stage's environment and runs
  none. A `reuse.fingerprint` command runs in the server's `--shell`.
- An engine removed or disabled while it ran containers is still reached
  to end and sweep them, and a removed one leaves the list once they are
  gone. The program of `--job-policy` is stopped with the children it
  started. A first start of two processes at once no longer leaves an
  empty `secret.key`, and a kept TLS key open to others is closed to them.
- `kipp runner` with `--url` and a flag value that is `add`, `set`,
  `token`, `rm` or `ls` was taken for the admin command. The help of `kipp
  run --wait` said a build whose output could not be read exits 1; it
  exits by how the build ended.
- The API description lists the 413 of every operation that reads a body
  and the 304 of an artifact's file.
- The merge kipp makes of a pull request into its base is made by
  `kipp <kipp@localhost>` even when the server runs with `GIT_AUTHOR_*` or
  `GIT_COMMITTER_*` in its environment, which git puts before the identity
  kipp gives it.
- An MCP call the client gave up on, such as a `wait_build` it cancelled,
  is no longer logged as a server error.

- Stages of one build that run at once on one runner, or in one container,
  no longer share a workspace and write into each other's files: each stage
  there has `$KIPP_WORKSPACE` of its own, `<job>/<number>/<stage>/` under
  the runner's workdir (`<stage>/` under a container's). A stage that needs
  exactly one stage, and is the only one that needs it, still carries on in
  that stage's workspace. `artifacts_from` and the removal of the build's
  directory when the build ends are as they were.
- An `after` trigger that comes while the server is quiet, from a build that
  ends then, is no longer lost: it is kept in the database and runs when
  quiet ends, or at the next start when the server is restarted meanwhile.
  The database gains a table `pending_afters`.
- A cron fire refused while the server is quiet is kept in the database too,
  so a restart that follows the quiet no longer loses it: the job runs once
  at the next start, however many fires were refused. The database gains a
  table `pending_crons`.
- "Restart now" after an upgrade from a version that itself ran from the
  data directory starts the new version, where the older launcher served.
- A backup from before a version that was healthy is never put back by a
  later start, even when recording the upgrade's success failed.
- A server stop or restart no longer hangs while a stage runs on a runner or
  in a container; the build ends `lost`, as the others do.
- A build queued behind one a restart stops to run again stays queued and
  starts after the restart, where it started and was lost; a build
  cancelled by hand that was still ending is not run again.
- A stage given to a runner that goes offline before taking it is placed
  again instead of failing.
- A slow GitHub no longer holds up triggers, starts and cancels while a
  commit status is posted.
- A webhook delivery that met the quiet just after it was checked is kept
  (or answered 503), not answered 500 and lost; one answered 5xx can be
  sent again, where Redeliver was refused as a duplicate for 30 days.
- A reload that removes a multibranch job between two looks of the scanner
  no longer ends the server.
- A cache restore refuses a link whose target climbs out through another
  link, and a directory where a link is.
- A cache key of 248 to 512 characters saves; it failed every time.
- Half-written cache files a crash left are removed by the daily sweep.
- A cron step larger than its field (`*/9223372036854775807`) no longer
  panics the loader.
- A data directory whose path holds `?`, `#` or `%` opens its own database.
  A server that ran on such a path kept its database at the path cut short
  at that character; move it into the data directory before starting this
  build.
- A loopback `redirect_uri` with a user, a password or a fragment is
  refused at `/oauth/authorize` as it is at registration.
- The MCP tool `search_log` stops when its caller is gone.
- The page that creates a job answers 403 to someone who may not, before it
  reads the text they sent.
- `scripts/check-version.sh --release` refuses a tag with leading zeros
  (`v01.2.3`), as the update check does.
