# The MCP endpoint

- [What it is](#what-it-is)
- [Turning it on](#turning-it-on)
- [What a caller may do](#what-a-caller-may-do)
- [The tools](#the-tools)
- [Connecting Claude Code](#connecting-claude-code)
- [Connect Claude (claude.ai, the apps, Claude Code)](#connect-claude-claudeai-the-apps-claude-code)
- [The sign-in routes](#the-sign-in-routes)
- [Limits](#limits)

## What it is

kipp can speak the [Model Context Protocol](https://modelcontextprotocol.io)
at `/mcp`, so that Claude (in a chat, on a phone, or Claude Code) can ask
what is red, read a failing log and start or cancel a build. It is the
same data and the same permissions as the [API](api.md), in tools a model
can call.

It is off unless you turn it on. Whoever deploys kipp chooses whether a
server gets one more remote surface.

## Turning it on

```
kipp serve --data /var/lib/kipp --jobs /etc/kipp --mcp
```

Without `--mcp`, `/mcp` is a path nothing serves, like any other, and no
MCP code runs. With it, `/mcp` is on `--listen` and never on
`--runner-listen`. It speaks streamable HTTP and keeps no session between
requests, so a restart or a revoked token never leaves one behind. A
reverse proxy in front must pass the `Authorization` header and `POST`
through, as it does for the API ([Operations](operations.md)).

Behind a reverse proxy or tunnel on the same machine, kipp sees every
request arrive on a loopback address. As a guard against DNS rebinding,
such a request must carry a `Host` of `localhost`, a loopback address or
the host of `--base-url`; any other `Host` is answered `403 Forbidden:
invalid Host header`. Give `--base-url` the public address, and the proxy
passes `Host` on as it is (or sets it to that host). A connection that is
not on loopback is not held to this, and the token is checked either way.

## What a caller may do

A caller authenticates with `Authorization: Bearer kipp_...`, an
[API token](accounts.md#tokens), checked by the same code as the API's
(its last use is recorded the same way). Sessions and cookies are not read
at all. A missing token is `401` with `WWW-Authenticate: Bearer`; an unknown,
revoked or expired one is `401` with `Bearer error="invalid_token"`.

A token acts as its user, so what the tools show and do is what that
user's [grants](accounts.md#users-and-grants) allow:

- An admin's token sees every job.
- The token of a user with grants on two jobs sees those two, in every
  list, in the overview and in the queue.
- A job the user may not view is "not found" to every tool, as in the API.
- `run_build` and `build_again` need the `build` grant, `cancel_build` the
  `cancel` grant.
- No tool touches users, tokens, secrets, engines, runners, caches, the
  quiet mode, reloads or metrics stores. Create the token of a user whose
  grants are just what you want Claude to have.

A build started or cancelled through MCP is recorded as the API records
one: trigger `api`, started by the token's user.

## The tools

Tool results are JSON. A failure is a tool error whose text says why, for
the model to read.

| Tool | Arguments | What it gives |
| --- | --- | --- |
| `overview` | `window` (optional: `24h`, the default, or `7d`) | What is failing, unstable, flaky (the jobs of files, default branches and tags only; `hidden` counts the pull requests and side branches each list left out), how each group stands, a summary of the graphs (what ended, the peak of builds running, the longest wait, each group's pass rate), and the queue. |
| `list_jobs` | `group` (optional) | Each job: group, description, disabled, schedule and next run, last build. |
| `get_job` | `job` | Parameters (name, default, choices) to pass to `run_build`, stages, schedule, concurrency, recent builds, and for a multibranch job its branches and pull requests. |
| `list_builds` | `job`, `limit` (10, at most 50), `cursor` | Builds newest first, with a `next_cursor` for older ones. |
| `get_build` | `job`, `number` | Status, cause, parameters, times, each stage's status and duration (from when it was placed; none for a stage that never was), what each metrics guard found (`guards`: the remembered and reported values, the verdict and how it ended the stage, which says why a build ended unstable), and a link when `--base-url` is given. |
| `wait_build` | `job`, `number`, `timeout_seconds` (30, at most 60) | Waits for the build to end, then answers as `get_build`; `complete` false when the wait ran out first. A wait counts among the 16 streams one user may hold at once, with the API's, and one more is refused. |
| `read_log` | `job`, `number`, `stage`, `tail_lines` (200, at most 2000) or `offset`, and `limit_bytes` (65536, at most 262144) | The tail of a stage's log, or a byte range, with the log's total size and whether the text was cut. Either is at most `limit_bytes`, so a tail of long lines has fewer lines than asked. Logs are as kipp stores them, secrets masked. |
| `test_results` | `job`, `number`, `limit` (50, at most 200) | Counts, then failures first, then skipped, then passed. |
| `list_artifacts` | `job`, `number` | The files each stage kept, with sizes. Not their content; `read_artifact` reads a text file. |
| `read_artifact` | `job`, `number`, `stage`, `path`, `offset` (0), `limit_bytes` (65536, at most 262144) | A byte range of a text file a stage kept, with the file's size and whether the text was cut, and its download address when `--base-url` is given. A file with a NUL byte in the range read is refused as not text, with that address. |
| `search_log` | `job`, `number`, `stage`, `pattern`, `ignore_case`, `max_matches` (50, at most 200) | The lines of a stage's log that match `pattern`, an [RE2](https://github.com/google/re2/wiki/Syntax) expression of at most 500 bytes: each line's number, the byte `offset` it begins at (`read_log` with that offset reads on from it) and its text cut at 500 bytes, and `total_matches` over the whole log. A line is matched by its first 1 MiB. |
| `compare_builds` | `job`, `number`, `base` (the job's build before `number`) | Both builds in brief, whether the commit changed, the parameters that differ, the stages whose status differs, the tests that fail in `number` and did not in `base` (`newly_failing`), those that failed in `base` and pass in `number` (`fixed`), at most 50 each, and how many still fail. |
| `test_history` | `job`, `builds` (20, at most 50), `name`, `limit` (50, at most 200) | The builds among the job's last `builds` that reported tests, newest first, and each test with its status in each (`absent` where it did not run), how often it failed and how often it flipped between passing and failing, those that flip the most first. `name` keeps the tests whose suite or name holds it, in any case. |
| `queue` | none | What runs and what waits, and why. |
| `run_build` | `job`, `params` | Starts a build; returns its number and link. An unknown or bad parameter is refused, as by the API. |
| `build_again` | `job`, `number` | Starts a build like an earlier one. |
| `cancel_build` | `job`, `number` | Stops a build that has not ended. |

The job tools below are for admins. They act through the same code as the
[API](api.md) and the pages, so a change is audited and kept as a version
(made through `mcp`, and `revert` for a restore, as in the API), and `--job-edits` rules them: with `off` the tools
that change a job are not listed.

| Tool | Arguments | What it gives |
| --- | --- | --- |
| `get_job_yaml` | `job` | The job's YAML as written, its `etag`, where it comes from and whether an edit waits in conflict. |
| `list_job_versions` | `job`, `limit` (50, at most 200), `before` | Versions newest first, with who made each and through what; `next_before` for older ones. Works for a deleted job. |
| `get_job_version` | `job`, `version` | One version with its YAML. |
| `create_job` | `yaml` | Makes the job its `name:` names. |
| `replace_job` | `job`, `yaml`, `etag` | Changes the job when `etag` is still its. A stale one is refused with the job's current YAML and `etag`; a YAML kipp refuses is answered with every error. The wildcard `*` that `If-Match` takes in the API is refused here, by every job tool, so a change is made only to what was read. |
| `delete_job` | `job`, `etag` | Deletes the job; its versions stay. |
| `restore_job` | `job`, `version`, `etag` | Makes a version the newest; `etag` is not needed for a deleted job. |

Who sees them: an admin whose credential may administer jobs, which is an
admin's API token, or an admin's sign-in that was granted `kipp:jobs`.
A user who is not an admin, and a sign-in without `kipp:jobs` (a read-only
one, or one with `kipp:build` alone), do not have the tools listed and may
not call them. Settling a
conflict between a file and an edit stays on the page and the command
line, where both sides can be read. `replace_job` and `delete_job` are
marked destructive, and no job tool is idempotent except the reading ones,
which are read-only.

The reading tools, `wait_build`, `read_artifact`, `search_log`,
`compare_builds` and `test_history` among them, are marked read-only. `run_build` and `build_again` are
marked not destructive and not idempotent, `cancel_build` destructive.

## Connecting Claude Code

Make a token for a user with the grants you want Claude to have
(`kipp token create <user>`, or the Account page), then:

```
claude mcp add --transport http kipp https://ci.example.com/mcp \
  --header "Authorization: Bearer $KIPP_TOKEN"
```

Any other MCP client that can send a header on a streamable HTTP
connection works the same way.

## Connect Claude (claude.ai, the apps, Claude Code)

A Claude custom connector signs in by OAuth, so that nobody pastes a token
into it. kipp is its own authorization server, and it is off unless asked
for:

```
kipp serve --data /var/lib/kipp --jobs /etc/kipp --mcp --mcp-oauth \
  --base-url https://ci.example.com
```

- `--mcp-oauth` needs `--mcp`, and `--base-url`, which is the address
  clients sign in at and the issuer of the tokens. It must be an `https://`
  origin with no path. `http://localhost` and `http://127.0.0.1` are
  accepted for trying it on one machine.
- claude.ai calls kipp from Anthropic's servers, even when you use it from
  your own browser or phone, so the base URL must be reachable from the
  internet over https. Claude Code runs on your machine and needs only a
  route from it.
- Without `--mcp-oauth` none of the routes below is served, they answer as
  any path nobody serves, and `/mcp` takes API tokens only, as before.

**Adding it to claude.ai.** In Settings, Connectors, Add custom connector,
give the URL `https://ci.example.com/mcp` and choose to sign in. Either
OAuth client option works: Claude's published identity (kipp reads the
client's details from the metadata document at its `client_id` URL) or
registering automatically (kipp's `/oauth/register`). Claude opens kipp's
login page, then the consent page.

**Claude Code.** `claude mcp add --transport http kipp https://ci.example.com/mcp`
and then `/mcp` in Claude Code to sign in; it follows the `401` that points
to the resource metadata.

**Consent.** The consent page names the app and the host it sends you
back to, and who you are. Three scopes:

| Scope | What it allows |
| --- | --- |
| `kipp:read` | Always granted: the reading tools. |
| `kipp:build` | `run_build`, `build_again` and `cancel_build`. A box that is on when the app asked for it; untick it for a connector that can only look. |
| `kipp:jobs` | The job tools above (the reading ones too), for an admin only. A box that is on when the app asked for it and you are an admin; it is never part of `kipp:build`. |

The scopes only narrow: the app can do what its user's
[grants](accounts.md#users-and-grants) allow and, beneath that, what the
scopes allow. A call that needs `kipp:build` the token lacks is `403` with
`WWW-Authenticate: Bearer error="insufficient_scope", scope="kipp:read kipp:build"`,
and so is an admin's call of a job tool without `kipp:jobs`. The `scope` is
every scope the token should hold, the ones it has among them (a token with
`kipp:jobs` that calls `run_build` is asked for
`kipp:read kipp:build kipp:jobs`), so an app that asks for just those keeps
what it had. A user who is not an admin is never asked for `kipp:jobs`. A
tool that a token's scopes refuse says which scope it lacks.
A grant the user loses or a job they may no longer see takes effect on the
next call.

**Passwords.** Approving gives access for up to 90 days, so it needs the
password as making an API token does ([sudo mode](accounts.md#sudo-mode)).
You type it once if you reach the consent page through the login (the
login counts as having typed it; a sign-in through a provider counts only
when the provider says you signed in there in the last 5 minutes), and
once more if you were logged in already and the 2 hours have run out. A
user who signs in through a provider may confirm with it instead of a
password. Denying needs none.

**How long it lasts.** An access token lasts 1 hour. A refresh token lasts
30 days from its last use and each use gives a new one. The same refresh
token used again within 30 seconds of its first use gets new tokens too,
for an app whose answer was lost or that refreshed twice at once; used
again after that, it ends the whole grant, since somebody else holds a
copy. No grant
lasts beyond 90 days from the consent: after that the app asks again. Only
hashes of tokens are stored. Tokens made this way start with `kippo_` and
`kippr_`, and are refused everywhere but `/mcp`: the REST API and the pages
take API tokens and sessions only.

**Connected apps.** The Account page lists the apps you have let in, with
what each may do, when it was connected and last used, and a Disconnect
button. An admin sees and disconnects a user's apps on the user's page.
A new password (yours, an admin's reset, or `kipp user passwd`) and the
deletion of the user end their apps, as they end sessions. The audit
records an app's registration, an approval, a disconnection and by whom,
and a refresh token used twice.

## The sign-in routes

These are on the main listener beside `/mcp` and are not under `/api/v1`,
so the OpenAPI description does not list them. Errors are JSON in RFC 6749's
form, `{"error": "...", "error_description": "..."}`, and every answer
carries `Cache-Control: no-store`.

| Route | What it does |
| --- | --- |
| `GET /.well-known/oauth-protected-resource` and `.../oauth-protected-resource/mcp` | RFC 9728: `resource` (`<base-url>/mcp`), `authorization_servers`, `scopes_supported`, `bearer_methods_supported` `["header"]`. |
| `GET /.well-known/oauth-authorization-server` | RFC 8414: the endpoints below, `code_challenge_methods_supported` `["S256"]`, `token_endpoint_auth_methods_supported` `["none"]`, `client_id_metadata_document_supported`, `authorization_response_iss_parameter_supported`. OpenID Connect discovery is not served. |
| `GET /oauth/authorize` | The consent page, for a logged-in user (anyone else is sent to the login and back). `client_id`, `redirect_uri`, `response_type=code`, `code_challenge` with `code_challenge_method=S256`, `scope`, `state`, and `resource` when given, which must be `<base-url>/mcp`. A request with any fault (a client or redirect address that is not the app's, no PKCE or not S256, another `resource`, an unknown scope, a `response_type` other than `code`) is a `400` page of kipp's own, and nothing is sent back to the app: anyone can register an app with any https address, so an error never sends the user there before they chose. |
| `POST /oauth/authorize` | The form of the consent page, with its CSRF token: `decision` `approve` or `deny`, `build` for the `kipp:build` box and `jobs` for the `kipp:jobs` box. Answers `303` to the app with `code`, `state` and `iss`, or for `deny` with `error=access_denied`, `state` and `iss`. |
| `POST /oauth/token` | Form-encoded. `grant_type=authorization_code` with `code`, `code_verifier`, `client_id`, `redirect_uri` and `resource` when given; or `grant_type=refresh_token` with `refresh_token` and `client_id`. Answers `access_token`, `token_type` `Bearer`, `expires_in`, `refresh_token` and `scope`. A code works once, within 60 seconds. `400` with `invalid_grant` for a code or refresh token that is unknown, used, expired or another client's, and for a wrong verifier; `invalid_target` for another resource. |
| `POST /oauth/register` | RFC 7591, JSON. `redirect_uris` (required, at most 10) and `client_name`; answers `201` with a random `client_id` and `token_endpoint_auth_method` `none`. There are no client secrets. Ten in a row from one client address, then one a minute (`429` with `Retry-After`); a request refused for its body does not count. A registration unused for 30 days is removed, and when 1000 are stored a new one replaces the one unused for longest that no user approved (`503` when every one is approved). |
| `POST /oauth/revoke` | RFC 7009: `token`, and `client_id` if the app sends it. Ends the grant the token belongs to, whichever kind it is; `200` even for a token nobody holds. |

**Clients.** All are public: PKCE with S256 is required and plain is
refused. A `client_id` that is an `https://` URL with a path is fetched
(GET, 5 seconds, 64 KiB, no redirect to anything but https, cached by its
`Cache-Control` for between 1 hour and 24 hours) and must hold the same
`client_id`, a `redirect_uris` list and a `client_name`. kipp refuses to
connect to a loopback, private or link-local address (checked on the
address it resolves to, so a name that later points inside is refused
too), so a client document must be on a public host. Any other
`client_id` is one `/oauth/register` returned.

**Redirect addresses** are matched exactly, string for string. The one
exception is an `http://` address on `localhost`, `127.0.0.1` or `[::1]`,
which takes any port (RFC 8252). A registration may name `https://`
addresses and those loopback ones; a private-use scheme such as
`app://callback` is refused.

## Limits

A request body is capped as the API's is (64 KiB). Every list is capped by
its limit, a log or file read by the byte and line limits above, and a
test message or a line `search_log` found is cut at 500 bytes. There is no rate limit, as there is none on
the API for a token.
