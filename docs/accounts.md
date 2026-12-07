# Accounts and security

- [Users and grants](#users-and-grants)
- [Signing in with OIDC](#signing-in-with-oidc)
- [The Account page](#the-account-page)
- [Admin pages](#admin-pages)
- [Tokens](#tokens)
- [Passwords](#passwords)
- [Secrets](#secrets)
- [Masking](#masking)
- [Sudo mode](#sudo-mode)
- [The audit](#the-audit)
- [Security](#security)

## Users and grants

kipp has its own users, each with a name and a password. There is no
default user: the first admin is made on the server's machine with
`kipp user add <name> --admin --data <dir>`
([The first admin](install.md#the-first-admin)).

An admin sees and does everything. Any other user sees and does only
what their grants allow, job by job:

| Grant | Allows |
|---|---|
| `view` | Seeing the job, its builds, logs, artifacts, test results and metrics. A job one may not view does not exist for them: it is answered 404. |
| `build` | Starting a build, Build again, Keep, and Scan now. |
| `cancel` | Cancelling a build. |

`build` and `cancel` need `view` on the same job, since a job one may not
view answers 404: a set with either and no `view` is refused (the user's
page names the row, `kipp user grant` exits 2), and the user's page ticks
View by itself when Build or Cancel is ticked. A grant stored without
`view` by an earlier version shows View ticked, and saving the page stores
it. When the session needs the password again to save the grants, the
ticked form goes through that step and is saved once the password is right.

A grant on a multibranch job is a grant on each of its children, and a
grant on an owner job is a grant on every repo and child of it. An admin
sets grants on a user's page, every loaded job in one form, or with
`kipp user grant <name> <job> view,build,cancel`.

A user's name is that of a job: 1 to 64 lower-case letters, digits, `.`,
`-` and `_`.

## Signing in with OIDC

Beside its own names and passwords, kipp can let people sign in through
an OpenID Connect provider an admin declares: any provider that publishes
a discovery document, with no code of kipp's for one vendor or another.
A provider is declared on the server's machine with
[`kipp auth add`](cli.md#kipp-auth): its name, its issuer, the client
kipp has there and that client's secret, and who may sign in.

The client secret is sealed with the data directory's `secret.key`, as a
secret's value is, and nothing shows it again: `kipp auth list` prints
everything else. A data directory that holds a provider refuses to make a
new `secret.key` when the old one is missing, as one that holds secrets
does.

Who may sign in is a list of rules, of which a provider needs at least
one; a sign-in passes when any one of them matches the claims of the
provider's id_token:

| Rule | Matches |
|---|---|
| `--allow-email <address>` | The `email` claim, when `email_verified` is true. |
| `--allow-domain <domain>` | The part of a verified `email` after `@`; a subdomain is another domain. |
| `--allow-claim <name>=<value>` | A claim equal to the value, or a list claim that holds it, such as Google's `hd` or a `groups` claim. |

Emails and domains are compared without regard to case; a claim's value
is compared as written.

Who a person is at a provider is the provider's subject (`sub`), never
their email: a user of kipp may hold identities at several providers, and
an identity belongs to one user. Nobody is matched to an existing user by
email alone. An admin links a user ahead with
`kipp user link <user> --provider <name> --email <address>`: a pending
link, used once by the first sign-in through that provider with that
verified email, which becomes the user's identity there. An email is
pending for, or the email of an identity of, one user of a provider at a
time. `kipp user unlink <user> --provider <name>` removes the user's
identities and pending links of that provider and ends the user's
sessions; `kipp user list` shows both. Deleting a user or removing a
provider removes its identities and pending links.

### Registering kipp at a provider

kipp is a confidential client of the provider, using the authorization
code flow with PKCE (`S256`). At the provider, register:

- the redirect URI `<base-url>/login/oidc/<name>/callback`, `<name>` being
  the provider's name in kipp and `<base-url>` what `serve --base-url`
  gives; without `--base-url` the login page offers no provider, and
  `serve` says so once when it starts;
- the scopes `openid email profile`;
- client authentication by HTTP Basic (`client_secret_basic`).

kipp reads the provider's discovery document (kept for an hour) and its
keys, read again when an id_token names a key kipp does not hold, and
checks each id_token's signature (`RS256` or `ES256`), issuer, audience,
expiry and nonce. It reads the claims of the id_token only, not the
userinfo endpoint.

### Signing in

The login page shows a "Sign in with <label>" button for each provider,
in name order, under the password form. A sign-in through one goes:

| Route | Does |
|---|---|
| `GET /login/oidc/<name>` | Starts a sign-in, keeping `next` (a page of kipp's; any other is `/`), and sends the browser to the provider. Its state, nonce and PKCE verifier travel in a cookie, `__Host-kipp_signin`, signed with the data directory's `device.key`, `Secure`, `HttpOnly`, `SameSite=Lax`, for 10 minutes. `404` for a provider that does not exist, or without `--base-url`. |
| `GET /login/oidc/<name>/callback` | Ends it: refuses, before it calls the provider, a callback whose state is not that of the browser's cookie; then redeems the code at the token endpoint and checks the id_token. |

The account is then checked against the provider's rules, and is the
user its identity (the provider's `sub`) is linked to, or the user a
pending link names for its verified email. That user gets a session as a
password login gives one, which lasts `--session-ttl` like any other:
kipp does not ask the provider again until the next sign-in, so someone
the provider turns away keeps their session until it ends. A sign-in
through a provider sets no device cookie, which belongs to the password
throttle. The first sign-in of a pending link is a row of the audit,
`identity.link`, by `kipp`.

### Users a sign-in makes, and admins

With `--create-users`, a sign-in the rules pass that no identity and no
pending link matches makes a user: no password, not an admin, no grants,
until an admin gives them some. Their name is the local part of the
email, in lower case, each character a name cannot have turned to `-`,
cut to 64, leading characters that are no letter or digit dropped; with
no email, `preferred_username`, else the provider's name. A name kipp
refuses, its own `kipp` among them, or one left empty, is `user`, and a
name taken gets `-2`, `-3` and on. Without `--create-users` such a
sign-in is refused. Two first sign-ins of one account at once make one
user. The user is a row of the audit, `user.add`, by `kipp`.

A user with no password cannot log in by password: the answer, and the
time it takes, are those of a wrong password, and it counts as one. The
Account page offers them no password change; an admin can give them a
password on their page or with `kipp user passwd`.

`--admin-email` makes the user of a sign-in with that verified email an
admin, once, written to the audit as `user.admin` by `kipp`. Taking an
email off the list takes nothing away: an admin takes admin away on the
Users page or with `kipp user admin <name> off`.

### When sign-in is taken away

An identity stops passing when its provider's rules change so that the
claims it last signed in with match none, when it is unlinked, or when
its provider is removed. kipp judges this by those last-seen claims: it
learns of a change at the provider (someone who left, a group they lost)
only at their next sign-in, and a session keeps its `--session-ttl`.

When an identity stops passing, every session of its user ends, those a
password opened included. When the user has no password and no other
identity that still passes, their tokens and connected apps are revoked
too, a row of the audit `user.access.revoke` each. The user and their
grants stay, so letting them in again gives back everything but the
tokens. `kipp auth set`, `kipp auth remove` and `kipp user unlink` first
name every user who loses sign-in, and change nothing without `--yes`;
the Sign-in page and a user's page ask on a page of their own first.

A refused sign-in returns to the login page with one line, never the
provider's own text, and is a `WARN` line of the server's log with the
provider and the email, or the `sub` when there is none:

| The page says | When |
|---|---|
| That sign-in was not started here, or took longer than 10 minutes. | The callback's state is not that of this browser's sign-in. |
| `<label>` did not sign you in. | The provider sent an error back. |
| The answer of `<label>` could not be checked. | The token endpoint refused the code, or the id_token failed a check. |
| This `<label>` account may not sign in here. | No rule of the provider matches the account. |
| No kipp user is linked to this account. Ask an admin. | No user is linked to the identity, and no pending link to its verified email. |
| `<label>` cannot be reached now. | The provider's discovery document could not be read at the start. |

## The Account page

Everyone who logs in has an **Account** page, which their name at the top
right leads to:

- change the password: every other session of theirs ends, and the
  browser it was changed in gets a new one;
- make and revoke their own API tokens, each lasting 30, 90 or 365 days
  or for good;
- end their other sessions;
- see the providers they sign in through, with the email of each, and
  those an admin linked them to ahead;
- with `--mcp-oauth`, see the apps they let in, such as a Claude custom
  connector, and disconnect them ([Connect Claude](mcp.md#connect-claude-claudeai-the-apps-claude-code)).

The theme picked at the top right of every page (light, dark, or the
system's) is kept in a cookie, `kipp_theme`, which is only a look.

## Admin pages

An admin has more pages in the "Admin" group of the menu under their name:

- **Users**: add a user (a password is made and shown once; the user
  changes it on their Account page), make one an admin or take it away,
  reset a password (with a box, off by default, to revoke the user's
  tokens too), set what the user may view, build and cancel on every
  loaded job in one form, remove a grant on a job no longer in the job
  files, make and revoke a user's tokens (for a service account), and
  delete a user. The last admin cannot be taken away or deleted, and
  nobody deletes themselves there. Under Sign-in, the user's identities
  (the provider, the email, the last sign-in) and pending links, each
  with Unlink, and a form that links the user ahead to a provider and an
  email.
- **Secrets**: every secret by name, its kind, its scopes, when it was
  set and which jobs name it; the names jobs ask for that no secret holds,
  webhook secrets included; the secrets a job lists that its scopes keep
  from it. Set, replace, rescope without the value, and delete. The Set a
  secret form shows only the fields of the kind chosen (a text value, a
  file upload, or a user and password). Scopes are picked from a list
  (`global`, `group:<name>` for each group, `job:<name>` for each job
  file), never typed, and shown as tags, each with an x that removes it;
  a `job:<pattern>` scope is set with `kipp secret`. A value goes in and
  never comes out; a user and password secret shows its user, never its
  password.
- **Sign-in**: every [OIDC provider](#signing-in-with-oidc) with its
  label, issuer, client id, rules, admin emails, whether it creates
  users, how many users are linked to it, and the redirect URI to
  register at the provider, or a notice that `serve` has no `--base-url`
  and so offers no sign-in. Add a provider (its discovery document is
  read unless the box that skips it is ticked), change one, give it a new
  client secret, or remove it. The rules and admin emails are edited as
  lists, each entry with an x that removes it. The client secret goes in
  and never comes out. A change or a removal that takes sign-in from
  someone, and every removal, asks on a page of its own first, naming
  who loses it.
- **GitHub Apps**: every App the owner jobs sign in as, and every App
  made here, with what is wrong with each; and the form that makes a
  GitHub App for an [organization folder](organization-folders.md#github-app).
- **Runners**: the Docker engines and standing runners
  ([Runners and engines](runners.md#managing-them)).
- **Cache**: the keyed caches ([Cache](builds.md#cache)).
- **Server**: the version, the flags `serve` runs with, the data
  directory's free disk and database size, the last reload of the job
  files with a button to reload them, each webhook's payload URL and
  whether its secret is set, the quiet switch
  ([Restarting without losing builds](operations.md#restarting-without-losing-builds)),
  and the audit of every change, newest first.

![A user's page: the provider they sign in through, their tokens, and what they may view, build and cancel on each job](screenshots/user.png)

![The Sign-in page: a provider with its issuer, client id, redirect URI, rules and linked users](screenshots/sign-in.png)

![The Secrets page: a secret with its kind, its scope, when it was set and the job that names it, and under Missing a name a loaded job asks for that no secret holds](screenshots/secrets.png)

The forms open from a button in the heading's row, and come back open
when they were refused or prefilled. A token, a password or a value shown
once is shown on the answer to the form that made it and nowhere else,
with a Copy button. Such a form makes its token or password once: sent
again, by a reload or the back button, it is answered 409 and nothing
more is made. Every change that cannot be undone (revoking a token,
resetting a password, taking admin away, deleting a user or a secret)
asks on a page of its own first.

The same changes can be made with `kipp user`, `kipp token`,
`kipp secret` and `kipp auth` on the server's machine ([Commands](cli.md)).

## Tokens

An API token acts as its user with the API and the `kipp` command:
`Authorization: Bearer kipp_...`. It cannot make a token, a user or a
secret, or change any other login or secret, admin or not.

An admin's token does change jobs ([Changing jobs](api.md#changing-jobs)),
and needs no sudo mode for it: a job names the secrets its stages read and
the commands they run, so whoever holds an admin's token can make a job
that reads every secret. Keep such a token as you keep the secrets, give a
script the token of a user who is no admin where that is enough, and start
the server with `--job-edits off` where jobs change only as files.

- A user makes their own on the Account page; an admin makes one for any
  user on the user's page, or with
  `kipp token create <user> --label <text> [--expires 30|90|365] --data <dir>`.
  Without `--expires` it works until it is revoked.
- The token is printed once; kipp keeps only its hash.
- `kipp token list <user>` says when each was made, last used, and when
  it expires; `kipp token revoke <id>` ends one.
- The `kipp` command reads it from `--token`, `$KIPP_TOKEN`, or the file
  `$XDG_CONFIG_HOME/kipp/token` (mode 600). An argument shows in the
  process list, so prefer either of the others.

## Passwords

- A password a person chooses is 15 to 256 characters, with no rule on
  which kinds, as NIST SP 800-63B rev. 4 asks of a password that is the
  one factor. It may not be one of about 48,000 common and leaked
  passwords that long, kept in the binary (no network call), nor contain
  the user's name or `kipp`, in any case.
- A generated password is 43 random characters. `kipp user add` and
  `kipp user passwd` generate and print one unless `--password-stdin`
  reads it from the first line of stdin.
- A password is stored as an argon2id hash of 19 MiB, 2 passes and 1
  lane, the minimum the OWASP Password Storage Cheat Sheet names.
- `kipp user passwd <name>` ends the user's browser sessions, which
  somebody who had the old password may hold; `--revoke-tokens` revokes
  their tokens too. A password given on stdin that is the user's password
  already changes nothing and prints `<name>: password unchanged`, so a
  deploy script may set the same password on every run without logging
  anybody out.
- A new password, whoever sets it, also ends the user's connected apps
  (the OAuth grants of [the MCP endpoint](mcp.md)); deleting the user
  deletes them.

## Secrets

A secret is a named value that the stages of the jobs that list it in
`secrets:` are given ([Secrets in a stage](jobs.md#secrets-in-a-stage)).
It is sealed in the database with the data directory's `secret.key`, and
kipp also reads some for itself: a webhook's signing secret, a
multibranch or owner job's GitHub `token`, a notifier's token in a hook.

```sh
printf %s "$VALUE" | kipp secret set CHAT_TOKEN --data <dir>              # text, from stdin
kipp secret set DEPLOY_KEY --file ./id_ed25519 --data <dir>                # file
printf %s "$PASSWORD" | kipp secret set LOGIN --user deployer --data <dir> # user and password
kipp secret scope DEPLOY_KEY --scope group:site --scope 'job:site-*' --data <dir>
kipp secret list --data <dir>
kipp secret unset CHAT_TOKEN --data <dir>
```

A value, and a password, are read from stdin, never from an argument;
`--file -` reads the file from stdin, and `--file` with `--user` is
refused. Setting a name again replaces its value, and is how its kind
changes. `kipp secret list` prints each name with its kind and scopes.

The kinds:

| Kind | Value | A stage gets |
|---|---|---|
| `text` (default) | One line, 8 bytes to 64 KiB. | `NAME`, the value. |
| `file` | Any bytes, 1 byte to 1 MiB. | `NAME`, the path of a copy only its user reads. |
| `userpass` | A user (one line, no colon, at most 256 bytes) and a password (as `text`). | `NAME_USR`, `NAME_PSW`, and `NAME` as `user:password`. |

A file secret may also be an engine's ssh key or TLS file, named
`secret:<NAME>` ([Keys and certificates from secrets](runners.md#keys-and-certificates-from-secrets)):
kipp reads it itself, and no stage is given it.

### Scopes

A secret has scopes, which say which jobs may list it, as Jenkins'
credentials have:

- `global`: every job. A new secret is `global` unless told otherwise.
- `group:<name>`: every job whose `group` is that name.
- `job:<pattern>`: a `path.Match` pattern against the job's name. A
  multibranch child and a repo of an owner job also match by the name of
  the job file they come from, so a scope on a parent or an owner job
  reaches what it builds.

A job that lists a secret whose scopes do not reach it fails before its
first stage, with `kipp: secret NAME is not in scope for job JOB` in its
`prepare` log. Scopes are checked when a build starts, not when the job
files are read, so `kipp check` and a reload do not look at them; the
Secrets page lists the secrets a loaded job names and cannot have, and
marks a global secret that only one job names. Scopes decide what a stage
receives: a secret kipp reads for itself (a `token:`, a webhook secret)
is used by the server whatever its scopes.

A secret is sealed under its own name, so a sealed value copied into
another secret's row does not open.

## Masking

Each secret value a build has is masked as `***` in every log where it
appears as it is, byte for byte. Only that exact value is: a stage that
prints it encoded (base64, URL-escaped), changed or a piece at a time
prints what it printed, so a stage that handles a secret should not print
it at all.

- A `file` secret that is valid UTF-8 is masked line by line: each line
  of 8 or more characters, once surrounding whitespace is trimmed, is
  masked as it appears, so a key printed whole shows `***` for each of its
  lines. A file that is not UTF-8 (a keystore) is not masked at all; do
  not print one.
- A `userpass` secret's password and `NAME` are masked; its user is not.
- `env:`, `_vars.yml`, params and `KIPP_ENV` values are plain text: shown
  on the job's page to whoever may view it, and not masked.
- A stage masks a value of its own by printing `::add-mask::<value>` on a
  line of its own, as in GitHub Actions: from that line on the value is
  masked in every line of that stage's log, its retries and the lines kipp
  adds to it, and in its JUnit cases, before the bytes are stored, so the
  page, the stream and the download never hold it. The line itself is kept
  as `::add-mask::***`. A value of fewer than 8 characters is refused, as a
  short secret is, with a `::warning::` line in its place. Between
  `::stop-commands::<token>` and a line `::<token>::` no command is acted
  on, `::add-mask::` included ([Workflow commands](builds.md#workflow-commands)).

## Sudo mode

A change to logins, sign-in providers, tokens, grants, secrets, GitHub
Apps or jobs in the browser needs the user's password given in the last 2
hours, as GitHub asks for it: a session cookie someone took is not enough
to make a token, add a user, set a secret or make a job read one (an
admin's API token is another matter, see [Tokens](#tokens)). So does
adding an engine
(it takes an ssh key) and adding a standing runner or giving it a new
token (each shows a token). The 2 hours count from the moment the
password was given, not from the last change: a session left open is not
a key for longer by being used. The page asks for the password, says what
was being done, and leads back to the page the change came from, where it
is sent again; a wrong password there counts as a wrong login does.

A user who holds an identity at a sign-in provider may confirm with the
provider instead: the page offers "Confirm with <label>" for each of
theirs, and the password form only to a user who has a password (one with
neither is told to ask an admin). kipp sends the provider `max_age=0` and
gives sudo only for an id_token of one of the user's own identities whose
`auth_time` is at most 5 minutes old; a provider that sends no
`auth_time` cannot give sudo, and the page says "<label> did not confirm
a fresh sign-in". The confirmation must come back to the session that
started it, within 10 minutes. The fields of the refused form (a job's
text, a token's label, ticked grants) are kept on the server meanwhile,
four per user at most, so the change is made or the form refilled as
after a right password; a restart loses them, and the change is sent
again. A confirmation that fails counts nothing against the password
throttle. This page alone lets a form go to the provider's authorization
endpoint (its `Content-Security-Policy` names that origin).

Changing an engine or a standing runner (labels, limit, weight, enabling
or disabling it), removing one, setting the built-in runner's limit and
removing cache entries make and show no credential: an admin does them in
their own browser session without the password. Changing one's own
password needs the current one instead, and ending one's other sessions or
reloading the job files needs neither. An API token never makes these
changes. Approving an app on the
consent page ([Connect Claude](mcp.md#connect-claude-claudeai-the-apps-claude-code))
asks for it too, and a login that leads straight to that page counts as
having given it: a password login always, a sign-in through a provider
only when its id_token carries an `auth_time` at most 5 minutes old.

## The audit

Every change to a user, a grant, a token, a secret, a sign-in provider, an engine, a runner,
a cache entry or metrics, in the browser or with the `kipp` command, and
every reload, quiet switch and upgrade, is a row of the audit: who (a user's name,
`cli` for the command line, `kipp` for the server's own removals), what,
on whom, and when. No row holds a password, a token or a secret's value.
The audit is on the Server page and at `GET /api/v1/admin/audit`; the
newest 10,000 rows are kept.

## Security

### What a job can do

- A stage is a shell command run as the server's own user, with no
  isolation beyond a process group: whoever may write a job file, or push
  to a repo a job's `source`, multibranch or owner job names, runs
  commands as that user, and so does an admin, who sets the secrets and
  the grants.
- That user can read the data directory, the secrets' key and a GitHub
  App's key file. Run untrusted stages on a runner, in a container, or as
  another user ([Runners and engines](runners.md)).
- A stage is not given the server's whole environment, which may hold
  what the server was started with for its own sake (a cloud key, a
  token): only what `serve --pass-env` names, comma-separated, a name or a
  prefix with `*` after it (`AWS_*`). The default is
  `PATH,HOME,USER,LOGNAME,SHELL,LANG,LC_*,TZ,TMPDIR`; `--pass-env '*'`
  gives all of it. A value a stage needs is better in the job's `env` or a
  secret.
- A pull request from a fork is never built.

### The web UI and logins

- The server listens on `127.0.0.1:8085` in plain HTTP. For anything but
  that machine, put a reverse proxy with TLS in front of it
  ([Behind a proxy](operations.md#behind-a-proxy)). The proxy must pass
  the `Host` header through unchanged, or the login form is refused as
  cross-origin.
- The session cookie is `__Host-kipp_session`, marked `Secure`,
  `HttpOnly` and `SameSite=Lax`, for every login. A browser keeps it over
  HTTPS; Chrome, Firefox and Edge also keep it over plain HTTP on the
  server's own machine (`http://127.0.0.1:<port>`, `http://localhost:<port>`),
  and Safari does not. For Safari there, or a demo without a proxy, start
  the server with `--tls-listen 127.0.0.1:8443` and open
  `https://127.0.0.1:8443`: it serves the same pages with the certificate
  `--tls-cert` and `--tls-key` name, or else a self-signed one kept in
  `<data>/tls/cert.pem`, which the browser asks to accept once (or which
  the machine's keychain can be told to trust). `--listen` stays plain HTTP
  for the command line, stages and runners. A session lasts
  `serve --session-ttl` (default 30 days).
- Every page carries `X-Robots-Tag: noindex, nofollow`.
- Two passwords are checked at a time, and a third place is kept for a
  login from a browser that has logged in as that name before or from the
  server's own machine, so strangers who fill the two cannot shut those
  out. A login that finds no place for 2 seconds is answered 503 and
  asked to try again.
- Wrong passwords are counted by name, in upper or lower case alike,
  whether the name exists or not. The first 5 in a row cost nothing;
  after them the name's password is not checked at all for 2 seconds,
  then 4, 8, and so on up to 15 minutes, and a login in that time is
  answered 429 with `Retry-After`. An attempt is counted before its
  password is checked, so logins sent at once are held to the same 5. A
  right password ends the run. The count is in memory: a restart clears
  it, and a count with no wrong password for a day is forgotten. It holds
  10,000 names and addresses; a flood of made-up names makes room only by
  dropping a count within its free 5 with no wait running, and with none
  such, a name not counted yet is answered 429 for 2 seconds.
- So that a count anybody can run up does not keep the name's owner out,
  a successful login also sets `__Host-kipp_device` (`Secure`, kept a
  year): a random id
  signed with the data directory's `device.key` for that name. A browser
  that sends one made for the name tried is counted on its own. One made
  for another name, not signed by this server, or made before the name's
  password last changed counts as none. A login from the server's own
  machine has a count of its own, and the command line there is the way
  back in anyway.
- Every wrong password is logged at WARN with the name tried and the
  address it came from; a name no user has is logged as
  `unknown_name=true` with its length alone, since it may be a password
  typed in the wrong box. Behind a proxy that address is the proxy's:
  `serve --client-ip-header X-Forwarded-For` (or `CF-Connecting-IP`, or
  what the proxy sets) has wrong passwords counted by client address too,
  across every name it tries, and either count running out refuses the
  login. The header is believed only from a peer in `--trusted-proxy`
  (loopback by default); in a list the rightmost address is taken. An
  IPv6 client is counted by its /64.
- One user holds at most 16 streams open at once (log streams, the
  queue's events and `?wait=true` long-polls together); one more is
  answered 429. An open stream checks every 15 seconds that its session
  or token is still good and its user may still view what it shows, and
  ends when not.

### Webhooks

The webhook endpoints answer anyone who posts, so what an unsigned
request may cost is bounded:

- one without an `X-Hub-Signature-256` header is refused before its body
  is read;
- four bodies are read at once at most, and two of one client address (the
  one `--client-ip-header` names behind a proxy, else the peer's); a
  delivery that finds no reader free waits up to three seconds for one and
  is then answered 503 with `Retry-After`;
- a body must arrive within 30 seconds (408) and be 25 MiB at most
  (GitHub's own cap, 413);
- every job name, one with a webhook or not or none at all, is answered
  after the same work, so neither the answer nor its time tells which
  names have a webhook.

The signature covers the body alone, so the same body under a new
delivery id is a copy, and is answered 409.

### Credentials in a repo URL

A user and password in a `source.repo` or `clone` URL
(`https://user:token@host/...`) are left out of the URL wherever kipp
shows it, and masked in what git prints to the clone log. A git
credential helper or a deploy key for the server's user keeps them out of
the job file altogether.

Reporting a vulnerability: [SECURITY.md](../SECURITY.md).
