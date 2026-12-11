# Commands

`kipp <command> -h` prints a command's flags. A flag is written `-name`
or `--name`.

| Command | Does | Talks to |
|---|---|---|
| [`kipp serve`](#kipp-serve) | Runs the server: web, API, scheduler and runner. | |
| [`kipp check`](#kipp-check) | Checks a jobs directory. | nothing |
| [`kipp migrate`](#kipp-migrate) | Brings the database of a data directory no server runs on up to this kipp's schema. | the data directory |
| [`kipp reload`](#kipp-reload) | Has a running server read its jobs directory again. | the server |
| [`kipp quiet`](#kipp-quiet) | Stops a running server taking builds, before a restart. | the server |
| [`kipp db`](#kipp-db) | Compacts a running server's database. | the server |
| [`kipp upgrade`](#kipp-upgrade) | Upgrades a running server to the latest release, or back to the version before. | the server |
| [`kipp run`](#kipp-run) | Starts a build, and optionally waits for it. | the server |
| [`kipp job`](#kipp-job) | Reads, changes, exports and restores a server's jobs; imports job files into the store. | the server, or the data directory |
| [`kipp user`](#kipp-user) | Adds, changes and lists users and their grants. | the data directory |
| [`kipp token`](#kipp-token) | Makes, revokes and lists API tokens. | the data directory |
| [`kipp secret`](#kipp-secret) | Sets, scopes, removes and lists secrets. | the data directory |
| [`kipp auth`](#kipp-auth) | Adds, changes, lists and removes the OpenID Connect providers people sign in through. | the data directory |
| [`kipp engine`](#kipp-engine) | Registers the Docker engines containers run on. | the data directory |
| [`kipp runner`](#kipp-runner) | Runs a standing runner, or registers them. | the server, or the data directory |
| [`kipp metrics`](#kipp-metrics) | Checks a stage's guards; reads and changes what metric stores remember. | the stage, or the data directory |
| [`kipp cache`](#kipp-cache) | A stage's keyed cache; lists and removes entries. | the server, or the data directory |
| `kipp version` | Prints the version, and on a second line where the binary was installed from. | nothing |

**Talking to a server.** `reload`, `quiet`, `db`, `upgrade`, `run` and `job` (but `job import`) take `--url` (else
`$KIPP_URL`, else `http://127.0.0.1:8085`) and `--token` (else
`$KIPP_TOKEN`, else the file `$XDG_CONFIG_HOME/kipp/token`, mode 600). An
argument shows in the process list, so prefer either of the others.

**Working on the data directory.** `user`, `token`, `secret`, `auth`, `engine`,
`runner add|set|token|rm|ls`, `metrics put|forget|ls`, `cache ls|rm` and
`job import`
open the database in `--data` themselves, on the server's machine, as the
user the server runs as, while it runs or not. Only `kipp serve` makes the
data directory; these refuse one that does not exist, and one whose
schema is not theirs ([Upgrading](operations.md#upgrading)). A running
server takes a change to engines, runners and jobs at its next reload; users,
tokens and secrets at once. Every change they make is a row of the audit
with the actor `cli`.

**Exit codes.** Unless a command says otherwise: 0 is success, 1 a
failure, 2 a command line it would not take, 3 a token the server
refused.

## kipp serve

```
kipp serve --data <dir> [--jobs <dir>] [--job-edits store|files|off] [flags]
```

Stays in the foreground and logs to stderr. `SIGHUP` re-reads the jobs
directory, as `kipp reload` does. `SIGINT` and `SIGTERM` stop the server;
a build running then ends as `lost`. A second one kills a server that is
still stopping, and leaves what its stages started running; so does a
crash. The next `serve` on the data directory kills what it finds of
those stages before it runs anything. One server at a time uses a data
directory.

| Flag | Default | Does |
|---|---|---|
| `--data <dir>` | required | The data directory: the database, the secrets' key, logs and workspaces. Made, mode 700, if it is not there ([The data directory](operations.md#the-data-directory)). |
| `--jobs <dir>` | none | The directory of job files; required with `--job-edits files` or `off`. |
| `--job-edits <mode>` | `store` | What a change of a job through kipp does: `store` keeps it in the database, `files` writes the job file, `off` refuses it ([Changing jobs through kipp](jobs.md#changing-jobs-through-kipp)). On its first start in `store` mode a data directory that never held a job of the store or a build, serving no job, gets two example jobs, `hello` and `hello-schedule`, once ([The example jobs](jobs.md#the-example-jobs)). |
| `--job-policy <program>` | none | A program that may refuse a change of a job made through kipp, run as `<program> <dir>` on the job set the change would leave ([Job policy](jobs.md#job-policy)). Any exit but 0 refuses the change; `kipp job import` and a load do not run it. |
| `--job-policy-timeout <duration>` | `60s` | How long `--job-policy` may run; past it the change is refused. |
| `--listen <addr>` | `127.0.0.1:8085` | The address to listen on, in plain HTTP. |
| `--base-url <url>` | `http://<listen>` | The URL stages see as `KIPP_URL`. Build links, commit statuses' links, webhook URLs, GitHub App manifests and signing in through a provider need it given. |
| `--executors <n>` | 4 | The built-in runner's limit: stages the server runs itself at once, each build's prepare counted while it runs, until an admin sets one (Runners page, `kipp runner set built-in`), which is kept over it; 0 runs none ([Each runner has its own limit](runners.md#each-runner-has-its-own-limit)). |
| `--flaky-flips <n>` | 4 | Changes of colour among a job's last 20 finished builds (at least 5 needed) that put it in the front page's Flaky section; 0 hides the section. |
| `--flaky-quiet <n>` | 5 | Newest finished builds that, all green (unstable counts), take a job out of the Flaky section whatever its flips; 0 turns the rule off. |
| `--shell <sh>` | `sh` | The shell that runs stages, as `<shell> -c <command>`. |
| `--session-ttl <d>` | `720h` | How long a browser login lasts. |
| `--timezone <zone>` | the host's | The IANA zone a cron is read in when its job names none, and the pages' zone. |
| `--pass-env <names>` | `PATH,HOME,USER,LOGNAME,SHELL,LANG,LC_*,TZ,TMPDIR` | The server's environment variables a stage is given: names, `NAME_*` for a prefix, `*` for all. |
| `--client-ip-header <name>` | none | The header a proxy puts the client's address in, like `X-Forwarded-For`; failed logins are then counted by client too. |
| `--trusted-proxy <cidrs>` | `127.0.0.0/8,::1/128` | The proxies whose `--client-ip-header` is believed. |
| `--github-api <url>` | `https://api.github.com` | GitHub's API, for scans, commit statuses and webhooks (GitHub Enterprise has its own). |
| `--default-runs-on <labels>` | none | Where a stage with no `runs_on` goes on a server with `--executors 0`. |
| `--runner-env <names>` | none | The server's variables, by name, a stage on a runner is also given. |
| `--runner-url <url>` | `--base-url` | The URL a container's runner dials, and stages on runners reach the cache at. |
| `--runner-listen <addr>` | none | A second listener for `/api/v1/runner/` and `/api/v1/cache/` alone. |
| `--tls-listen <addr>` | none | A second listener that serves the same pages and API over HTTPS, for a browser that keeps a `Secure` cookie only over HTTPS (Safari on the server's own machine), or a demo without a proxy. `--listen` stays plain HTTP for the command line, stages and runners ([The web UI and logins](accounts.md#the-web-ui-and-logins)). |
| `--tls-cert <file>` | none | The certificate (PEM, the chain after the leaf) `--tls-listen` answers with, with `--tls-key`. Without either, `--tls-listen` makes a self-signed certificate for `localhost`, `127.0.0.1`, `::1`, its own host and `--base-url`'s, kept in `<data>/tls/cert.pem` and made anew a month before it ends or when a name is missing. |
| `--tls-key <file>` | none | The private key (PEM) of `--tls-cert`. |
| `--ssh-key <file>` | the user's own under `~/.ssh` | The private key for `ssh://` engines that name none, or `secret:<NAME>` for a file secret. |
| `--artifacts-max <size>` | `50GB` | The most every build's artifacts come to; past it the oldest builds' are removed. |
| `--cache-max <size>` | `20GB` | The most every cache entry comes to; past it the least recently restored are removed. |
| `--mcp` | off | Serve an MCP endpoint at `/mcp` for Claude and other MCP clients, authenticated by API tokens and limited to their users' grants ([The MCP endpoint](mcp.md)). |
| `--mcp-oauth` | off | Let MCP clients such as a Claude custom connector sign in by OAuth, served by kipp itself. Needs `--mcp` and `--base-url` as an `https://` origin (`http://localhost` for trying it) ([Connect Claude](mcp.md#connect-claude-claudeai-the-apps-claude-code)). |
| `--no-update-check` | off (also `KIPP_NO_UPDATE_CHECK=1` or `true`) | Do not ask GitHub for the latest release ([The update check](install.md#the-update-check)). Without it the server knows of no release to upgrade to. |

Once it listens, it prints one line on stdout, and a second one with
`--tls-listen`:

```
kipp v1.0.0 listening on http://127.0.0.1:8085, 3 jobs from /etc/kipp, data in /var/lib/kipp
kipp also listening on https://127.0.0.1:8443, with a self-signed certificate in /var/lib/kipp/tls/cert.pem
```

A release build first looks in `<data>/bin/`: it runs the binary an upgrade
left there when that is a higher release than the executable's own, and
carries out an upgrade or a rollback the server asked for before it
restarted. `KIPP_USE_BUNDLED_BINARY=1` in the environment keeps the
executable's own and skips both, so `kipp upgrade` is refused. A dev build
ignores `bin/`. See
[Upgrading](operations.md#upgrading) in Operations.

## kipp check

```
kipp check <jobs-dir> [--policy <program>] [--policy-timeout <duration>]
```

Reads a directory of job files and `_vars.yml`, as the server would,
with no server and no network, and prints `ok: <n> jobs` or every error.
Exits 0 when the directory would be taken, 1 when not, 2 on a wrong
command line. Secret scopes and a repo's stages file are not read: they
are checked when a build runs.

`--policy <program>` also runs the program as `serve --job-policy` runs it
([Job policy](jobs.md#job-policy)), on the directory, with the process's
own environment, `KIPP_POLICY_CHANGE=check` and `KIPP_POLICY_JOB` empty. A
policy that refuses fails the check (exit 1) and its output is printed.
`--policy-timeout` is `--job-policy-timeout` (default `60s`).

## kipp migrate

```
kipp migrate --data <dir>
```

Brings the database in `--data` up to the schema of this kipp, as
`kipp serve` does when it starts, and prints `ok:` with the schema it went
from and to. It takes the data directory's lock first, so it refuses one a
server runs on, and it refuses a directory with no database (exit 2). Like
`serve`, it keeps the database as it was beside it before it changes it.
`kipp upgrade --dry-run` runs the new release's `migrate` on a copy of the
database, to find a migration that fails before the real upgrade does.

## kipp reload

```
kipp reload [--url <url>] [--token <token>]
```

Has a running server read its jobs directory again, as `SIGHUP` does,
with an admin's token. Prints `reloaded`, or the errors of a directory
that was refused (the server keeps the jobs it had) and exits 1.

## kipp quiet

```
kipp quiet on [--wait [--timeout <duration>]] | off | status | rerun <job> <number> [--restart] [--url <url>] [--token <token>]
```

With an admin's token. `on` holds new builds back once no build that
started before it still runs, and starts and takes them as usual until
then; with `--wait` it returns once no build runs or waits, and at `--timeout` (default `2h`) it turns
quiet off again and exits 1. A running build of a job with
`rerun_on_restart: true` is not waited for: the counts say how many will
run again after the restart. `off` takes builds again; `status` says
whether the server is quiet and how many builds run and wait, and, once
quiet has waited 10 minutes for builds that may be waiting on something it
holds back, names them and the command that runs each again. `rerun` has
the restart stop the running build of `<job>` numbered `<number>` and run
it again after the start, for this quiet only; with `--restart` the server
restarts now, which it refuses while any other build runs or waits. See
[Restarting without losing builds](operations.md#restarting-without-losing-builds).

## kipp db

```
kipp db compact [--url <url>] [--token <token>]
```

With an admin's token. `compact` asks the running server to compact its
database and follows it to the end: it waits while quiet holds back new
builds and the running ones end, then prints `compacted: <before> to
<after> in <time>`, and says so when it turned on incremental
`auto_vacuum`. It exits 1 when the compact is refused (no room on the
disk, one already running) or fails; the server turns quiet off again
either way. See
[Compacting the database](operations.md#compacting-the-database).

## kipp upgrade

```
kipp upgrade [status] [--check] [--dry-run [<version>] [--json]] [--cancel] [--rollback] [--no-safe [--yes]] [--wait-timeout <duration>] [--url <url>] [--token <token>]
```

With an admin's token, upgrades the running server to the latest release,
as the Upgrade card on the Server page does ([Upgrading](install.md#upgrading)).
With no flag it makes the server quiet, waits for the builds to end, backs
up the data directory, restarts into the new version, and prints each step
until the version runs; the launcher puts the old version back if the new
one does not come up. The release is downloaded from the repository's
releases and its signature and checksum are checked first.

| Flag | Does |
|---|---|
| `--check` | Says whether a newer release can be upgraded to, and does nothing. |
| `--dry-run [<version>]` | Makes every check of the upgrade but the restart, and changes nothing: see below. The version, when given, must be the latest release. |
| `--json` | With `--dry-run`, prints the server's report as JSON (the answer of `POST /api/v1/admin/upgrade/dry-run`). |
| `status` | Says where an upgrade is: `upgrade: idle`, or the step, the two versions and, while it waits, how many builds run and queue. |
| `--cancel` | Cancels an upgrade that has not reached its backup; quiet is turned off again. |
| `--rollback` | Returns to the version before the last upgrade, with the data as the backup of that upgrade had it. Everything written since is lost. |
| `--no-safe` | Does not wait for the builds: it restarts at once, and the builds that run end as `lost`. Needs `--yes`. |
| `--yes` | With `--no-safe`, confirms that the running builds end as lost. |
| `--wait-timeout <d>` | How long the safe restart waits for the builds before it gives up, turns quiet off again and restarts nothing. Default `2h`. |

Exits 0 when the version runs (or for `--check`, `status` and `--cancel`
when they answered), 1 when the upgrade failed or was cancelled, 2 for a
command line it would not take (`--yes` without `--no-safe`, or two of the
modes), 3 for a token the server refused. It refuses with exit 1 in a dev
build, with the update check off, when there is nothing newer or the release
has no signature file, and where the data directory cannot be written; the
last says the lines that upgrade that kind of install by hand. It waits up
to 35 minutes after the restart for the server to answer.

`--dry-run` has the server find the release as the upgrade would, check
the room on the data directory's disk, download the release into a
temporary directory there and check its signature and checksum, run the
new binary's `kipp check` on the server's jobs directory and its
`kipp migrate` on a copy of the database (then `PRAGMA integrity_check` on
the copy), and count the builds a safe restart would wait for. It prints a
line per check, `passed`, `failed` with the reason, or `skipped` when a
check it needs failed:

```sh
kipp upgrade --dry-run
# dry run of the upgrade from v1.3.0 to v1.4.0, nothing was changed:
#   passed   release   v1.4.0 is the latest release and kipp can upgrade to it
#   passed   space     2048.0 MiB free in /var/lib/kipp, 180.3 MiB needed
#   passed   download  SHA256SUMS is signed by the release key, the archive matches it, ...
#   failed   jobs      the new version refuses the job files in /etc/kipp: exit status 1: ...
#   passed   migrate   a copy of the database migrated and passes its integrity check: ...
#   passed   builds    2 running and 0 queued: a safe restart waits for them in quiet mode first
# the upgrade would not go through: fix what failed and run the dry run again
```

Nothing on the server changes: no quiet mode, no backup, nothing in
`bin/` or `upgrade/` of the data directory, no restart, and its temporary
files are removed before it answers. It exits 0 when every check passed
and 1 otherwise, and waits up to an hour for the answer. One dry run runs
at a time. It needs both versions to know the dry run: the running server
drives it, and the new release's binary does the job check and the
migration.

## kipp run

```
kipp run <job> [-p KEY=VALUE]... [--param-file KEY=FILE]... [--wait] [--url <url>] [--token <token>]
```

Starts a build of the job, as the token's user, who needs `build` on it,
and prints `<job> #<n> queued (build <id>)`.

- `-p KEY=VALUE` gives a param, the value as written; repeat it.
- `--param-file KEY=FILE` gives a param whose value is all of a file. A
  `text` param takes the file whole; a `string` param is one line, so it
  refuses a file that ends in a newline.
- `--wait` prints the build's output as it runs, each line after its
  stage's name in brackets, and exits by how the build ended:

| Code | Meaning |
|---|---|
| 0 | The build succeeded, or ended unstable (one line on stderr then names the unstable stages). |
| 1 | The build ended and did not succeed. |
| 2 | A command line kipp would not take. |
| 3 | The server refused the token. |
| 4 | The build was queued and its end could not be learned (the server stopped answering, or no longer knows the build); it may still be running, and stderr says where to look. |

## kipp job

```
kipp job get <name>
kipp job put <name> [-f <file>|-] [--if-match <etag>]
kipp job edit <name>
kipp job rm <name> [--if-match <etag>]
kipp job mv <name> <new name> [--if-match <etag>]
kipp job history <name>
kipp job restore <name> <version> [--if-match <etag>]
kipp job resolve <name> file|edit
kipp job export <dir> [--force]
kipp job import <dir> --data <dir>
```

Every subcommand but `import` talks to a server, as an admin's token: a
job's YAML may hold what only an admin may read
([Changing jobs through kipp](jobs.md#changing-jobs-through-kipp)). What a
change does on the server (kept in its database, written to the job file,
or refused) is its `serve --job-edits`.

- `get` prints the job's YAML as it serves, comments and all.
- `put` creates the job, or replaces it, with the YAML of `-f <file>`, or
  of stdin without `-f` or with `-f -`. A replace sends the `ETag` of a read
  made just before, or `--if-match <etag>` when given, so that a change made
  in between is refused. A job the set would refuse is refused with every
  error, one to a line. It prints `job <name> created (<source>)` or
  `job <name> changed (<source>)`, the source being `store`, `file` or
  `store over file`.
- `edit` opens the job's YAML in `$VISUAL`, else `$EDITOR`, else `vi`, and
  sends what the editor leaves when it exits, over the `ETag` it read
  before. A buffer left unchanged sends nothing (`job <name>: no change,
  nothing sent`). When the server refuses the change (somebody changed the
  job meanwhile, or the set refuses it), the edited YAML is kept in its
  file and stderr names the path: edit again, or `put -f` that file.
- `rm` deletes the job, over a fresh `ETag` or `--if-match`.
- `mv` renames the job, over a fresh `ETag` or `--if-match`, keeping its
  history: its builds with their numbers, logs, artifacts, test results
  and metrics, its build counter, its versions and its permissions move
  to the new name, and so do the repos and children of an owner or
  multibranch job ([Renaming a job](jobs.md#renaming-a-job)). It prints
  `job <name> renamed <new name> (<source>)`, a line for each repo and
  child moved, and a `note:` line for what does not follow, such as the
  commit statuses GitHub already holds under the old name. A name in use,
  and a build of the job or of a child that is queued or running, refuse
  it.
- `history` prints each version of the job, newest first, one to a line:
  the version, the time (UTC), the author and how it was made, and
  `deleted` for a deletion ([History](jobs.md#history)). A renamed job's
  history holds the versions it had under its old name.
- `restore` makes the YAML of a version the job's newest version, and brings
  back a job that was deleted.
- `resolve` settles an edit that waits in conflict: `file` retires the edit,
  `edit` makes it over the file as it is now
  ([When a file and an edit meet](jobs.md#when-a-file-and-an-edit-meet)).
- `export` writes every job of the server into `<dir>` as `<name>.yml`
  (mode 600), the YAML each serves from the store or its file. `<dir>` is
  made when it is not there, in a directory that is. It refuses a directory
  that holds anything, unless `--force`, which removes the `*.yml` job files
  in it first and leaves every other file, `_vars.yml` among them. Every job
  is read before one is written, so a refusal leaves the directory as it
  was.
- `import` works on the data directory, as `kipp user` does: every job file
  of `<dir>` becomes a job of the store, with no file under it, version
  `import`, author `cli`. The directory is checked first as `kipp check`
  does, and the import is all or nothing: nothing is written when the
  directory has an error, or when the store already holds a job of one of
  its names. `_vars.yml` is not a job and is not imported. A running server
  takes the jobs at its next reload or restart
  ([Moving file jobs into the store](jobs.md#moving-file-jobs-into-the-store)).

| Code | Meaning |
|---|---|
| 0 | Done, or an edit left unchanged. |
| 1 | The server refused the change (a stale `ETag`, an error in the set, edits off, a conflict), had no such job, or the import was refused. |
| 2 | A command line kipp would not take, or `export` into a directory in use without `--force`. |
| 3 | The server refused the token, or the token is not an admin's. |

## kipp user

```
kipp user add <name> [--admin] [--password-stdin] --data <dir>
kipp user passwd <name> [--password-stdin] [--revoke-tokens] --data <dir>
kipp user admin <name> on|off --data <dir>
kipp user delete <name> --data <dir>
kipp user grant <name> <job> view,build,cancel [--jobs <dir>] --data <dir>
kipp user revoke <name> <job> --data <dir>
kipp user list --data <dir>
kipp user link <name> --provider <provider> --email <e> --data <dir>
kipp user unlink <name> --provider <provider> [--yes] --data <dir>
```

- `grant` replaces the user's grants on one job; `build` and `cancel` need
  `view` as well, or it exits 2 with the reason.
- `add` makes a user, an admin with `--admin`. It prints a generated
  password once, `<name> password: ...`, unless `--password-stdin` reads
  one from the first line of stdin ([Passwords](accounts.md#passwords)).
- `passwd` sets a new password the same way, and ends the user's browser
  sessions; `--revoke-tokens` revokes their tokens too. A password given
  on stdin that is the user's already changes nothing and prints
  `<name>: password unchanged`.
- `admin <name> on|off` makes a user an admin or takes it away, and
  refuses to take it from the last admin.
- `delete` removes a user with their grants, tokens and sessions, and
  refuses to remove the last admin.
- `grant` sets what a user may do on a job, replacing what they had;
  `revoke` takes it all away. With `--jobs <dir>` a job that is not in
  the job files is refused; without it the name is not checked, and the
  command says so.
- `list` prints each user, admin or not, their grants, their identities
  at sign-in providers (provider, email, last sign-in) and their pending
  links.
- `link` links a user ahead to a provider and an email: the first
  sign-in through that provider with that verified email becomes the
  user's identity there. An email pending for another user of the
  provider, or the email of another user's identity there, is refused
  (exit 2, naming that user), as are an unknown user or provider.
- `unlink` removes the user's identities and pending links of a provider
  and ends all of the user's sessions; with nothing to remove it says so
  and exits 0. When it takes the user's last sign-in and they have no
  password, their tokens and connected apps are revoked too, and it needs
  `--yes`.

## kipp token

```
kipp token create <user> --label <text> [--expires 30|90|365] --data <dir>
kipp token revoke <id> --data <dir>
kipp token list <user> --data <dir>
```

`create` prints the token once. `--expires` is the days it works for;
without it, until it is revoked. `list` prints each token's id, label,
when it was made and last used, and when it expires.

## kipp secret

```
kipp secret set <NAME> [--file <path>|-] [--user <user>] [--scope <scope>]... --data <dir>
kipp secret scope <NAME> --scope <scope>... --data <dir>
kipp secret unset <NAME> --data <dir>
kipp secret list --data <dir>
```

- `set` sets a `text` secret from stdin; with `--file` a `file` secret
  from that path (`-` is stdin); with `--user` a `userpass` secret for
  that user, the password from stdin. `--file` and `--user` together are
  refused. Without `--scope` a new secret is `global`, and one that is set
  keeps its scopes.
- `scope` replaces a secret's scopes without its value: `global`,
  `group:<name>` or `job:<pattern>`, repeated.
- `list` prints each name, its kind and its scopes; never a value.

See [Secrets](accounts.md#secrets).

## kipp auth

```
kipp auth add <name> --issuer <url> --client-id <id> [--label <text>] [--allow-email <e>]... [--allow-domain <d>]... [--allow-claim <name=value>]... [--admin-email <e>]... [--create-users] [--no-check] --data <dir>
kipp auth set <name> [the flags of add] [--yes] --data <dir>
kipp auth secret <name> --data <dir>
kipp auth list --data <dir>
kipp auth remove <name> [--yes] --data <dir>
```

- `add` declares a provider: `<name>` is a job-style name, which the
  provider's addresses carry; `--issuer` is its issuer, `https://`, or
  `http://` on localhost or a loopback address; `--client-id` the client
  kipp has there; `--label` what its button says after "Sign in with"
  (default the name). The client secret is the first line of stdin. `add`
  reads `<issuer>/.well-known/openid-configuration` and refuses a provider
  whose document cannot be read in 10 seconds, names another issuer, or
  lacks an authorization endpoint, a token endpoint or a JWKS URI;
  `--no-check` skips that.
- `--allow-email`, `--allow-domain` and `--allow-claim` are who may sign
  in, each repeatable, and a provider needs at least one
  ([Signing in with OIDC](accounts.md#signing-in-with-oidc)).
  `--admin-email` and `--create-users` say what a sign-in may make.
- `set` changes the flags it is given and keeps the rest; a list flag
  replaces that list, and given empty (`--allow-email ''`) empties it. A
  new `--issuer` is read as `add` reads it.
- `secret` replaces the client secret, from the first line of stdin.
- `list` prints each provider with its issuer, client id, rules, admin
  emails and whether it creates users; never its secret.
- `remove` removes a provider.
- A `set` or `remove` that takes sign-in from someone prints each user it
  takes it from and exits 2 having changed nothing, unless `--yes` is
  given ([When sign-in is taken away](accounts.md#when-sign-in-is-taken-away)).

A flag that breaks its rule exits 2 with a message naming the flag, and
nothing is changed.

## kipp engine

```
kipp engine add <name> --docker <url> --labels <a,b> [--max N] [--ssh-key <file>|secret:<NAME>] [--tls-ca <file> --tls-cert <file> --tls-key <file>] --data <dir>
kipp engine set <name> [--docker <url>] [--labels <a,b>] [--max N] [--ssh-key <file>|secret:<NAME>] [--tls-...] [--disable | --enable] --data <dir>
kipp engine rm <name> --data <dir>
kipp engine ls --data <dir>
```

`--max` is how many containers it runs at once (default 1). `--disable`
takes no new container; what runs finishes. `--ssh-key` and each
`--tls-` file may be `secret:<NAME>`, a file secret read in memory and
given to no stage, checked when it is set
([Keys and certificates from secrets](runners.md#keys-and-certificates-from-secrets)). See
[Engines](runners.md#engines).

## kipp runner

```
kipp runner --url <server> --workdir <dir> [--token <token> | --token -] [--shell sh]
kipp runner add <name> --labels <a,b> [--executors N] [--weight N] --data <dir>
kipp runner set <name> [--name <new>] [--labels <a,b>] [--executors N] [--weight N] [--disable | --enable] --data <dir>
kipp runner token <name> --data <dir>
kipp runner rm <name> --data <dir>
kipp runner ls --data <dir>
```

With `--url` it runs a standing runner on this machine: it dials the
server, which says its name and labels, and runs the stages placed on it.
The token is `--token`, `-` to read it from stdin, or
`$KIPP_RUNNER_TOKEN`. It exits 3 when the server refuses its token and 5
when the server is another kipp version.

`add` registers a runner and prints its token once; `--executors` is how
many stages it runs at once (default 1, 0 for no limit) and `--weight` its rank in [placement](runners.md#placement): of the runners that match a stage and are free, the highest weight takes it (default 0). `set --name <new>` renames
it; the runner keeps its token and its connection, and what it runs
finishes. `set --disable`
drains it: it takes nothing new, and what it runs finishes.
`set built-in --executors N` sets the server's own limit, which a running
server takes at its next reload and keeps over `kipp serve --executors`. `token` gives it a new
token and ends the old one. See [Standing runners](runners.md#standing-runners).

## kipp metrics

```
kipp metrics check <glob>
kipp metrics put <store> --file <report.json> [--job <name>] --data <dir>
kipp metrics forget <store> [--metric <name> [--item <item>]] --data <dir>
kipp metrics ls [--store <name>] [--jobs <dir>] --data <dir>
```

`check` runs inside a stage and applies its guards; the others work on
what the stores remember. See [Metrics, Commands](metrics.md#commands)
for each and for `check`'s exit codes.

## kipp cache

```
kipp cache restore --key K [--restore-key PREFIX]... --path P... [--scope S]
kipp cache save    --key K --path P... [--scope S]
kipp cache hash    FILE...
kipp cache ls --data <dir>
kipp cache rm <id>... --data <dir>
kipp cache rm --scope <scope> --data <dir>
```

`restore`, `save` and `hash` run inside a stage, with the cache variables
kipp gives it. `restore` exits 0 on an exact hit, 1 on a miss (a prefix
hit, nothing, or any error) and 2 on a wrong command line; `save` exits 0
when the entry is kept or was there already, and 2 when it was not saved.
`hash` prints a SHA-256 of the files named, in the order given.

`ls` lists the entries the server keeps, the least recently restored
first; `rm` removes the entries with those ids, or every entry of a
scope, each a row of the audit. See [Cache](builds.md#cache).
