# semiotics specification

| Item | Value |
| --- | --- |
| Status | Draft |
| Version | 0.5 |
| Date | 2026-12-23 |
| Scope | semiotics v1, with milestones M3 (v1.1), M4 (v1.2), M5 (v1.3), and M6 (v1.4) |

This document specifies semiotics v1. Version 0.2 adds the requirements of milestone M3: TLS mode `acme`, the `preview` command, image sizes, and signed images (section 21). Version 0.3 adds the requirements of milestone M4: Git LFS (section 7.5), graph view (section 12.7), and incremental builds (section 14.7). Version 0.4 adds the requirements of milestone M5: the SSH key in an environment variable (section 6.3.1). Version 0.5 adds the requirements of milestone M6: bases (section 12.8). Section 22 lists the decisions to confirm before implementation starts. Decisions D11 to D17 are for M4. Decisions D18 to D20 are for M5. Decisions D21 to D26 are for M6. Logan confirmed D21 to D26 on 2026-12-23. D24 defers the `map` layout to a later version.

## Contents

1. [Purpose](#1-purpose)
2. [Document conventions](#2-document-conventions)
3. [Terms](#3-terms)
4. [User workflow](#4-user-workflow)
5. [System overview](#5-system-overview)
6. [Configuration](#6-configuration)
7. [Repository sync](#7-repository-sync)
8. [Triggers](#8-triggers)
9. [Content selection](#9-content-selection)
10. [Markdown and Obsidian syntax](#10-markdown-and-obsidian-syntax)
11. [URLs and routes](#11-urls-and-routes)
12. [Generated pages and files](#12-generated-pages-and-files)
13. [Themes](#13-themes)
14. [Build](#14-build)
15. [HTTP server](#15-http-server)
16. [Operations](#16-operations)
17. [Security](#17-security)
18. [Non-functional requirements](#18-non-functional-requirements)
19. [Examples](#19-examples)
20. [Acceptance tests](#20-acceptance-tests)
21. [Milestones](#21-milestones)
22. [Decisions to confirm](#22-decisions-to-confirm)
- [Appendix A. Implementation notes](#appendix-a-implementation-notes-non-normative)
- [Appendix B. Base functions](#appendix-b-base-functions)

---

## 1. Purpose

semiotics publishes a Git repository of Markdown notes as a website. The owner runs semiotics as one Docker container on their own server. When the owner pushes to the repository, semiotics updates the site automatically.

The main input is an Obsidian vault. A plain folder of Markdown files also works.

### 1.1 Goals

| ID | Goal |
| --- | --- |
| G1 | An owner who knows Docker and Git can install semiotics in 15 minutes or less. |
| G2 | With a webhook, a change is live 20 seconds or less after the push (1,000 notes). Without a webhook, a change is live after one poll interval and one build. |
| G3 | For the syntax in section 10, a published note looks the same as in Obsidian reading view, with the theme styles. |
| G4 | semiotics publishes only the content that the publish rules select. Content that is not published does not appear in any output. |
| G5 | A failed sync or a failed build does not change the live site. |
| G6 | A theme can change all HTML and all styles of the site. |

### 1.2 Non-goals for v1

- Edit notes in the browser.
- User accounts, login, or access control for pages. All published pages are public.
- More than one site in one container. Run one container for each site.
- Output of Obsidian plugins (Dataview, Tasks queries, Excalidraw) and Canvas files. Refer to section 10.9.
- Bases. Milestone M6 adds them (section 12.8).
- Comments, analytics, or other third-party services.
- Graph view. Milestone M4 adds it (section 12.7).
- Incremental builds. Milestone M4 adds them (section 14.7).

---

## 2. Document conventions

| Word | Meaning |
| --- | --- |
| must | The requirement is mandatory. |
| should | The requirement is recommended. If the implementation does not obey it, record the reason. |
| can | The feature is optional. |

- A requirement ID (for example `SYNC-3`) identifies each requirement. The tests in section 20 refer to these IDs.
- A path in `code` is relative to the repository root, unless the text says "container path".
- Durations use a number and a unit: `s`, `m`, or `h`. Examples: `90s`, `5m`, `1h`.
- This document uses the rules of ASD-STE100 Simplified Technical English where practical.

---

## 3. Terms

| Term | Meaning |
| --- | --- |
| Repository | The Git repository that contains the notes. |
| Content root | The folder in the repository that semiotics publishes. The default is the repository root. |
| Note | A file in the content root with the extension `.md`. |
| Attachment | A file in the content root that is not a note. Examples: an image, a PDF. |
| Published note | A note that the publish rules select (section 9.2). |
| Wikilink | An Obsidian link with the form `[[target]]`. |
| Embed | An Obsidian link with the form `![[target]]`. It puts the target content into the page. |
| Frontmatter | The YAML block at the start of a note, between two `---` lines. Obsidian calls these values "properties". |
| Slug | The URL path segment that semiotics makes from a file name or a folder name. |
| Sync | The step that gets the latest commit of the branch from the Git host. |
| Build | The step that makes the site files from one commit and one theme. |
| Build output | The folder of files that one build makes. |
| Live build | The build output that the HTTP server uses now. |
| Theme | The templates and static files that control the HTML and the look of the site. |
| Trigger | An event that starts a sync: the process start, the poll timer, a webhook call, or a signal. |
| Owner | The person who runs semiotics and writes the notes. |
| Visitor | A person or a program that reads the site. |
| Base | An Obsidian Bases query: a `.base` file or a `base` code block. It shows notes as a table, cards, a list, or a kanban board (section 12.8). |

---

## 4. User workflow

### 4.1 Install semiotics

1. Put your notes in a Git repository.
2. Push the repository to a Git host, for example GitHub, GitLab, Gitea, or Forgejo.
3. If the repository is private, make a read-only credential:
   - For SSH, make a deploy key without a passphrase. Add the public key to the repository. Give the private key to the container as a file or as an environment variable (section 6.3.1).
   - For HTTPS, make an access token with read access to the repository.
4. Point a DNS record for your domain to your server.
5. Start the container with the minimum variables: `SEMIOTICS_DOMAIN`, `SEMIOTICS_REPO_URL`, and the credential (section 6.2).
6. Map a host port to container port 8080, for example `-p 8080:8080`.
7. For TLS, put a reverse proxy in front of the container, or use TLS mode `acme` (section 15.1).
8. Optional: Add a webhook on the Git host for fast updates (section 8.3).
9. Open `https://<domain>/` in a browser. Make sure that the home note shows.

Section 19 has full examples.

### 4.2 Publish a change

1. Edit your notes in Obsidian or in a text editor.
2. Commit the change and push it to the published branch.

semiotics then does these steps automatically:

1. It gets a trigger from the webhook or the poll timer.
2. It does a sync.
3. It makes a new build.
4. When the build is complete, the new build becomes the live build. Visitors see the change at the next page load.

If the sync or the build fails, the previous build stays live. The container log shows the cause (section 16.4).

---

## 5. System overview

### 5.1 Components

```mermaid
flowchart LR
  owner([Owner]) -- git push --> host[(Git host)]
  host -- webhook --> queue[Job queue]
  timer[Poll timer] --> queue
  signal[SIGHUP] --> queue
  queue --> sync[Sync]
  sync -- fetch --> host
  sync --> build[Build]
  theme[(Theme)] --> build
  build --> out[(Build outputs in /data)]
  out --> http[HTTP server]
  http --> visitor([Visitor])
```

| Component | Function |
| --- | --- |
| HTTP server | Serves the live build. Receives webhook calls. Serves the system endpoints. |
| Job queue | Collects triggers. Runs one sync-and-build job at a time. |
| Sync | Clones or fetches the repository. Checks out the tip of the branch. |
| Build | Reads the notes, resolves links, applies the theme, and writes a build output. Makes the new build output live. |

semiotics is one process in one container. It uses no external database and no external queue.

### 5.2 Container paths

| Container path | Contents | Keep on a volume |
| --- | --- | --- |
| `/data/repo/` | Working tree of the repository. semiotics owns it. Do not edit it. | Recommended |
| `/data/builds/<build-id>/` | One build output (section 14.3). | Recommended |
| `/data/builds/current` | Symbolic link to the live build. | Recommended |
| `/data/state/` | `known_hosts` and `state.json`. | Recommended |
| `/data/acme/` | TLS certificates and the ACME account key. Only for TLS mode `acme`. | Yes, if used |
| `/data/lfs/` | Git LFS objects (section 7.5). | Recommended |
| `/data/cache/` | Cache for incremental builds (section 14.7). semiotics can delete it at any time. | Recommended |
| `/run/secrets/` | Secret files, for example the SSH key. Read-only. | Not applicable |
| `/tmp/` | Temporary files. | No |

Mount a volume at `/data`. Without a volume, semiotics clones the repository again at each start. The site is then not available until the first build is complete.

Build ID format: `<UTC time as YYYYMMDDTHHMMSSZ>-<first 12 characters of the commit SHA>`. Example: `20261219T212200Z-3f9a1c2e7b40`.

---

## 6. Configuration

### 6.1 Sources and precedence

semiotics reads configuration from three sources:

1. Environment variables of the container. They hold deployment values and secrets.
2. The file `semiotics.yml` at the repository root. It holds site values and content values. The file is optional.
3. Built-in defaults.

If a value is in more than one source, the environment variable has priority. `semiotics.yml` has priority over the default.

semiotics reads environment variables one time, at the start. A change to an environment variable needs a container restart. semiotics reads `semiotics.yml` again at each build.

All relative paths in configuration are relative to the repository root.

### 6.2 Environment variables

"Secret" in the Default column means that the variable also has a `_FILE` form (section 6.3).

**Site**

| Variable | Default | Description |
| --- | --- | --- |
| `SEMIOTICS_DOMAIN` | Mandatory | Host name of the site, for example `notes.example.com`. A port is permitted for tests (`localhost:8080`). No scheme. No path. semiotics uses it for all absolute URLs. |
| `SEMIOTICS_SITE_SCHEME` | `https` | Scheme for absolute URLs. Use `http` only for tests on a local network. |
| `SEMIOTICS_CONTENT_ROOT` | `.` | Folder to publish. Overrides `content_root`. |
| `SEMIOTICS_HOME_NOTE` | Automatic | Path of the note for `/`. Overrides `home`. Refer to section 11.5. |
| `SEMIOTICS_THEME_PATH` | Built-in theme | Path of the theme folder. A relative path is in the repository. An absolute path is a container path, for example a mounted volume. Overrides `theme.path`. |

**Repository**

| Variable | Default | Description |
| --- | --- | --- |
| `SEMIOTICS_REPO_URL` | Mandatory | Clone URL. Permitted forms: `git@host:owner/repo.git`, `ssh://...`, `https://...`, `file:///path` (for tests). The URL must not contain a password or a token. |
| `SEMIOTICS_REPO_BRANCH` | Default branch of the remote | Branch to publish. |
| `SEMIOTICS_SSH_KEY` | None. Secret. | Private SSH key as text, for secret stores that give environment variables (section 6.3.1). Added in v1.3. |
| `SEMIOTICS_SSH_KEY_FILE` | `/run/secrets/semiotics_ssh_key`, if the file exists and `SEMIOTICS_SSH_KEY` has no value | Path of the private SSH key file. This is the `_FILE` form of `SEMIOTICS_SSH_KEY`. Types: Ed25519, ECDSA, and RSA with 3072 bits or more. |
| `SEMIOTICS_SSH_KEY_PASSPHRASE` | None. Secret. | Passphrase of the SSH key, if it has one. |
| `SEMIOTICS_SSH_HOST_KEY_CHECK` | `accept-new` | `accept-new` or `strict`. Refer to section 7.2. |
| `SEMIOTICS_SSH_KNOWN_HOSTS_FILE` | None | `known_hosts` file for the Git host. Necessary for `strict`. |
| `SEMIOTICS_REPO_USERNAME` | `git` | User name for HTTPS. |
| `SEMIOTICS_REPO_TOKEN` | None. Secret. | Token or password for HTTPS. |
| `SEMIOTICS_GIT_DEPTH` | `0` | Clone depth. `0` gets the full history. A different value removes dates from Git (section 9.5). |
| `SEMIOTICS_GIT_LFS` | `on` | `on` or `off`. `on` gets the Git LFS objects that the site uses (section 7.5). `off` keeps the v1.1 behavior (SYNC-9). |
| `SEMIOTICS_LFS_URL` | Automatic | URL of the Git LFS server. Use it only if the server is not at the default location (LFS-3). |

**Server**

| Variable | Default | Description |
| --- | --- | --- |
| `SEMIOTICS_PORT` | `8080` | TCP port for HTTP in the container. Map a host port to it with `-p <host port>:8080`. |
| `SEMIOTICS_TLS_MODE` | `off` | `off` or `acme`. Refer to section 15.1. |
| `SEMIOTICS_TLS_PORT` | `8443` | TCP port for HTTPS in the container. Only for TLS mode `acme`. |
| `SEMIOTICS_ACME_EMAIL` | None | Contact email for the ACME account. Necessary for TLS mode `acme`. |
| `SEMIOTICS_ACME_DIRECTORY` | `https://acme-v02.api.letsencrypt.org/directory` | Directory URL of the ACME server. Change it for a different certificate authority, or for the Let's Encrypt staging server in tests. |
| `SEMIOTICS_CSP` | Value from the theme | Value of the `Content-Security-Policy` header. `off` removes the header. |
| `SEMIOTICS_ACCESS_LOG` | `false` | `true` writes one log line for each HTTP request. |
| `SEMIOTICS_TRUSTED_PROXIES` | None | Comma-separated list of CIDR ranges. semiotics reads the client address from `X-Forwarded-For` only for requests from these ranges. |

**Triggers**

| Variable | Default | Description |
| --- | --- | --- |
| `SEMIOTICS_WEBHOOK_SECRET` | None. Secret. | Webhook secret. If it has no value, the webhook endpoint is off. |
| `SEMIOTICS_POLL_INTERVAL` | `5m` | Time between two polls. `0` stops the poll timer. Minimum: `30s`. |
| `SEMIOTICS_DEBOUNCE` | `2s` | Quiet time before a job starts (section 8.2). |

**Build, administration, and logs**

| Variable | Default | Description |
| --- | --- | --- |
| `SEMIOTICS_STRICT` | `false` | `true` changes build warnings into build errors. |
| `SEMIOTICS_BUILD_RETENTION` | `3` | Number of build outputs to keep, with the live build. Minimum: 2. |
| `SEMIOTICS_INCREMENTAL` | `true` | `false` makes each build a full build (section 14.7). |
| `SEMIOTICS_DATA_DIR` | `/data` | Container path for persistent data. |
| `SEMIOTICS_ADMIN_TOKEN` | None. Secret. | Bearer token for `/_semiotics/status`. If it has no value, the endpoint is off. |
| `SEMIOTICS_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |
| `SEMIOTICS_LOG_FORMAT` | `text` | `text` or `json`. |

### 6.3 Secrets

For each secret variable `<NAME>`, semiotics also reads `<NAME>_FILE`. Its value is the container path of a file that holds the secret. semiotics removes one newline at the end of the file content.

- **CFG-1** If `<NAME>` and `<NAME>_FILE` both have a value, semiotics must stop with a configuration error.
- **CFG-2** semiotics must not write a secret value to the logs, to an HTTP response, or to a build output.
- **CFG-3** semiotics must accept a key file or a secret file with any file mode, if the process can read the file. (Bind mounts and Docker secrets often have mode `0444` or the owner `root`.)

Use the `_FILE` variables with Docker secrets or read-only bind mounts. Do not put secrets in an image or in the notes repository.

#### 6.3.1 SSH key in an environment variable

Some container managers keep secrets as environment variables and cannot mount a file. Examples are the secret variables of a Dockhand or Portainer stack, and the secrets of a CI system. For these managers, put the private key in `SEMIOTICS_SSH_KEY`. Its `_FILE` form is `SEMIOTICS_SSH_KEY_FILE`, so CFG-1 applies to the two variables.

- **KEY-1** If `SEMIOTICS_SSH_KEY` has a value, semiotics must use that key for the sync (section 7.3) and for `git-lfs-authenticate` (LFS-4). It does not use the default key file `/run/secrets/semiotics_ssh_key`. It does not write the key to a file.
- **KEY-2** semiotics must accept the key in these forms. (Reason: many secret fields have only one line, and some change line breaks to spaces.)
  - The PEM text of the key, with LF or CRLF line breaks.
  - The PEM text on one line, with the two characters `\n` in place of each line break.
  - The PEM text on one line, with spaces in place of the line breaks.
  - The base64 encoding of the PEM text, on one line or on more lines.
  - Each of these forms in double or single quotes.
- **KEY-3** At start-up, semiotics must read the key and check its type (section 6.2) and its passphrase. If the key is not valid, the passphrase is missing or not correct, or `SEMIOTICS_REPO_URL` does not use SSH, semiotics stops with a configuration error (CFG-7).
- **KEY-4** An error message about the key must name the variable. It must not contain the value or a part of the value (CFG-2).

> **Note:** A user who can run `docker inspect` on the container can read its environment variables. A secret file is not in the output of `docker inspect`. If your container manager can mount a file, `SEMIOTICS_SSH_KEY_FILE` is safer.

To make the one-line forms of a key file `deploy_key`:

```sh
awk '{printf "%s\\n", $0}' deploy_key     # PEM with \n
base64 -w0 deploy_key                       # base64 (Linux)
base64 -i deploy_key                        # base64 (macOS)
```

### 6.4 Repository configuration file

The file `semiotics.yml` at the repository root controls the site and the content. All keys are optional. The values in this example are the defaults.

```yaml
content_root: "."            # Folder to publish.
home: ""                     # Note for "/". Empty: automatic (section 11.5).

site:
  title: ""                  # Empty: the domain.
  description: ""
  language: en               # BCP 47 language tag for <html lang>.
  author: ""
  timezone: UTC              # IANA time zone. For date display and for dates without a time zone.
  image: ""                  # Default Open Graph image. Attachment path or URL.
  indexing: true             # false: tell search engines not to index the site.

theme:
  path: ""                   # Empty: built-in theme.
  custom_css: ""             # CSS file that loads after the theme CSS. Example: publish.css
  params: {}                 # Free values for theme templates.

publish:
  mode: all                  # all | opt-in
  include: []                # Mode opt-in: patterns of notes to publish without frontmatter.
  exclude: []                # Patterns of files and folders that semiotics must not publish.
  attachments: referenced    # referenced | all

markdown:
  hard_line_breaks: true     # Same as Obsidian with "Strict line breaks" off.
  raw_html: true             # false: escape HTML in notes.
  unsupported_blocks: hide   # hide | code. Refer to section 10.9.

urls:
  lowercase: true            # Lowercase slugs.
  tags_path: tags            # URL prefix for tag pages.

features:
  backlinks: true
  toc: true
  search: true
  feed: true
  math: true
  mermaid: true
  graph: true               # Graph view (section 12.7).
  bases: true               # Bases (section 12.8). Added in v1.4.

feed:
  include: ["**"]            # Patterns of notes for the feed.
  sort: updated              # updated | created
  limit: 20
  content: summary           # summary | full

graph:
  path: graph                # URL prefix of the global graph page.
  depth: 1                   # Depth of the local graph on a note page. 1 to 3.

bases:                       # Added in v1.4. Refer to section 12.8.
  pages: referenced          # referenced | none. Pages for base files.
  max_rows: 1000             # Rows in a view without a limit. 1 to 10000.
  private_properties: []     # Frontmatter properties that a base must not read or show.
```

Patterns use the gitignore syntax. They are relative to the repository root.

- **CFG-4** If `semiotics.yml` is not valid YAML, or a key has an incorrect type, the build must fail. The error must give the key and the line number.
- **CFG-5** An unknown key must cause a warning, not an error. This lets an older semiotics version read a newer file.

### 6.5 Start-up checks

- **CFG-6** semiotics must check all environment variables before it starts the HTTP server.
- **CFG-7** If a mandatory variable has no value, or a value is not valid, semiotics must write one error line for each problem. Then it must stop with exit code 2.

Examples of values that are not valid:

- A domain with a scheme or a path.
- A poll interval of less than `30s`, other than `0`.
- A repository URL that contains a password or a token.
- TLS mode `acme` without `SEMIOTICS_ACME_EMAIL`.
- TLS mode `acme` with a domain that has a port, that is an IP address, or that has no `.`.
- TLS mode `acme` with `SEMIOTICS_SITE_SCHEME=http`.
- A `SEMIOTICS_LFS_URL` that does not start with `https://`.

---

## 7. Repository sync

### 7.1 Transport and authentication

| URL form | Authentication |
| --- | --- |
| `https://`, public repository | None |
| `https://`, private repository | `SEMIOTICS_REPO_USERNAME` and `SEMIOTICS_REPO_TOKEN` |
| `git@host:path` or `ssh://` | `SEMIOTICS_SSH_KEY` or `SEMIOTICS_SSH_KEY_FILE` |
| `file://` | None. For tests and local mounts. |

- **SYNC-1** semiotics must support the transports and the authentication in the table.
- **SYNC-2** semiotics must refuse a repository URL that contains a password or a token. Use `SEMIOTICS_REPO_TOKEN`.
- **SYNC-3** semiotics must only read from the remote. It must never push.

Use a credential that can only read one repository, for example a deploy key or a fine-grained token.

### 7.2 SSH host key check

| Mode | Function |
| --- | --- |
| `accept-new` | At the first connection, semiotics records the host key in `/data/state/known_hosts`. At each later connection, the host key must agree with the recorded key. |
| `strict` | The host key must be in `SEMIOTICS_SSH_KNOWN_HOSTS_FILE`. |

- **SYNC-4** If the host key does not agree with the recorded key, the sync must fail. semiotics must not replace the recorded key automatically.

> **Note:** `accept-new` trusts the host key of the first connection. If the network between your server and the Git host is not trusted, use `strict`. To make a `known_hosts` file, run `ssh-keyscan <host>` on a trusted computer. Compare the fingerprints with the values that the Git host publishes.

### 7.3 Sync procedure

- **SYNC-5** For each sync, semiotics must do these steps:
  1. If `/data/repo` does not hold a clone of `SEMIOTICS_REPO_URL`, delete `/data/repo`. Then clone only the configured branch into it.
  2. If the clone exists, fetch the branch from the remote.
  3. Read the commit SHA at the tip of the remote branch.
  4. Reset the working tree to that commit. Remove all files that Git does not track.
  5. Calculate the build key (section 14.1). If it is the same as the build key of the live build, stop. If not, start a build.
- **SYNC-6** semiotics follows the remote branch, not the local history. A force-push to the branch must not stop the sync.
- **SYNC-7** semiotics must not run code from the repository during a sync or a build. This includes Git hooks and Git filter drivers.
- **SYNC-8** semiotics does not fetch Git submodules in v1. A submodule folder stays empty, and semiotics writes the warning `W-SUBMODULE`.
- **SYNC-9** With `SEMIOTICS_GIT_LFS=off`, semiotics does not fetch Git LFS objects. If a file is an LFS pointer, semiotics does not publish it and writes the warning `W-LFS`. With `on`, section 7.5 applies.

### 7.4 Sync errors

- **SYNC-10** If a sync fails, the live build must not change. semiotics must write the cause to the log. Examples: authentication failed, host not found, branch not found, host key changed.
- **SYNC-11** After a failed sync, semiotics must try again after 30 s, 1 min, 2 min, and 4 min. After that, it must try again each 10 min. A new trigger or a successful sync stops this sequence.

### 7.5 Git LFS

Git LFS keeps large files, for example images, on a separate server. The repository holds a small pointer file in place of each large file. The pointer gives the SHA-256 hash (`oid`) and the size of the object.

- **LFS-1** With `SEMIOTICS_GIT_LFS=on`, semiotics must get the LFS object of each pointer file that it publishes. It publishes the object content in place of the pointer. It does not get the object of an attachment that it does not publish. (Reason: less data, and private files stay on the LFS server.) For a note, semiotics gets the object to apply the publish rules.
- **LFS-2** semiotics must not use the `git-lfs` binary or a Git filter driver (SYNC-7). It reads the pointer files and uses the Git LFS batch API (download operation, `basic` transfer) directly.
- **LFS-3** The LFS server URL is `SEMIOTICS_LFS_URL`. If it has no value, semiotics uses the default of the Git LFS specification for the repository URL. Example: `https://host/owner/repo.git/info/lfs`. semiotics does not read `.lfsconfig` from the repository (decision D14).
- **LFS-4** Authentication:
  - For an `https://` repository URL, semiotics sends `SEMIOTICS_REPO_USERNAME` and `SEMIOTICS_REPO_TOKEN` to the LFS server.
  - For an SSH repository URL, semiotics runs the remote command `git-lfs-authenticate <path> download` over SSH, with the same key and the same host key check (SYNC-4). The response gives the LFS server URL and the headers to use.
  - For a `file://` repository URL, semiotics reads the objects from `.git/lfs/objects/` in the source repository. There is no network access.
- **LFS-5** semiotics must send the repository credentials only to the LFS server host. For each object, the batch response gives a download URL and headers. semiotics sends only these headers to that URL. It must not send the repository credentials to a different host.
- **LFS-6** The LFS server URL and each download URL must use `https://`. semiotics refuses an `http://` URL.
- **LFS-7** semiotics must compare the SHA-256 hash and the size of each object with the pointer. If they do not agree, semiotics deletes the object, does not publish the file, and writes the warning `W-LFS`.
- **LFS-8** semiotics checks the size in the pointer before the download. If the size is more than the attachment limit (section 14.6), semiotics does not get the object. It writes the warning `W-FILE-SIZE`.
- **LFS-9** semiotics keeps the objects in `/data/lfs/objects/<oid[0:2]>/<oid[2:4]>/<oid>`. semiotics checks the hash before it puts an object in this folder. It does not get an object again if it is in this folder with the correct size. After each successful build, semiotics deletes the objects that no kept build output uses.
- **LFS-10** Errors:
  - If the LFS server is not available, authentication fails, or the server returns a `5xx` status, the build fails with the error `E-LFS`. The live build does not change (G5). semiotics tries again with the sequence of SYNC-11.
  - If the server says that an object does not exist (status `404` or `410` for the object), semiotics does not publish the file and writes the warning `W-LFS`.
- **LFS-11** `semiotics build`, `check`, and `preview` do not use the network for LFS. If the source folder is a Git working tree, they read the objects from `.git/lfs/objects/`. A pointer without a local object gets the warning `W-LFS`.
- **LFS-12** semiotics does not count the LFS objects in the build key. (Reason: the pointers in the commit identify the objects.)

semiotics does not fetch Git submodules (SYNC-8, decision D6).

---

## 8. Triggers

### 8.1 Trigger types

| Trigger | When |
| --- | --- |
| Start | One time, when the process starts. |
| Poll | Each `SEMIOTICS_POLL_INTERVAL`. |
| Webhook | A valid call to `POST /_semiotics/webhook`. |
| Signal | The process gets `SIGHUP`. Example: `docker kill --signal=HUP semiotics`. |
| Retry | After a failed sync (SYNC-11). |

### 8.2 Job queue

- **TRIG-1** At most one sync-and-build job runs at a time.
- **TRIG-2** If a trigger arrives while a job runs, semiotics marks one job as pending. More triggers during the same job do not add more jobs.
- **TRIG-3** semiotics starts a job when no new trigger arrives for `SEMIOTICS_DEBOUNCE`, or 30 s after the first trigger. The first of the two events starts the job.
- **TRIG-4** A `SIGHUP` trigger starts a build also when the build key did not change.

### 8.3 Webhook endpoint

The endpoint is `POST /_semiotics/webhook`.

- **HOOK-1** The endpoint is on only when `SEMIOTICS_WEBHOOK_SECRET` has a value. When the endpoint is off, it returns `404`.
- **HOOK-2** semiotics must verify each request with one of the methods in this table. It must compare values in constant time.

| Method | Header | Value | Git hosts |
| --- | --- | --- | --- |
| HMAC | `X-Hub-Signature-256` | `sha256=` and the hex HMAC-SHA256 of the body | GitHub and compatible hosts |
| HMAC | `X-Hub-Signature` | `sha256=` and the hex HMAC-SHA256 of the body | Bitbucket |
| HMAC | `X-Gitea-Signature`, `X-Forgejo-Signature` | Hex HMAC-SHA256 of the body | Gitea, Forgejo |
| Token | `X-Gitlab-Token` | The secret | GitLab |
| Token | `Authorization` | `Bearer ` and the secret | Scripts and other systems |

- **HOOK-3** semiotics must read at most 5 MiB of the request body. A larger body gets `413`.
- **HOOK-4** If the body is JSON with a `ref` field, and the value is not `refs/heads/<branch>`, semiotics must not add a trigger. It returns `200` with the status `ignored`.
- **HOOK-5** If the body has no `ref` field, semiotics adds a trigger. A sync is safe to repeat.
- **HOOK-6** semiotics must send the response before the job starts. It must not wait for the build.
- **HOOK-7** semiotics must accept at most 30 webhook requests in each minute. More requests get `429`.

| Status | Body | Cause |
| --- | --- | --- |
| `202` | `{"status":"queued"}` | The request is valid. semiotics added a trigger. |
| `200` | `{"status":"ignored"}` | The request is valid, but for a different branch. |
| `401` | `{"status":"unauthorized"}` | The signature or the token is not correct, or is not there. |
| `404` | Empty | The webhook is off. |
| `405` | Empty | The method is not `POST`. |
| `413` | Empty | The body is too large. |
| `429` | Empty | Too many requests. |

---

## 9. Content selection

### 9.1 Files that semiotics always excludes

- A file or a folder with a name that starts with `.`. Examples: `.git/`, `.obsidian/`, `.trash/`, `.github/`.
- `semiotics.yml`.
- The theme folder, if it is in the content root.
- `*.canvas` and `*.excalidraw.md` files. v1 does not support them.
- `*.base` files as attachments. A base file is never copied to the build output (BASE-1). With `features.bases: true`, semiotics reads base files for base embeds and base pages (section 12.8).
- Symbolic links (SEC-2).
- Files outside the content root.
- Files larger than the limits in section 14.6.

### 9.2 Publish rules

- **PUB-1** In mode `all`, semiotics publishes a note if both conditions are true:
  - The note is not excluded by section 9.1 or by `publish.exclude`.
  - The frontmatter of the note does not have `publish: false`.
- **PUB-2** In mode `opt-in`, semiotics publishes a note if both conditions are true:
  - The note is not excluded by section 9.1 or by `publish.exclude`.
  - The frontmatter has `publish: true`, or the path agrees with a `publish.include` pattern. `publish: false` always has priority.
- **PUB-3** If the frontmatter of a note is not valid YAML, semiotics must not publish the note. It must write the warning `W-FRONTMATTER` with the path and the line. (Reason: the frontmatter can contain `publish: false`.)
- **PUB-4** With `publish.attachments: referenced`, semiotics publishes an attachment only if a published note links to it or embeds it. With `all`, semiotics publishes each attachment that is not excluded.
- **PUB-5** Content that is not published must not appear in any file of the build output. This includes pages, folder lists, tag pages, tag counts, backlinks, the search index, the feed, the sitemap, and embeds.
- **PUB-6** Obsidian comments (`%% ... %%`) must not appear in any file of the build output. This includes HTML comments.

> **CAUTION:** In mode `all`, semiotics publishes every note that you do not exclude. Exclude private folders with `publish.exclude`, or use mode `opt-in`. The safest method is to keep private notes in a different repository.

### 9.3 Frontmatter properties

| Property | Type | Effect |
| --- | --- | --- |
| `title` | Text | Page title. Default: the file name without `.md`. |
| `aliases` | List of text | More names for wikilink resolution (section 10.3). |
| `tags` | List of text, or text | Tags of the note, in addition to inline tags. A `#` at the start is optional. |
| `publish` | Boolean | Publish control (section 9.2). |
| `permalink` | Text | URL path of the note, for example `about` or `/projects/semiotics/`. It replaces the slug. |
| `redirect_from` | List of text | Old URL paths. Each old path redirects to the note with status `301`. |
| `description` | Text | Page description. For `<meta name="description">`, Open Graph, the feed, and search results. |
| `image` (or `cover`) | Text | Open Graph image. An attachment path or a URL. |
| `created` (or `date`) | Date or date-time | Creation date. Replaces the date from Git. |
| `updated` (or `modified`) | Date or date-time | Update date. Replaces the date from Git. |
| `cssclasses` | List of text | CSS classes on the `<article>` element, as in Obsidian. |
| `layout` | Text | Theme template for the note. Default: `note`. |
| `order` | Number | Position in folder lists. Lower numbers come first. |
| `toc` | Boolean | Shows or hides the table of contents for this note. |
| `noindex` | Boolean | `true`: tells search engines not to index the note. semiotics does not put the note in the sitemap. |
| `feed` | Boolean | `false`: semiotics does not put the note in the feed. |

- **FM-1** semiotics must give all frontmatter values to the theme in `.Page.Params` (section 13.4).
- **FM-2** If a property has an incorrect type, semiotics ignores the property and writes the warning `W-PROPERTY`. Exception: if `publish` has an incorrect type, semiotics does not publish the note.
- **FM-3** A date has the form `YYYY-MM-DD` or an RFC 3339 date-time. A value without a time zone uses `site.timezone`.

### 9.4 Titles

- The page title is the `title` property. If the note has no `title`, the page title is the file name without `.md`.
- **TITLE-1** If the first block of the note body is a level-1 heading with the same text as the page title, semiotics must remove that heading. The comparison ignores case and spaces at the ends. (Reason: the theme shows the title. This prevents two equal headings.)
- The title of a folder is the folder name. If the folder has a folder note (section 11.4), the title of that note is the folder title.

### 9.5 Dates

- **DATE-1** The `created` date is the frontmatter value. If there is no value, it is the author date of the first commit that added the file.
- **DATE-2** The `updated` date is the frontmatter value. If there is no value, it is the author date of the last commit that changed the file.
- **DATE-3** If the Git history is not available, the date has no value. semiotics must not use the modification time of the file. (Reason: a clone sets all modification times to the clone time.)

The Git history is not available when `SEMIOTICS_GIT_DEPTH` is not `0`, or when `semiotics build` reads a folder that is not a Git working tree.

In v1, semiotics does not follow renames. A renamed file gets a new `created` date. To keep the old date, set the `created` property.

---

## 10. Markdown and Obsidian syntax

### 10.1 Base syntax

- **MD-1** semiotics must render CommonMark 0.31 with these extensions: GFM tables, GFM task lists, GFM strikethrough, GFM autolinks, footnotes (`[^1]`), and inline footnotes (`^[text]`).
- **MD-2** With `markdown.hard_line_breaks: true`, a single newline in a paragraph becomes a line break (`<br>`).
- **MD-3** Each heading gets an `id` attribute. The `id` is the heading text after the slug steps 2 to 7 in section 11.1, in lowercase. If two headings get the same `id`, the second gets the suffix `-1`, the third gets `-2`, and so on.
- **MD-4** A fenced code block with a language gets syntax highlight through CSS classes. semiotics must not use `style` attributes for the highlight. (Reason: a theme can then use a strict Content-Security-Policy.)

### 10.2 Obsidian syntax

| Syntax | Example | Output |
| --- | --- | --- |
| Wikilink | `[[Note]]`, `[[Note\|text]]` | Link to the note (section 10.3). |
| Heading link | `[[Note#Heading]]`, `[[#Heading]]` | Link to the heading `id`. |
| Block link | `[[Note#^abc123]]` | Link to `#block-abc123`. |
| Block ID | `Text. ^abc123` at the end of a block | semiotics removes `^abc123` from the text. The block element gets `id="block-abc123"`. |
| Note embed | `![[Note]]`, `![[Note#Heading]]`, `![[Note#^abc123]]` | The content of the note, the section, or the block (section 10.5). |
| File embed | `![[a.png]]`, `![[a.png\|300]]`, `![[a.png\|300x200]]`, `![[a.png\|A cat\|300]]` | An image, audio, video, or PDF element (section 10.5). |
| Callout | `> [!warning] Title` | Callout element (section 10.6). |
| Foldable callout | `> [!faq]- Title`, `> [!faq]+ Title` | `<details>` element. `-` is closed. `+` is open. |
| Highlight | `==text==` | `<mark>text</mark>` |
| Comment | `%%text%%`, or a block between two `%%` lines | Removed (PUB-6). |
| Tag | `#tag`, `#parent/child` | Link to the tag page (section 10.7). |
| Math | `$x^2$`, `$$ ... $$` | Math markup (section 10.8). |
| Diagram | Code block with the language `mermaid` | Diagram markup (section 10.8). |
| Task status | `- [ ]`, `- [x]`, `- [-]`, `- [/]` | A check box that a visitor cannot change, with `data-task="<character>"`. |

- **OBS-1** semiotics must render all syntax in this table.
- **OBS-2** semiotics must not change wikilinks, tags, highlights, or comments inside code spans and code blocks.
- **OBS-3** semiotics must obey backslash escapes, as CommonMark does. `\[\[text]]` is not a wikilink.
- **OBS-4** In a table cell, `[[Note\|text]]` is a wikilink with the display text `text`, as in Obsidian.

### 10.3 Link resolution

semiotics resolves the target of wikilinks, embeds, and relative Markdown links (`[text](path.md)`) with this procedure.

The inputs are:

- `T`: the link target without the `#` part and without the `|` part.
- `S`: the path of the note that contains the link.

The candidate names are `T.md` and, if the last segment of `T` contains a `.`, also `T`. At each step, a note has priority over an attachment.

1. If `T` is empty (for example `[[#Heading]]`), the result is `S`.
2. For a Markdown link, decode the percent-encoding in `T`. For all links, normalize `T` to Unicode NFC.
3. Exact path: find a published file with a path that is equal to a candidate name. The path is relative to the content root.
4. Relative path: find a published file at the candidate name, relative to the folder of `S`.
5. Path suffix: find the published files with a path that ends with `/` and a candidate name, or that is equal to a candidate name.
6. Alias: find the published notes that have `T` in `aliases`. Wikilinks and embeds only.
7. If no step finds a file, the link is unresolved (section 10.4).

semiotics stops at the first step that finds a file. For a Markdown link, semiotics does step 4 before step 3.

If a step finds more than one file, semiotics selects one file with these rules, in this order:

1. A file in the same folder as `S`.
2. The file with the shortest path: the fewest segments, then the fewest characters.
3. The first path in byte order.

semiotics then writes the warning `W-LINK-AMBIGUOUS`.

- **LINK-1** All comparisons ignore case (Unicode simple case folding) after NFC normalization.
- **LINK-2** A heading part `#Heading` becomes the heading `id` (MD-3). For `#A#B`, semiotics uses the last part, `B`. A block part `#^abc123` becomes `#block-abc123`. If the target has no such heading or block, the link goes to the page without the fragment, and semiotics writes the warning `W-LINK-FRAGMENT`.
- **LINK-3** A resolved link to a note becomes `<a href="<URL>" class="internal-link">`. The display text is the text after `|`. If there is no `|`, the display text is the target as written, without `.md`. For a heading link, the display text is `Note > Heading`, as in Obsidian.
- **LINK-4** An external link (a URL with a scheme) gets `class="external-link"` and `rel="noopener"`. semiotics does not change it in other ways.
- **LINK-5** A link must not resolve to a file outside the content root. A `..` segment that goes above the content root gives an unresolved link.

Section 19.6 has examples.

### 10.4 Unresolved links

- **LINK-6** A link to a note that does not exist, and a link to a note that is not published, must give the same output: `<span class="internal-link is-unresolved">display text</span>`. (Reason: a different output tells visitors that a private note exists.)
- **LINK-7** For a link to a file that does not exist, semiotics writes the warning `W-LINK-UNRESOLVED`. For a link to a note that is not published, semiotics writes only a `debug` log line. (Reason: in mode `opt-in`, many links go to notes that are not published.)

### 10.5 Embeds

| Type | Extensions | Output |
| --- | --- | --- |
| Image | `png`, `jpg`, `jpeg`, `gif`, `webp`, `avif`, `svg`, `bmp` | `<img loading="lazy" decoding="async">` |
| Audio | `mp3`, `wav`, `ogg`, `m4a`, `flac`, `opus` | `<audio controls>` |
| Video | `mp4`, `webm`, `ogv`, `mov` | `<video controls>` |
| PDF | `pdf` | `<iframe>` with a link to the file as fallback. A `#page=N` part stays on the URL. |
| Note | `md`, or no extension | The rendered content of the note. |
| Base | `base` | The base output (section 12.8). Added in v1.4. |
| Other | All other extensions | A link to the file. |

- **EMB-1** In a file embed, a value after `|` with the form `W` sets the width in pixels. A value with the form `WxH` sets the width and the height. A different value is the alt text of the image.
- **EMB-2** If an image embed has no alt text, the `alt` attribute is empty.
- **EMB-3** semiotics should read the pixel size of each raster image and write the `width` and `height` attributes. If the embed sets only the width, semiotics calculates the height from the aspect ratio. (Reason: the browser can then keep the space for the image before it loads it.)
  - The formats are PNG, JPEG, GIF, WebP, AVIF, and BMP. semiotics reads only the file header.
  - The size is the size that the browser shows. If the EXIF orientation of a JPEG file (5 to 8) or the rotation of an AVIF file (90 or 270 degrees) turns the image, the width and the height change places.
  - If semiotics cannot read the size, the `img` element gets only the values of the embed. This is not a warning.
  - A Markdown image `![alt](path)` with a relative path also gets both attributes.
- **EMB-4** A note embed becomes `<div class="embed" data-embed-src="<URL>">` with the rendered content and a link to the source note. For a heading, the content is the section from the heading to the next heading of the same or a higher level. For a block, the content is only that block.
- **EMB-5** Links in embedded content resolve relative to the embedded note, not relative to the note that contains the embed.
- **EMB-6** Headings in embedded content do not get an `id`. They are not in the table of contents.
- **EMB-7** The maximum embed depth is 5. A deeper embed, or an embed cycle (A embeds B, and B embeds A), becomes a link. semiotics writes the warning `W-EMBED-LIMIT`.
- **EMB-8** An embed of a note that is not published, or that does not exist, gives the output of LINK-6. semiotics must never embed the content of a note that is not published.
- **EMB-9** A Markdown image `![alt](path)` with a relative path resolves with section 10.3. A Markdown image with a URL stays as it is.

### 10.6 Callouts

- **CALL-1** semiotics must recognize these callout types and aliases, as in Obsidian:

| Type | Aliases |
| --- | --- |
| `note` | None |
| `abstract` | `summary`, `tldr` |
| `info` | None |
| `todo` | None |
| `tip` | `hint`, `important` |
| `success` | `check`, `done` |
| `question` | `help`, `faq` |
| `warning` | `caution`, `attention` |
| `failure` | `fail`, `missing` |
| `danger` | `error` |
| `bug` | None |
| `example` | None |
| `quote` | `cite` |

- **CALL-2** `data-callout` holds the type as written, in lowercase. `data-callout-kind` holds the main type from the table. For an unknown type, `data-callout-kind` is `note`. (A custom CSS file can style custom types.)
- **CALL-3** The title is the text after the type marker. If there is no text, the title is the type as written, with a capital first letter.
- **CALL-4** Callouts can be in other callouts.

Output for a callout:

```html
<div class="callout" data-callout="tldr" data-callout-kind="abstract">
  <div class="callout-title">Summary</div>
  <div class="callout-content">...</div>
</div>
```

Output for a foldable callout that is open (`+`):

```html
<details class="callout" data-callout="faq" data-callout-kind="question" open>
  <summary class="callout-title">Title</summary>
  <div class="callout-content">...</div>
</details>
```

### 10.7 Tags

- A tag starts with `#`. It contains Unicode letters, digits, `_`, `-`, and `/`. It must contain at least one character that is not a digit.
- **TAG-1** semiotics compares tags without case. The tag page shows the spelling that occurs most frequently. For equal counts, it shows the first spelling in byte order.
- **TAG-2** The nested tag `#a/b` is the tag `a/b`. The page for `a` lists the notes with `a` and with all tags below `a`.
- **TAG-3** An inline tag becomes `<a href="/tags/a/b/" class="tag">#a/b</a>`.
- **TAG-4** semiotics counts a tag only on published notes. A tag that only notes that are not published use has no page.

### 10.8 Math and diagrams

- **MATH-1** Inline math becomes `<span class="math math-inline">\( ... \)</span>`. Block math becomes `<div class="math math-display">\[ ... \]</div>`. semiotics escapes the math text for HTML and does not process it as Markdown.
- **MATH-2** semiotics uses the Pandoc rule for inline math. The first `$` must have a character that is not a space immediately to its right. The last `$` must have a character that is not a space immediately to its left, and no digit immediately to its right. (Reason: text such as `$5 and $10` is not math.)
- **MERM-1** A code block with the language `mermaid` becomes `<pre class="mermaid">` with the escaped source.
- **MERM-2** `.Page.HasMath` and `.Page.HasMermaid` tell the theme if the page contains math or diagrams. The theme loads the renderer only for these pages.

The built-in theme includes KaTeX and Mermaid as local files. It loads no script from other hosts.

### 10.9 Raw HTML and unsupported syntax

- **HTML-1** With `markdown.raw_html: true`, semiotics copies HTML from notes to the output without change. With `false`, semiotics escapes the HTML.
- **HTML-2** These code block languages come from Obsidian plugins: `dataview`, `dataviewjs`, `tasks`, `query`. With `unsupported_blocks: hide`, semiotics removes these blocks and writes one warning `W-UNSUPPORTED` for each note. With `code`, semiotics shows them as usual code blocks.
- **HTML-3** An embed of a `.canvas` file or an `.excalidraw.md` file gives the output of LINK-6, and the warning `W-UNSUPPORTED`.
- **HTML-4** A code block with the language `base` is a base block (section 12.8). It never shows as a code block (BASE-2).

---

## 11. URLs and routes

### 11.1 Slug rules

- **URL-1** semiotics makes the slug of each path segment with these steps:
  1. For a note, remove the extension `.md`.
  2. Normalize the text to Unicode NFC.
  3. If `urls.lowercase` is `true`, change the text to lowercase.
  4. Replace each sequence of whitespace with one `-`.
  5. Remove all characters except Unicode letters, Unicode digits, `-`, `_`, and `.`.
  6. Replace each sequence of two or more `-` with one `-`. Remove `-` at the start and at the end.
  7. If the result is empty, use `untitled`.

| File | URL |
| --- | --- |
| `Projects/My Note.md` | `/projects/my-note/` |
| `Projects/What's new?.md` | `/projects/whats-new/` |
| `Assets/Photo 1.JPG` | `/assets/photo-1.jpg` |

- A note URL is `/<folder slugs>/<note slug>/`.
- An attachment URL is `/<folder slugs>/<file slug>`. The extension is in lowercase.
- **URL-2** semiotics must percent-encode URLs (RFC 3986) in all output.
- **URL-3** The same file path and the same configuration must always give the same URL. Only a new slug conflict (URL-5) can change a URL.

### 11.2 Routes

| Route | Content |
| --- | --- |
| `/` | Home page (section 11.5). |
| `/<note path>/` | Note page. |
| `/<folder path>/` | Folder page. |
| `/<attachment path>` | Attachment. |
| `/<base path>/` | Base page (BASE-40). Added in v1.4. |
| `/tags/` | List of all tags. The prefix comes from `urls.tags_path`. |
| `/tags/<tag path>/` | Tag page. |
| `/feed.xml` | Atom feed. |
| `/sitemap.xml` | Sitemap. |
| `/robots.txt` | Robots file. |
| `/_theme/...` | Theme static files. |
| `/_semiotics/search.json` | Search index. |
| `/graph/` | Global graph page (GRAPH-4). The prefix comes from `graph.path`. |
| `/_semiotics/graph.json` | Graph data (GRAPH-1). |
| `/_semiotics/health` | Liveness check. |
| `/_semiotics/ready` | Readiness check. |
| `/_semiotics/status` | Status. Needs the admin token. |
| `/_semiotics/webhook` | Webhook. `POST` only. |

### 11.3 URL conflicts and redirects

- **URL-4** These routes are reserved: `/_theme/`, `/_semiotics/`, `/feed.xml`, `/sitemap.xml`, `/robots.txt`, the tag prefix, and the graph prefix (with `features.graph: true`). If a note, a folder, or an attachment gets a reserved URL, the build fails with the error `E-ROUTE`. The error names the file and the configuration key that can solve the conflict.
- **URL-5** If two files get the same URL, the file with the first path in byte order gets the URL. The other files get the suffix `-2`, `-3`, and so on. semiotics writes the warning `W-SLUG-COLLISION`. This rule also applies to `permalink` values.
- **URL-6** A request for a note URL or a folder URL without the `/` at the end gets a `301` redirect to the URL with `/`.
- **URL-7** Each `redirect_from` value gets a `301` redirect to its note. The slug URL of the home note gets a `301` redirect to `/`. A redirect target is always a path in the same site.

### 11.4 Folder pages

- **FOLD-1** A folder page exists for each folder that contains at least one published note, directly or in a subfolder.
- **FOLD-2** A folder note gives the content of the folder page. A folder note is one of these notes, in this order of priority: `index.md` in the folder, a note in the folder with the same name as the folder (`Projects/Projects.md`), or a note next to the folder with the same name as the folder (`Projects.md`). The folder note has no page of its own.
- **FOLD-3** The folder page lists the subfolders and the notes. The sort order is: the `order` property (low to high, notes without `order` come last), then the title in natural order, without case. In natural order, `2` comes before `10`.

### 11.5 Home page

- **HOME-1** semiotics selects the home note with these rules, in this order:
  1. `SEMIOTICS_HOME_NOTE`. If it has no value, `home` in `semiotics.yml`.
  2. `index.md` at the content root.
  3. `README.md` at the content root.
  4. `Home.md` at the content root.
  5. If none of these exists, the home page is the folder page of the content root.
- **HOME-2** If the home note is configured (rule 1), but it does not exist or is not published, the build fails with the error `E-HOME`.
- **HOME-3** The home page uses the theme template `home`. If the theme has no `home` template, it uses `note`.

---

## 12. Generated pages and files

### 12.1 Note page

The theme gets the data in section 13.4 for each note page.

- **PAGE-1** Backlinks are the published notes that link to the note or embed it. Each note occurs one time. A note is not in its own backlinks. The sort order is by title.
- **PAGE-2** The table of contents holds all headings of the note body, with the level, the text, and the `id`. The theme selects the levels to show.
- **PAGE-3** Breadcrumbs go from the home page, through each folder, to the page.
- **PAGE-4** semiotics calculates the word count and the reading time at 200 words per minute.

### 12.2 Tag pages

- **TAGP-1** `/tags/` lists all tags with the number of notes for each tag. The sort order is by name.
- **TAGP-2** `/tags/<tag>/` lists the notes with the tag (TAG-2). The sort order is by `updated` date (newest first), then by title.

### 12.3 Feed

- **FEED-1** `/feed.xml` is an Atom 1.0 feed. It contains at most `feed.limit` published notes that agree with `feed.include` and do not have `feed: false`.
- **FEED-2** The sort order is by the `feed.sort` date, newest first. A note without that date is not in the feed.
- **FEED-3** Each entry has: `id` (the permalink), `title`, `updated`, `published` (the `created` date), and `link`.
- **FEED-4** With `feed.content: summary`, the entry has a `summary`. The summary is the `description` property. If there is no `description`, it is the first paragraph as plain text, at most 300 characters. With `full`, the entry has the full HTML `content`.
- **FEED-5** All URLs in the feed are absolute.

### 12.4 Sitemap and robots file

- **SEO-1** `/sitemap.xml` lists all note pages, folder pages, and tag pages, except notes with `noindex: true`. Each URL has `lastmod` from the `updated` date.
- **SEO-2** `/robots.txt` contains `User-agent: *`, then `Allow: /` (or `Disallow: /` with `site.indexing: false`), then `Sitemap: <absolute URL of the sitemap>`.
- **SEO-3** With `site.indexing: false`, or `noindex: true` on a note, `.Page.NoIndex` is `true`. The theme then writes `<meta name="robots" content="noindex">`.

### 12.5 Search index

- **SRCH-1** With `features.search: true`, semiotics writes `/_semiotics/search.json`. It has one entry for each published note: URL, title, aliases, tags, headings, and the plain text of the body. The text is at most 10,000 characters. It does not include embedded content.
- **SRCH-2** Search runs in the browser. The server has no search endpoint.
- **SRCH-3** The built-in theme loads the index only when the visitor uses the search box for the first time.

### 12.6 Page not found

- **NF-1** semiotics renders the theme template `404` to `404.html` in the build output. A request for an unknown URL gets this page with the status `404`.

### 12.7 Graph view

The graph view shows the published notes as nodes, and the links between them as lines. It is similar to the graph view of Obsidian.

- **GRAPH-1** With `features.graph: true`, semiotics writes `/_semiotics/graph.json`. It has:
  - `nodes`: one entry for each published note, with `id` (an integer), `url`, `title`, `tags`, and `folder` (the folder URL).
  - `edges`: one entry for each pair of published notes where the first note links to the second note or embeds it. Each entry has `source` and `target` (node IDs).
- **GRAPH-2** An edge occurs one time for each pair. A note that links to itself has no edge. An unresolved link has no edge. A link to an attachment has no edge (decision D12).
- **GRAPH-3** `graph.json` must not contain data of a note that is not published (G4). A link from a published note to a note that is not published has no edge.
- **GRAPH-4** semiotics renders the theme template `graph` to `/<graph.path>/`. `.Page.Kind` is `graph`. The page shows all nodes. With `features.graph: false`, semiotics does not write `graph.json` or the graph page.
- **GRAPH-5** The note page of the built-in theme shows a local graph: the note, and the notes at a distance of `graph.depth` links or less, in the two directions.
- **GRAPH-6** The built-in theme loads `graph.json` and the graph script only when the graph area is visible for the first time. (Reason: DEF-6.) The graph script is a local file (DEF-5). It is 40 KB or less after compression.
- **GRAPH-7** A visitor can move and zoom the graph with a mouse, with touch, and with the keyboard. A click on a node, or `Enter` on a node, opens the note. The node of the current note has a different color.
- **GRAPH-8** The graph is an addition to the page, not the only way to get its data. The note page shows the links of the note as text (`.Page.Outlinks` and `.Page.Backlinks`). The graph page has a text alternative that tells that the folder pages and the tag pages list the same notes. With JavaScript off, the graph area does not show.
- **GRAPH-9** The global graph should show 5,000 nodes and 20,000 edges in 3 s or less on a current laptop, and then move at 30 frames each second or more. The built-in theme calculates the layout in a Web Worker, so that the page stays responsive while the layout changes.

### 12.8 Bases

Obsidian Bases (a core plugin of Obsidian 1.9 and later) shows notes as a table, cards, a list, or a kanban board. A base selects notes with filters, calculates formulas, and sorts and groups the results. semiotics renders bases at build time to static HTML. It is similar to the reading view of a base in Obsidian. A visitor cannot edit a base or the notes in it.

Added in v1.4 (milestone M6). Before v1.4, semiotics handles a base as an attachment or as a code block. Thus a link or an embed can publish the YAML source of the base. Refer to the CAUTION at the end of section 12.8.1.

#### 12.8.1 Base sources and publication

| Source | Example | Name in this section |
| --- | --- | --- |
| A file with the extension `.base` in the content root | `Reading/Books.base` | Base file |
| A fenced code block with the language `base` in a note | ` ```base ` | Base block |
| An embed of a base file | `![[Books.base]]`, `![[Books.base#Shelf]]` | Base embed |

A base file and a base block contain YAML with the keys `filters`, `formulas`, `properties`, `summaries`, and `views`, as the Obsidian Help documents them ("Bases syntax").

- **BASE-1** A base file is not a note and not an attachment. PUB-4 does not apply to it. semiotics must never copy a base file to the build output, also with `publish.attachments: all`.
- **BASE-2** The YAML source of a base must not appear in any file of the build output. This includes the filter expressions, the formula expressions, the summary expressions, and the property keys and the view keys that are not shown. It includes HTML comments, `data-*` attributes, JSON, the search index, and the feed. It applies to a base file and to a base block, with `features.bases` `true` or `false`, with `markdown.unsupported_blocks: code`, and when the base has an error. (Reason: a filter can contain the names of private folders, tags, notes, and properties.)
- **BASE-3** A base file is available if section 9.1 and `publish.exclude` do not exclude it. A base file that is not available gives the same output as a file that does not exist: a base embed gives the output of LINK-6, and a link gives the output of LINK-6.
- **BASE-4** With `bases.pages: referenced`, an available base file gets a base page (section 12.8.6) only if a published note links to it or embeds it. With `none`, no base file gets a page. A link to a base file without a page gives the output of LINK-6. Mode `opt-in` does not change this rule: the base page shows only published data (BASE-6).
- **BASE-5** With `features.bases: false`:
  - A base block obeys HTML-2 as an unsupported block. With `unsupported_blocks: code`, semiotics removes the block also, because of BASE-2.
  - A base embed gives the output of HTML-3 and the warning `W-UNSUPPORTED`.
  - A link to a base file gives the output of LINK-6.
  - No base file gets a page.

> **CAUTION:** semiotics versions before v1.4 publish a base file as an attachment when a published note links to it or embeds it, and show a base block as code. If you use an older version with a vault that has bases, add `"*.base"` to `publish.exclude`, and remove base blocks from published notes.

#### 12.8.2 Query data

The query data is the data that a base can read. It has one row for each published note.

- **BASE-6** The rows of a base are the published notes only. A note that is not published must not have an effect on the base output. Thus two vaults that are different only in content that is not published must give the same base output, byte for byte. This applies to rows, cells, groups, group counts, summaries, result counts, the "no results" text, and errors. (Reason: G4, PUB-5. A count or a group name can tell a visitor that a private note exists.)
- **BASE-7** semiotics evaluates the filters of a base only for published notes. It must not evaluate a filter or a formula with the data of a note that is not published.
- **BASE-8** In v1.4, attachments are not rows (decision D23). `file.ext` is always `md` for a row.
- **BASE-9** Each lookup to a different file must see only published notes and published attachments. A file that is not published gives the same result as a file that does not exist. This applies to:
  - `file(path)`, `link(path)`, `link.asFile()`, `image(path)`.
  - `file.links`, `file.embeds`, `file.backlinks`, `file.hasLink()`, `link.linksTo()`.
  - `this` (section 12.8.3).
- **BASE-10** `file.links` and `file.embeds` contain the links and embeds of the note body, in the order of the text. A link to a note that is not published is an unresolved link, as in LINK-6. `file.hasLink()` and `link.linksTo()` compare resolved targets only. An unresolved link agrees with no file.
- **BASE-11** `file.backlinks` contains only published notes (PAGE-1).
- **BASE-12** File properties come from the semiotics data, not from the file system:

| Property | Value |
| --- | --- |
| `file.name` | File name with `.md`. |
| `file.basename` | File name without `.md`. |
| `file.path` | Path relative to the content root. |
| `file.folder` | Folder path relative to the content root. Empty for the content root. |
| `file.ext` | `md`. |
| `file.size` | Size of the note file in bytes. |
| `file.ctime` | `created` date (DATE-1). Empty if not known. |
| `file.mtime` | `updated` date (DATE-2). Empty if not known. |
| `file.tags` | Tags of the note: frontmatter tags and inline tags. |
| `file.properties` | The frontmatter values, without the properties in `bases.private_properties`. |

  semiotics must not use the modification time or the creation time of a file (DATE-3).
- **BASE-13** `bases.private_properties` is a list of frontmatter property names. A base must not read or show these properties. A reference to one of them gives an empty value, the same as a property that does not exist. Comparisons ignore case. (Reason: frontmatter can hold values that the owner uses in Obsidian, but does not want on the site, for example contact data. Without this key, one column in a base can show such a value for all notes.)
- **BASE-14** semiotics must not write a file or a field that holds the query data, for example a JSON file for a client-side query. The build output contains only the cells that the views show. (Reason: a client-side data set would send all properties of all notes to each visitor.)
- **BASE-15** A base does not add backlinks, graph edges (GRAPH-1), or tag counts. A link in a cell does not make the target note a backlink source. (Reason: Obsidian does the same. A base can list many notes, and the backlinks would then be noise.)
- **BASE-16** A link in a cell to a published attachment counts as a reference for PUB-4. Thus `publish.attachments: referenced` publishes a cover image that a cards view shows. An attachment that `publish.exclude` excludes is not published (PUB-4).

#### 12.8.3 Evaluation

- **BASE-17** semiotics must support the filter syntax, the operators, the formula syntax, the property types, and the functions of the Obsidian Help pages "Bases syntax" and "Functions". The function list of 2026-12-23 is in Appendix B.
- **BASE-18** `this` is the note that contains the base block, or the note that contains the base embed. In a note embed (EMB-4), `this` is the embedded note that contains the base, not the note that contains the note embed. On a base page, `this` is the base file. The properties of a base file are its file properties only.
- **BASE-19** `now()` and `today()` give the build time (`.Site.Build.Time`) in `site.timezone`. All bases of one build use the same value. (Reason: the site is static. A theme can show the build time near a base.)
- **BASE-20** `random()` must give a value that depends only on the commit SHA, the path of the base source, and the row. (Reason: INC-1.)
- **BASE-21** A regular expression uses the RE2 syntax. A pattern that RE2 does not support is a formula error. (Reason: RE2 runs in linear time.)
- **BASE-22** `html()` obeys `markdown.raw_html`. With `false`, semiotics escapes the value.
- **BASE-23** If semiotics cannot evaluate a formula for a row, the cell shows the text `Error` with `class="base-error"`. The cell must not show the formula, the error message, or a value of a different note. semiotics writes the warning `W-BASE` with the path of the base source, the line, the formula name, and the message. It writes one warning for each formula, not for each row.
- **BASE-24** If a base has YAML that is not valid, or an unknown top-level key, or an expression with a syntax error, the base output is the text "This base cannot be shown." with `class="base-error"`. semiotics writes the warning `W-BASE` with the path and the line. With `SEMIOTICS_STRICT=true`, the build fails (BLD-7).
- **BASE-25** The evaluation must stop at the limits in section 14.6. If a base goes above a limit, the base output is the text of BASE-24, and semiotics writes the warning `W-BASE`.

#### 12.8.4 Views

| Layout | Output |
| --- | --- |
| `table` | `<table>`. One row for each result. One column for each item of `order`. |
| `cards` | A list of cards. Each card has the image of the view and the properties of `order`. |
| `list` | `<ul>`, or `<ol>` if the view is a numbered list. |
| `kanban` | One column for each group of `groupBy`, in `groupOrder` order. Each card has the properties of `order`. |
| `map` | Not supported in v1.4. A later version adds it (decision D24, section 12.8.8). |
| Other layouts | Not supported. Community plugins add them. |

- **BASE-26** semiotics must render the layouts `table`, `cards`, `list`, and `kanban`. It must obey `filters`, `sort`, `groupBy`, `groupOrder`, `limit`, `order`, `summaries`, and the `displayName` values of `properties`.
- **BASE-27** A view with an unsupported layout shows the text "This view cannot be shown on the web." semiotics writes the warning `W-UNSUPPORTED`. The other views of the base show as usual.
- **BASE-28** The default sort is by `file.name`, in natural order (FOLD-3). semiotics must sort in the same order on each build (URL-3). Equal values keep the order of `file.path` in byte order.
- **BASE-29** A view shows at most `limit` rows. If the view has no `limit`, it shows at most `bases.max_rows` rows. If a view has more results, it shows the text "N more results are not shown." (Reason: DEF-6. The page size must have a limit.)
- **BASE-30** A cell shows its value with these rules:

| Type | Output |
| --- | --- |
| Text | Escaped text. A text value that is only a wikilink (`[[Note]]`) is a link (LINK-3, LINK-6). |
| Number | The number, as Obsidian shows it. |
| Boolean | A check box that a visitor cannot change. |
| Date | `YYYY-MM-DD`, or `YYYY-MM-DD HH:mm` if the value has a time, in `site.timezone`. `<time datetime>` with the RFC 3339 value. |
| Duration | The text of the duration, as Obsidian shows it. |
| List | The items, separated by `, `. |
| Link, file | A link (LINK-3). A link to a file that is not published gives the output of LINK-6. |
| Image (`image()`, or an image attachment in the card image) | `<img loading="lazy" decoding="async" alt="">` (EMB-2, EMB-3). |
| Empty | An empty cell. |

- **BASE-31** The first column of `file.name` and of `file.basename` is a link to the note.
- **BASE-32** Groups are `<tbody>` elements for a table, and sections for the other layouts. Each group has a heading with the group value and the number of rows. Rows without a value are in the group "None", at the end.
- **BASE-33** Summaries are in `<tfoot>` for a table. The other layouts do not show summaries, as in Obsidian. A summary uses only the rows of the view after `filters` and before `limit`.
- **BASE-34** A base output with more than one view shows all views. Each view has a heading with its name. The built-in theme shows the views as tabs when JavaScript is on (DEF-4). A base embed with `#View` shows only that view. If the view does not exist, the embed shows the first view and semiotics writes the warning `W-LINK-FRAGMENT`.
- **BASE-35** A view with no results shows the text "No results."

#### 12.8.5 HTML output

semiotics writes the base output into the note content, as it does for an embed (EMB-4). The output has fixed class names, so that a theme can style it.

```html
<div class="base" data-base-src="/reading/books/">
  <section class="base-view" data-base-layout="table" id="base-1-shelf">
    <h3 class="base-view-title">Shelf</h3>
    <table class="base-table">
      <thead><tr><th scope="col">Name</th><th scope="col">Author</th></tr></thead>
      <tbody>
        <tr><td><a href="/reading/dune/" class="internal-link">Dune</a></td><td>Frank Herbert</td></tr>
      </tbody>
      <tfoot><tr><td>Count 1</td><td></td></tr></tfoot>
    </table>
  </section>
</div>
```

- **BASE-36** `data-base-src` is the URL of the base page for a base embed with a base page. Else the element has no `data-base-src`. A base block has no `data-base-src`.
- **BASE-37** The `id` of a view is `base-<n>-<view slug>`. `<n>` is the number of the base in the page, from 1. The view heading is not in the table of contents (EMB-6).
- **BASE-38** Base embeds obey EMB-7. A base output does not contain a different base. (A cell can show a link to a base file, but not an embed.)
- **BASE-39** The search index does not contain the base output (SRCH-1). The plain text for `description` (FEED-4) does not contain the base output.

#### 12.8.6 Base pages

- **BASE-40** A base page has the URL of the base file with the slug rules (URL-1). The slug step 1 also removes `.base`. Example: `Reading/Books.base` gets `/reading/books/`. A URL conflict with a note obeys URL-5.
- **BASE-41** semiotics renders the theme template `base-page` for a base page. `.Page.Kind` is `base`. `.Page.Title` is the file name without `.base`. `.Page.Content` is the base output with all views. If the theme has no `base-page` template, semiotics uses the built-in template.
- **BASE-42** A base page is in the sitemap and in the folder page of its folder. It is not in the feed, the graph, or the search index.

#### 12.8.7 Privacy risks

This table connects each known privacy risk of bases to the requirements that prevent it.

| ID | Risk | Requirements |
| --- | --- | --- |
| BP-1 | A link or an embed in a published note publishes the raw base file. | BASE-1, BASE-2, BASE-3 |
| BP-2 | `publish.attachments: all` publishes base files that no note uses. | BASE-1 |
| BP-3 | The filters show the names of private folders, tags, notes, and properties. | BASE-2 |
| BP-4 | A base block shows its YAML source as code, also with `unsupported_blocks: hide`. | BASE-2, BASE-5 |
| BP-5 | A base has no warning, so the owner does not see that its source is public. | BASE-5, BASE-23, BASE-24, BASE-27 |
| BP-6 | The query reads notes that are not published. | BASE-6, BASE-7 |
| BP-7 | A count, a group name, a summary, or "No results" tells that a private note exists. | BASE-6, BASE-33 |
| BP-8 | `file()`, `link()`, `file.backlinks`, `file.hasLink()`, or `this` reads a note that is not published. | BASE-9, BASE-10, BASE-11, BASE-18 |
| BP-9 | An incremental build keeps base output with data of a note that is now private. | INC-11, INC-12 |
| BP-10 | `file.properties` or a column shows frontmatter that the owner keeps only for Obsidian. | BASE-12, BASE-13 |
| BP-11 | A client-side query data set sends all properties of all notes to each visitor. | BASE-14 |
| BP-12 | An error message shows the formula or a value of a different note. | BASE-23, BASE-24 |
| BP-13 | A map view shows locations, and its map tiles send the IP address of each visitor to a third party. | BASE-27, BASE-43, decision D24 |
| BP-14 | File system times show the clone time, not the note dates. | BASE-12 |

BP-1 to BP-6 and BP-9 come from a review of `main` at commit `26b1581` on 2026-12-23. That review found that the current code publishes the raw file (BP-1, BP-2) and shows a base block as code (BP-4), with no warning (BP-5).

Images from other hosts are not a new risk. A cell or a card can show an image from a URL, the same as a Markdown image (EMB-9). The browser of the visitor then sends a request to that host.


#### 12.8.8 Later layouts

The `map` layout is for a later version (decision D24). The work of v1.4 must not make it more difficult to add.

- **BASE-43** The v1.4 design must obey these rules, so that a later version can add the `map` layout and other layouts without a change that is not compatible (section 18.3):
  - semiotics selects the code for a layout from the `type` of the view, through one interface for all layouts. An unsupported layout uses the same interface, and gives the output of BASE-27.
  - The parser must accept the keys of each view, also of an unsupported layout, without an error. Unknown view keys are not a `W-BASE` problem. semiotics keeps them in the parsed view for the layout code.
  - The query data (section 12.8.2) must keep the property types of Obsidian, also for numbers, lists, and links that a layout does not show in v1.4. A map needs coordinates from properties, for example a list of two numbers.
  - The HTML output of an unsupported view (BASE-27) must be a `<section class="base-view">` with `data-base-layout`, as for the other layouts (BASE-37). Then a theme can style it now, and a later layout can replace it with no change to the view `id`.
  - semiotics must not reserve the `bases` key names `map`, `tiles`, or `layouts` for a different use. A later version can use them for the map settings, for example a tile host that the owner configures.
  - The query data and the base output must not contain coordinates for a view that semiotics does not render (BASE-14). A later map layout must have its own privacy requirements for locations and for the tile host (BP-13) before it is added.

---

## 13. Themes

### 13.1 Theme location

- **THM-1** `SEMIOTICS_THEME_PATH` or `theme.path` sets the theme folder. A relative path is in the repository, at the commit of the build. An absolute path is a container path. If neither has a value, semiotics uses the built-in theme.
- **THM-2** A theme overrides the built-in theme file by file. If a theme does not have a template or a static file, semiotics uses the file from the built-in theme. A small theme can thus change one CSS file only.
- **THM-3** If the theme path does not exist, the build fails with the error `E-THEME`.

### 13.2 Theme folder layout

```text
my-theme/
├── theme.yml               Theme metadata. Optional.
├── templates/
│   ├── base.html           Page frame: <html>, <head>, header, footer.
│   ├── note.html           Note page.
│   ├── home.html           Home page. Optional: note.html is the fallback.
│   ├── folder.html         Folder page.
│   ├── tag.html            One tag.
│   ├── tags.html           All tags.
│   ├── 404.html            Page not found.
│   ├── graph.html          Global graph page. Optional: the built-in template is the fallback.
│   ├── base-page.html      Base page. Optional: the built-in template is the fallback. Added in v1.4.
│   └── partials/           Shared parts, for example nav.html.
└── static/                 Files that semiotics copies to /_theme/.
    ├── css/
    ├── js/
    └── fonts/
```

Example `theme.yml`:

```yaml
name: my-theme
version: 1.0.0
semiotics: ">=1.0.0 <2.0.0"     # Compatible semiotics versions.
csp: "default-src 'self'; img-src 'self' data: https:; style-src 'self'; script-src 'self'"
params:                          # Defaults for .Site.Params.
  accent: "#5b6cff"
```

- **THM-4** If the semiotics version is not in the `semiotics` range of `theme.yml`, the build fails with the error `E-THEME`.

### 13.3 Template language

- **THM-5** Templates use the Go `html/template` syntax (decision D1). This syntax escapes values for the HTML context. A template cannot read files, run commands, or use the network.
- **THM-6** Each page template defines the block `main`. `base.html` includes it with `{{ template "main" . }}`. `base.html` can define more blocks with default content, for example `{{ block "head" . }}{{ end }}`.
- **THM-7** All files in `templates/partials/` are available to all templates. Example: `{{ template "partials/nav.html" . }}`.

### 13.4 Template data

The root value of each template has two fields: `.Site` and `.Page`.

**`.Site`**

| Field | Type | Description |
| --- | --- | --- |
| `Title` | string | `site.title`. If it is empty, the domain. |
| `Description` | string | `site.description`. |
| `Language` | string | `site.language`. |
| `Author` | string | `site.author`. |
| `BaseURL` | string | `<scheme>://<domain>` |
| `Home` | Page | Home page. |
| `Root` | Folder | Folder tree of the content root. |
| `Tags` | []Tag | All tags, sorted by name. |
| `Recent` | []Page | The 10 notes with the newest `updated` date. |
| `Params` | map | `theme.yml` params, with `theme.params` values over them. |
| `Features` | map of bool | Values of `features`. |
| `CustomCSS` | string | URL of the custom CSS file, or empty. |
| `GraphURL`, `GraphDataURL` | string | URL of the global graph page and of `graph.json`. Empty with `features.graph: false`. Added in v1.2. |
| `GraphDepth` | int | `graph.depth`. Added in v1.2. |
| `Build` | Build | `.ID`, `.Commit` (full SHA), `.Time`, `.Version` (semiotics version). |

**`.Page`**

| Field | Type | Description |
| --- | --- | --- |
| `Kind` | string | `home`, `note`, `folder`, `tag`, `tags`, `graph`, `base`, or `404`. `base` is added in v1.4. |
| `Title` | string | Page title. |
| `URL` | string | Path, for example `/projects/my-note/`. |
| `Permalink` | string | Absolute URL. |
| `Description` | string | `description` property. |
| `Content` | HTML | Rendered body. |
| `TOC` | []Heading | Each item has `.Level`, `.Text`, and `.ID`. |
| `Tags` | []Tag | Tags of the note. |
| `Backlinks` | []Page | Refer to PAGE-1. |
| `Outlinks` | []Page | The published notes that the note links to or embeds. Each note occurs one time. Sorted by title. Added in v1.2. |
| `Created`, `Updated` | Time | The zero value if not known. Use `.IsZero`. |
| `Folder` | Folder | For a folder page: the folder. For a note: the folder that contains it. |
| `Tag` | Tag | For a tag page: the tag. Else empty. |
| `Breadcrumbs` | []Link | Each item has `.Title` and `.URL`. |
| `SourcePath` | string | Repository path of the note. |
| `CSSClasses` | []string | `cssclasses` property. |
| `Image` | string | Absolute URL of the Open Graph image, or empty. |
| `NoIndex` | bool | Refer to SEO-3. |
| `HasMath`, `HasMermaid` | bool | Refer to MERM-2. |
| `HasBases` | bool | `true` if the content contains a base output. The theme loads the view tab script only for these pages. Added in v1.4. |
| `WordCount`, `ReadingMinutes` | int | Refer to PAGE-4. |
| `Params` | map | All frontmatter values. |

**`Folder`**: `.Title`, `.URL`, `.Path`, `.Notes` ([]Page, sorted by FOLD-3), `.Folders` ([]Folder, sorted), `.Index` (the folder note Page, or nil), `.Parent`.

**`Tag`**: `.Name` (full name, for example `a/b`), `.Title` (spelling for display), `.URL`, `.Pages` ([]Page, with notes of tags below this tag), `.Children` ([]Tag), `.Count`.

- **THM-8** The template data and the template functions are a public interface. A change that removes or renames a field or a function needs a new major version of semiotics (section 18.3).

### 13.5 Template functions

| Function | Result |
| --- | --- |
| `asset "css/main.css"` | URL of a theme static file, with the content hash (THM-9). |
| `absURL "/a/"` | Absolute URL. |
| `date "2 January 2006" t` | Formatted time, in `site.timezone`. Uses the Go layout syntax. |
| `iso8601 t` | RFC 3339 text. |
| `json v` | JSON text. |
| `default fallback v` | `v`, or `fallback` if `v` is empty. |
| `first n list` | The first `n` items. |
| `sortBy "Field" list` | The list, sorted by the field. |
| `reverse list` | The list in the opposite order. |
| `pageByPath "Projects/A.md"` | The page of the note, or nil if the note is not published. |
| `plainify html` | Text without HTML tags. |
| `truncate n text` | Text with at most `n` characters. |

### 13.6 Static files

- **THM-9** semiotics copies `static/` to `/_theme/` and adds a content hash to each file name. Example: `css/main.css` becomes `/_theme/css/main.3f9a1c2e.css`. The `asset` function gives the URL with the hash.
- **THM-10** semiotics changes relative `url(...)` references in CSS files to the file names with the hash.
- **THM-11** semiotics copies the `theme.custom_css` file to `/_theme/custom.<hash>.css`. `.Site.CustomCSS` gives its URL.

### 13.7 Built-in theme

- **DEF-1** The layout works from 320 px to 2560 px wide.
- **DEF-2** The theme has a light and a dark color scheme. The default follows `prefers-color-scheme`. A control lets the visitor change the scheme. The browser keeps the choice in `localStorage`.
- **DEF-3** The theme obeys WCAG 2.2 level AA. All controls work with a keyboard. The page has a "Skip to content" link and the landmarks `header`, `nav`, `main`, and `footer`.
- **DEF-4** Pages are readable when JavaScript is off. Search, the color scheme control, math, and diagrams need JavaScript.
- **DEF-5** The theme sends no requests to other hosts. Fonts, scripts, and styles are local files.
- **DEF-6** For a note with only text, one page load transfers at most 100 KB of HTML, CSS, and JavaScript after compression.
- **DEF-7** A note page has these parts:
  - A header with the site title and the search box.
  - Side navigation with the folder tree. The tree opens only the folders on the path of the page. It shows at most 50 notes of a folder, the current note, and a link to the folder page. (Reason: the size of each page must not increase with the number of notes in the vault.)
  - The note content.
  - A table of contents, on wide screens.
  - Tags, backlinks, and dates.
  - A footer.
- **DEF-8** The theme has styles for all callout types, tags, task states, highlights, code highlight, tables, footnotes, and embeds.
- **DEF-9** The theme has a print style sheet. Printed pages show the content at full width, without navigation.
- **DEF-10** The theme writes the canonical link, the Open Graph tags, and the feed link in `<head>`.

### 13.8 Theme errors

- **THM-12** A template parse error or a template run error fails the build with the error `E-THEME`. The error gives the template file, the line, and the page that semiotics rendered at that time.

---

## 14. Build

### 14.1 Build key

The build key is a hash of these items:

- The commit SHA.
- The hash of all theme files, if the theme is outside the repository.
- The configuration values from environment variables that change the output.
- The semiotics version.

- **BLD-1** semiotics must start a build only if the build key changed, or if there is no live build. `SIGHUP` is an exception (TRIG-4).

The poll timer thus also finds changes in a theme on a mounted volume.

### 14.2 Build steps

1. Make a temporary folder `/data/builds/.tmp-<build-id>/`.
2. Read `semiotics.yml`.
3. List the files in the content root. Apply the exclusions (section 9.1 and `publish.exclude`).
4. Read the frontmatter of each note. Apply the publish rules (section 9.2).
5. Make the link index: paths, names, aliases, heading IDs, and block IDs.
6. Read the dates from the Git history (section 9.5).
7. Find the attachments that the published notes use. Get the Git LFS objects of the published files (section 7.5). (Reason: the render reads image sizes from the files, EMB-3.)
8. Render the body of each published note to HTML. Resolve all links and embeds. Evaluate the bases (section 12.8). For an incremental build, use the render cache (section 14.7). The bases need the links and the backlinks of all notes (BASE-10, BASE-11). Thus semiotics finds the links of all published notes before it evaluates a base.
9. Calculate backlinks, tags, and the folder tree.
10. Load the theme. Render all pages.
11. Copy the published attachments and the theme static files. If an attachment has the same content as in the live build, make a hard link to the file of the live build.
12. Write the feed, the sitemap, the robots file, the search index, the graph data, the redirect table, and the 404 page.
13. For each text file larger than 1 KiB, write a gzip copy and a Brotli copy.
14. Write `manifest.json`.
15. Rename the temporary folder to `/data/builds/<build-id>/`.
16. Make the new build output live (section 14.4).
17. Delete the oldest build outputs. Keep `SEMIOTICS_BUILD_RETENTION` build outputs.

Steps 7, 8, and 10 can run in parallel for different files.

### 14.3 Build output layout

```text
/data/builds/<build-id>/
├── manifest.json     Build ID, build key, commit, time, counts, warnings, redirect table.
└── site/             Files that the HTTP server serves.
```

- **BLD-2** The HTTP server serves only files in `site/`. `manifest.json` can contain paths of notes that are not published, so it is never served.

### 14.4 Live build switch

- **BLD-3** The switch to a new live build is atomic. A request uses one build output from start to end. A request never gets a file from a build that is not complete.
- **BLD-4** semiotics replaces `/data/builds/current` with an atomic rename of a new symbolic link. At start, semiotics serves `current` if it exists and its `manifest.json` is valid.
- **BLD-5** When a new build becomes live, semiotics must keep the previous build output for at least 60 s.
- **BLD-6** If a file in `/_theme/` is not in the live build, semiotics looks for it in the other build outputs that it keeps. (Reason: a page from the previous build can still ask for the previous CSS file.)

### 14.5 Errors and warnings

An error stops the build. The live build does not change. A warning does not stop the build.

| Code | Level | Cause |
| --- | --- | --- |
| `E-CONFIG` | Error | `semiotics.yml` is not valid (CFG-4). |
| `E-THEME` | Error | The theme path does not exist, the theme version is not compatible, or a template has an error. |
| `E-HOME` | Error | The configured home note does not exist or is not published (HOME-2). |
| `E-ROUTE` | Error | A file has a reserved URL (URL-4). |
| `E-CONTENT-ROOT` | Error | The content root does not exist. |
| `E-IO` | Error | A file system error, for example a full disk. |
| `E-LFS` | Error | semiotics cannot get Git LFS objects from the LFS server (LFS-10). |
| `W-LINK-UNRESOLVED` | Warning | A link goes to a file that does not exist. |
| `W-LINK-AMBIGUOUS` | Warning | A link agrees with more than one file. |
| `W-LINK-FRAGMENT` | Warning | The heading or the block of a link does not exist. |
| `W-FRONTMATTER` | Warning | The frontmatter is not valid YAML. The note is not published. |
| `W-PROPERTY` | Warning | A property has an incorrect type. |
| `W-SLUG-COLLISION` | Warning | Two files have the same URL. |
| `W-EMBED-LIMIT` | Warning | An embed is too deep, or is in a cycle. |
| `W-UNSUPPORTED` | Warning | Unsupported block, embed, or base view. |
| `W-BASE` | Warning | A base is not valid, goes above a limit, or has a formula error (BASE-23 to BASE-25). |
| `W-LFS` | Warning | A file is a Git LFS pointer, and semiotics cannot publish its object (SYNC-9, LFS-7, LFS-10, LFS-11). |
| `W-SUBMODULE` | Warning | The repository has a submodule. |
| `W-FILE-SIZE` | Warning | A file is larger than the limit. |
| `W-SYMLINK` | Warning | semiotics skipped a symbolic link. |
| `W-CONFIG-KEY` | Warning | `semiotics.yml` has an unknown key. |

- **BLD-7** With `SEMIOTICS_STRICT=true`, a warning fails the build.
- **BLD-8** Each error and each warning has a code, the repository path, the line number if known, and a message.
- **BLD-9** If a build fails, semiotics deletes its temporary folder. At start, semiotics deletes all `.tmp-*` folders.

### 14.6 Limits

| Item | Limit |
| --- | --- |
| Size of one note | 5 MiB |
| Size of one attachment | 100 MiB |
| Size of one frontmatter block | 64 KiB |
| Embed depth | 5 |
| YAML alias expansion | Limited, to stop "billion laughs" input |
| Size of one base file or base block | 256 KiB |
| Base outputs in one page | 20 |
| Length of one base expression | 4 KiB |
| Evaluation steps for one base | 10,000,000 |
| Rows in one view | `limit`, or `bases.max_rows` (BASE-29) |

A file that is larger than its limit is not published. semiotics writes the warning `W-FILE-SIZE`.

### 14.7 Incremental builds

An incremental build uses the results of the previous build for the parts that did not change. It is faster, and it makes the same output as a full build.

- **INC-1** The `site/` folder of an incremental build must be equal, byte for byte, to the `site/` folder of a full build of the same commit, theme, and configuration. (Reason: an incremental build must never show old content.) The only exceptions are values that come from the build time, for example the `updated` value of a feed without dates, and the values of `now()` and `today()` in a base (BASE-19).
- **INC-2** semiotics keeps a render cache in `/data/cache/render/`. An entry holds the HTML of one note body, and a record of each lookup that the render did. A lookup is a link resolution, an embed, a heading ID, a block ID, an image size, or a tag URL.
- **INC-3** semiotics can use a cache entry for a note only if these items did not change:
  - The content of the note.
  - The result of each lookup in the record, with the new link index.
  - The content of each note and attachment that the note embeds, at all depths.
  - The cache key: the semiotics version, the `markdown`, `urls`, and `bases` keys of `semiotics.yml`, `features.math`, `features.mermaid`, `features.bases`, and the environment variables that change the output.
  If one item changed, semiotics renders the note again.
- **INC-4** semiotics renders all page templates for each build. (Reason: a change to one note can change the navigation, the backlinks, and the tag lists of many pages.)
- **INC-5** If an output file has the same content as the file in the live build, semiotics makes a hard link to the file of the live build. It also makes hard links to the compressed copies, and does not compress the file again.
- **INC-6** semiotics should read only the new commits for the dates (section 9.5), if the new tip comes after the previous tip in the history. If not (for example after a force-push), it reads the full history again.
- **INC-7** These events start a full build: the first build, `SEMIOTICS_INCREMENTAL=false`, a `SIGHUP` trigger (TRIG-4), a cache key that changed, and a cache that semiotics cannot read. For a cache entry that semiotics cannot read, semiotics deletes the entry, renders the note again, and writes a log line at level `warn`.
- **INC-8** After each successful build, semiotics deletes the cache entries that the build did not use.
- **INC-9** `preview` keeps the render cache in memory, with the same rules. `build` and `check` always make a full build.
- **INC-10** The status endpoint and the log line at the end of a build give the build type (`full` or `incremental`), and the number of notes that semiotics rendered and that it took from the cache.
- **INC-11** If a note contains a base output, directly or through an embed at any depth, its cache entry also depends on the query data hash. The query data hash is a hash of the content of each base source of the note, and of the query data (section 12.8.2) of all published notes: the list of published notes, and for each note the path, the URL, the title, the frontmatter, the tags, the links, the embeds, the backlinks, the dates, and the size. If the hash changed, semiotics renders the note again. (Reason: a change to one note can change each base. A note that is no longer published must leave all bases at once, BP-9.)
- **INC-12** semiotics renders a note again on each build if a base in it uses `now()` or `today()`.

---

## 15. HTTP server

### 15.1 Listen and TLS

- **HTTP-1** semiotics listens for HTTP on port `SEMIOTICS_PORT` on all IPv4 and IPv6 addresses of the container.
- **HTTP-2** semiotics makes all absolute URLs from `SEMIOTICS_SITE_SCHEME` and `SEMIOTICS_DOMAIN`, not from request headers. It thus works behind a reverse proxy without special configuration.

| TLS mode | Function |
| --- | --- |
| `off` (default) | semiotics serves only HTTP. Put a reverse proxy in front of it for TLS, for example Caddy, Traefik, or nginx. |
| `acme` | semiotics gets a certificate for `SEMIOTICS_DOMAIN` from Let's Encrypt. It serves HTTPS on port 8443 and HTTP on port 8080. HTTP requests get a `308` redirect to HTTPS, except ACME challenges and the health checks. Map host port 80 to 8080 and host port 443 to 8443. |

TLS mode `acme` has these requirements:

- **TLS-1** semiotics gets the certificate from the ACME server at `SEMIOTICS_ACME_DIRECTORY`. It accepts the terms of service of the ACME server. It keeps the account key and the certificates in `/data/acme/`. It renews the certificate automatically, 30 days before the certificate expires.
- **TLS-2** semiotics serves HTTPS on `SEMIOTICS_TLS_PORT` and HTTP on `SEMIOTICS_PORT`, on all addresses (HTTP-1). HTTPS supports TLS 1.2, TLS 1.3, and HTTP/2.
- **TLS-3** An HTTP request gets a `308` redirect to `https://<SEMIOTICS_DOMAIN><path>`, with the query. These requests are the exceptions: ACME `http-01` challenges (`/.well-known/acme-challenge/`), `/_semiotics/health`, and `/_semiotics/ready`. (Reason: the container health check uses HTTP.)
- **TLS-4** semiotics answers the challenge types `http-01` (on the HTTP port) and `tls-alpn-01` (on the HTTPS port). The ACME server must reach the host ports 80 and 443.
- **TLS-5** semiotics has a certificate only for `SEMIOTICS_DOMAIN`. A TLS handshake for a different server name, or without a server name, fails. semiotics does not ask the ACME server for other names.
- **TLS-6** semiotics asks for the certificate at the start, before the first visitor. After a failed request, semiotics does not send a new request for 1 min. The time doubles after each failure, to a maximum of 1 h. A successful request resets the time. (Reason: an ACME server limits the number of failed requests.)
- **TLS-7** The status endpoint shows the state of the certificate (section 15.4). semiotics writes a log line with the component `tls` for each new certificate and for each failed request.

> **Note:** Before you use the Let's Encrypt production server, make sure that the DNS record of the domain points to the server, and that the host ports 80 and 443 are open. For tests, set `SEMIOTICS_ACME_DIRECTORY` to the staging server `https://acme-staging-v02.api.letsencrypt.org/directory`.

### 15.2 Requests

- **HTTP-3** `GET` and `HEAD` are the methods for content. `POST` is the method for the webhook only. Other methods get `405`.
- **HTTP-4** semiotics cleans the request path. A path with a `..` segment or a NUL byte gets `400`. semiotics never shows a folder list.
- **HTTP-5** semiotics supports range requests (`Range` header) for attachments. Visitors can then seek in audio and video.
- **HTTP-6** If the client accepts `br` or `gzip`, and a compressed copy exists, semiotics sends the compressed copy. `br` has priority. The response has `Content-Encoding` and `Vary: Accept-Encoding`.
- **HTTP-7** Each file response has an `ETag` from the content hash. semiotics answers conditional requests with `304`.
- **HTTP-8** If there is no live build, content routes get `503` with a short HTML page and `Retry-After: 10`.

### 15.3 Response headers

| Resource | `Cache-Control` |
| --- | --- |
| HTML pages, feed, sitemap, robots file, search index | `no-cache` |
| Files in `/_theme/` | `public, max-age=31536000, immutable` |
| Attachments | `public, max-age=3600` |
| `/_semiotics/health`, `ready`, `status`, `webhook` | `no-store` |

| Header | Value |
| --- | --- |
| `X-Content-Type-Options` | `nosniff` |
| `Referrer-Policy` | `strict-origin-when-cross-origin` |
| `X-Frame-Options` | `SAMEORIGIN` |
| `Content-Security-Policy` | `SEMIOTICS_CSP`. If it has no value, the `csp` value of the theme. |
| `Strict-Transport-Security` | `max-age=31536000`. Only for HTTPS responses in TLS mode `acme`. |

- **HTTP-9** SVG attachments also get `Content-Security-Policy: script-src 'none'`. (Reason: an SVG file can contain scripts.)

The CSP of the built-in theme is:

```text
default-src 'self'; img-src 'self' data: https:; media-src 'self' https:;
style-src 'self' 'unsafe-inline'; script-src 'self'; frame-src 'self' https:;
object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'
```

KaTeX and Mermaid need `'unsafe-inline'` in `style-src`. If your notes contain inline `<script>` elements, change `SEMIOTICS_CSP`.

### 15.4 System endpoints

| Endpoint | Response |
| --- | --- |
| `GET /_semiotics/health` | `200` with the text `ok` while the process runs. |
| `GET /_semiotics/ready` | `200` if there is a live build. `503` if not. |
| `GET /_semiotics/status` | `200` with JSON if the request has `Authorization: Bearer <SEMIOTICS_ADMIN_TOKEN>`. `401` for a wrong token. `404` if the admin token is not set. |

- **STAT-1** semiotics must compare the admin token in constant time.

Example status response:

```json
{
  "version": "1.0.0",
  "state": "idle",
  "pending": false,
  "live_build": {
    "id": "20261219T212200Z-3f9a1c2e7b40",
    "commit": "3f9a1c2e7b40d1e5a9c08f7b6e2d4c1a0b9e8f7d",
    "time": "2026-12-19T21:22:00Z",
    "notes": 412,
    "attachments": 96,
    "warnings": 3
  },
  "last_sync": { "time": "2026-12-19T21:21:58Z", "result": "ok" },
  "last_build": {
    "time": "2026-12-19T21:22:00Z",
    "result": "ok",
    "errors": [],
    "type": "incremental",
    "notes_rendered": 3,
    "notes_cached": 409,
    "lfs_objects_downloaded": 2,
    "warnings": [
      { "code": "W-LINK-UNRESOLVED", "path": "Projects/Ideas.md", "line": 14, "message": "no file for [[Roadmap]]" }
    ]
  },
  "tls": {
    "mode": "acme",
    "domain": "notes.example.com",
    "not_after": "2027-03-19T21:20:00Z"
  }
}
```

The `tls` object is only in TLS mode `acme`. `not_after` is the expiry time of the certificate. If the last certificate request failed, `last_error` gives the cause.

---

## 16. Operations

### 16.1 Container image

- **OPS-1** The image is `ghcr.io/loganrf/semiotics` (decision D10). The tags are `X.Y.Z`, `X.Y`, `X`, and `latest`. The platforms are `linux/amd64` and `linux/arm64`.
- **OPS-2** The process runs as the user ID 65532 and the group ID 65532. It does not run as root.
- **OPS-3** The container must work with a read-only root file system (`--read-only`), with writable `/data` and `/tmp`, and without Linux capabilities (`--cap-drop ALL`).
- **OPS-4** The image should not contain a shell or a package manager.
- **OPS-5** The image has `EXPOSE 8080 8443` and a `HEALTHCHECK` that runs `semiotics healthcheck`. Port 8443 is only for TLS mode `acme`.
- **OPS-6** semiotics sends no telemetry. It connects only to the Git host and, in TLS mode `acme`, to the ACME server.

The user ID 65532 must be able to write to `/data`. A new named Docker volume gets the correct owner from the image. For a bind mount, run `sudo chown -R 65532:65532 <host folder>`. The SSH key file must also be readable by user ID 65532. `SEMIOTICS_SSH_KEY` (section 6.3.1) does not have this condition.

### 16.2 Signals

| Signal | Function |
| --- | --- |
| `SIGTERM`, `SIGINT` | Stop with no data loss. semiotics stops new connections, completes open requests for at most 10 s, stops the current job, and exits with code 0. |
| `SIGHUP` | Start a sync and a build (TRIG-4). |

### 16.3 Volume and restart behavior

- **OPS-7** At start, if `/data/builds/current` is valid, semiotics serves it at once. It then does the start trigger. A Git host that is not available does not stop the site.

### 16.4 Logs

- **LOG-1** semiotics writes logs to standard output, with one event on each line.
- **LOG-2** Each line has these items:
  - The time (RFC 3339, UTC).
  - The level.
  - The component: `config`, `sync`, `lfs`, `build`, `http`, `webhook`, or `tls`.
  - A message.
  - Event fields, for example `build_id`, `commit`, `duration_ms`, `path`, and `code`.
- **LOG-3** semiotics writes a line at the start and at the end of each sync and each build. The line at the end gives the result and the duration. semiotics writes one line for each warning.
- **LOG-4** semiotics removes credentials from URLs before it writes them to the log.
- **LOG-5** With `SEMIOTICS_ACCESS_LOG=true`, semiotics writes one line for each request: method, path, status, bytes, duration, and client address.

Text format example:

```text
2026-12-19T21:22:00Z INFO build complete build_id=20261219T212200Z-3f9a1c2e7b40 notes=412 warnings=3 duration_ms=4210
2026-12-19T21:22:00Z WARN build W-LINK-UNRESOLVED path=Projects/Ideas.md line=14 msg="no file for [[Roadmap]]"
```

### 16.5 Command-line interface

| Command | Function |
| --- | --- |
| `semiotics serve` | Default command of the image. Runs the full service. |
| `semiotics build --source <dir> --out <dir> [--domain <d>] [--strict]` | Makes one build from a local folder. No Git remote, no server. Writes `site/` and `manifest.json` into `--out`. |
| `semiotics check --source <dir> [--strict]` | Does a build without output files. Writes all warnings and errors. |
| `semiotics preview --source <dir> [--port <p>] [--host <addr>]` | Serves a local folder. Makes a new build when a file changes (section 16.6). |
| `semiotics healthcheck` | Exits with 0 if `/_semiotics/health` returns `200`. |
| `semiotics version` | Writes the version. |

`build`, `check`, and `preview` read `semiotics.yml` from the source folder, and the environment variables. The default for `--domain` is `localhost`.

| Exit code | Meaning |
| --- | --- |
| 0 | Success. |
| 1 | Build errors, or warnings with `--strict`. |
| 2 | Configuration error or usage error. |

To check notes in CI before a merge, use `semiotics check` (section 19.7).

### 16.6 Preview

`semiotics preview` shows the site while you write. It uses the same publish rules, the same theme, and the same build as `serve`. It needs no Git remote and no volume.

- **PREV-1** `preview` makes a build at the start. Then it scans the source folder and the theme folder each 1 s. A change of a file name, a file size, or a modification time starts a new build. In the source folder, `preview` does not scan files and folders with a name that starts with `.` (section 9.1). (Reason: Obsidian writes `.obsidian/workspace.json` frequently.)
- **PREV-2** If a build fails, the previous build stays in the preview. `preview` writes the errors to the log, and the open pages show the errors.
- **PREV-3** `preview` adds the script `/_semiotics/preview.js` before `</body>` of each HTML page. When a new build becomes live, the page loads again. The script obeys the CSP of the built-in theme.
- **PREV-4** `preview` listens on `127.0.0.1` by default, because a preview can show drafts. `--host` sets a different address. In a container, use `--host 0.0.0.0`. The default port is `SEMIOTICS_PORT`.
- **PREV-5** Absolute URLs (for example in the feed) use `http://localhost:<port>`, unless `SEMIOTICS_DOMAIN` has a value.
- **PREV-6** `preview` writes its build outputs to a temporary folder in `/tmp`, and deletes the folder when it stops. It never writes to the source folder. It does not write compressed copies.
- **PREV-7** `preview` stops with exit code 0 at `SIGINT` or `SIGTERM`. If it cannot listen on the address, it stops with exit code 2.

---

## 17. Security

### 17.1 Trust model

| Actor | Trust |
| --- | --- |
| Owner, and each person with push access to the repository | Trusted. Notes can contain HTML and scripts. |
| Theme author | Trusted. Templates control all HTML output. |
| Git host | Trusted for content, after the host key check or the TLS check. |
| Webhook caller | Not trusted until semiotics verifies the request. |
| Visitor | Not trusted. |
| Network | Not trusted. |

Give push access to the repository only to people that you trust with the site.

### 17.2 Requirements

- **SEC-1** The HTTP server must serve only the build output (`site/`) and the endpoints in section 11.2. It must never serve the working tree, `/data/state`, `manifest.json`, or secrets.
- **SEC-2** semiotics must not follow symbolic links in the repository. It skips them and writes the warning `W-SYMLINK`. (Reason: a symbolic link can point to a container file, for example a secret.)
- **SEC-3** A link, an embed, a `permalink`, or a relative theme path must not resolve to a location outside its root (LINK-5). For the theme, the root is the repository.
- **SEC-4** No code from the repository runs during a sync or a build (SYNC-7). Templates cannot read files, run commands, or use the network (THM-5).
- **SEC-5** The webhook obeys HOOK-1 to HOOK-7.
- **SEC-6** Secrets obey CFG-2 and LOG-4.
- **SEC-7** The YAML parser must limit alias expansion and document size (section 14.6).
- **SEC-8** Private content obeys PUB-5, PUB-6, LINK-6, EMB-8, TAG-4, BLD-2, and the base requirements BASE-1 to BASE-3, BASE-6 to BASE-14, BASE-23, and INC-11. Section 12.8.7 lists the privacy risks of bases.
- **SEC-9** The process obeys OPS-2 and OPS-3.
- **SEC-10** Release images should have a Sigstore signature and an SBOM. The release workflow signs the digest of each image index with a keyless Sigstore signature (the identity is the release workflow of the repository). Each image index has an SPDX SBOM and a SLSA provenance attestation for each platform. Section 19.10 shows how to verify them.
- **SEC-11** A base expression is data, not code. The base evaluator must not read files, run commands, or use the network. It reads only the query data (section 12.8.2). It obeys the limits of section 14.6.

---

## 18. Non-functional requirements

### 18.1 Performance

The reference host has 2 vCPU, 2 GB RAM, and an SSD.

| Measure | Target |
| --- | --- |
| Build of 1,000 notes and 500 images (500 MB total), after the first clone | 10 s or less |
| Build of 10,000 notes | 60 s or less |
| Peak memory for 10,000 notes | 1 GiB or less |
| Memory when idle | 50 MiB or less |
| Time from push to live, with a webhook, 1,000 notes | 20 s or less |
| Response time for a page on a local network, 95th percentile | 5 ms or less |
| Time from start to ready, with a valid `/data/builds/current` | 2 s or less |
| Incremental build of 10,000 notes after a change to one note | 10 s or less |
| `preview` build of 1,000 notes after a change to one note | 1 s or less |
| Time that bases add to a full build of 10,000 notes with 20 bases of 3 views each | 5 s or less |
| Compressed image size | 60 MB or less |

### 18.2 Compatibility

- Obsidian syntax: Obsidian Flavored Markdown, as the Obsidian Help documents it for Obsidian 1.x.
- Git hosts: each host that supports Git over SSH or HTTPS (smart protocol).
- Browsers for the built-in theme: the current and the previous major version of Chrome, Edge, Firefox, and Safari.
- Container runtimes: Docker Engine 20.10 or later, Podman 4 or later.

### 18.3 Version numbers

semiotics uses Semantic Versioning 2.0.0. The public interface is:

- The environment variables.
- The `semiotics.yml` keys.
- The URL rules (section 11).
- The template data and the template functions.
- The command-line interface.

A change that is not compatible with one of these items needs a new major version. A change to the URL rules breaks links, so it is not compatible.

---

## 19. Examples

### 19.1 Docker run, SSH, behind a reverse proxy

```sh
docker run -d --name semiotics --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v semiotics-data:/data \
  -v /srv/semiotics/deploy_key:/run/secrets/semiotics_ssh_key:ro \
  -v /srv/semiotics/webhook_secret:/run/secrets/webhook_secret:ro \
  -e SEMIOTICS_DOMAIN=notes.example.com \
  -e SEMIOTICS_REPO_URL=git@github.com:example/notes.git \
  -e SEMIOTICS_HOME_NOTE=Home.md \
  -e SEMIOTICS_WEBHOOK_SECRET_FILE=/run/secrets/webhook_secret \
  ghcr.io/loganrf/semiotics:1
```

### 19.2 Docker Compose with Caddy for TLS

`compose.yaml`:

```yaml
services:
  semiotics:
    image: ghcr.io/loganrf/semiotics:1
    restart: unless-stopped
    environment:
      SEMIOTICS_DOMAIN: notes.example.com
      SEMIOTICS_REPO_URL: git@github.com:example/notes.git
      SEMIOTICS_HOME_NOTE: Home.md
      SEMIOTICS_THEME_PATH: _theme
      SEMIOTICS_WEBHOOK_SECRET_FILE: /run/secrets/webhook_secret
    secrets:
      - semiotics_ssh_key
      - webhook_secret
    volumes:
      - semiotics-data:/data
    read_only: true
    tmpfs: [/tmp]
    cap_drop: [ALL]

  caddy:
    image: caddy:2
    restart: unless-stopped
    ports: ["80:80", "443:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy-data:/data

secrets:
  semiotics_ssh_key:
    file: ./secrets/deploy_key
  webhook_secret:
    file: ./secrets/webhook_secret

volumes:
  semiotics-data:
  caddy-data:
```

`Caddyfile`:

```text
notes.example.com {
    reverse_proxy semiotics:8080
}
```

### 19.3 Make a deploy key and a webhook on GitHub

1. Make a key pair:
   `ssh-keygen -t ed25519 -N "" -C semiotics -f ./secrets/deploy_key`
2. Make a webhook secret:
   `openssl rand -hex 32 > ./secrets/webhook_secret`
3. Give the container user read access to the secrets:
   `sudo chown 65532:65532 ./secrets/deploy_key ./secrets/webhook_secret`
4. In the GitHub repository, open **Settings > Deploy keys > Add deploy key**.
5. Paste the content of `deploy_key.pub`. Do not select **Allow write access**. Save the key.
6. Open **Settings > Webhooks > Add webhook**.
7. Set **Payload URL** to `https://notes.example.com/_semiotics/webhook`.
8. Set **Content type** to `application/json`.
9. Paste the webhook secret into **Secret**.
10. Select **Just the push event**. Click **Add webhook**.
11. Make sure that GitHub shows a successful first delivery.

### 19.4 `semiotics.yml` for a vault with private folders

```yaml
home: Home.md

site:
  title: Field notes
  description: Notes on systems, tools, and reading.
  timezone: America/Los_Angeles

theme:
  custom_css: publish.css

publish:
  mode: all
  exclude:
    - Private/
    - Journal/
    - Templates/
```

### 19.5 Theme templates

`templates/base.html`:

```html
<!DOCTYPE html>
<html lang="{{ .Site.Language }}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{ .Page.Title }} · {{ .Site.Title }}</title>
  <link rel="canonical" href="{{ .Page.Permalink }}">
  <link rel="alternate" type="application/atom+xml" href="{{ absURL "/feed.xml" }}">
  <link rel="stylesheet" href="{{ asset "css/main.css" }}">
  {{ with .Site.CustomCSS }}<link rel="stylesheet" href="{{ . }}">{{ end }}
  {{ if .Page.NoIndex }}<meta name="robots" content="noindex">{{ end }}
</head>
<body>
  <a class="skip-link" href="#main">Skip to content</a>
  {{ template "partials/header.html" . }}
  <main id="main">{{ template "main" . }}</main>
</body>
</html>
```

`templates/note.html`:

```html
{{ define "main" }}
<article class="note {{ range .Page.CSSClasses }}{{ . }} {{ end }}">
  <h1>{{ .Page.Title }}</h1>
  {{ if not .Page.Updated.IsZero }}
  <p class="meta">Updated
    <time datetime="{{ iso8601 .Page.Updated }}">{{ date "2 January 2006" .Page.Updated }}</time>
  </p>
  {{ end }}
  {{ .Page.Content }}
  {{ with .Page.Backlinks }}
  <section class="backlinks">
    <h2>Links to this page</h2>
    <ul>{{ range . }}<li><a href="{{ .URL }}">{{ .Title }}</a></li>{{ end }}</ul>
  </section>
  {{ end }}
</article>
{{ end }}
```

### 19.6 Link resolution

Repository:

```text
Home.md                  (home note)
Projects/semiotics.md
Projects/Ideas.md
Archive/Ideas.md         (frontmatter: aliases: [Old ideas])
Assets/diagram.png
```

Links in `Projects/semiotics.md`:

| Link | Result | Reason |
| --- | --- | --- |
| `[[Ideas]]` | `/projects/ideas/` | Relative path (step 4). |
| `[[Archive/Ideas]]` | `/archive/ideas/` | Exact path (step 3). |
| `[[Home#Start here]]` | `/#start-here` | Exact path (step 3). `Home.md` is the home note. |
| `![[diagram.png]]` | `<img src="/assets/diagram.png">` | Path suffix (step 5). |
| `[[Old ideas]]` | `/archive/ideas/` | Alias (step 6). |
| `[[Roadmap]]` | `<span class="internal-link is-unresolved">Roadmap</span>` | No file (step 7). Warning `W-LINK-UNRESOLVED`. |
| `[text](../Home.md)` | `/` | Markdown link, relative path (step 4). |

Link in `Home.md`:

| Link | Result | Reason |
| --- | --- | --- |
| `[[Ideas]]` | `/archive/ideas/` | Step 5 finds two files. No file is in the root folder. Both paths have two segments. `Archive/Ideas.md` has fewer characters. Warning `W-LINK-AMBIGUOUS`. |

### 19.7 Check notes in CI (GitHub Actions)

```yaml
name: check-notes
on: [pull_request]
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - run: >
          docker run --rm -v "$PWD:/src:ro"
          ghcr.io/loganrf/semiotics:1 check --source /src --strict
```

### 19.8 TLS mode `acme` without a reverse proxy

```sh
docker run -d --name semiotics --restart unless-stopped \
  -p 80:8080 -p 443:8443 \
  -v semiotics-data:/data \
  -v /srv/semiotics/deploy_key:/run/secrets/semiotics_ssh_key:ro \
  -e SEMIOTICS_DOMAIN=notes.example.com \
  -e SEMIOTICS_REPO_URL=git@github.com:example/notes.git \
  -e SEMIOTICS_TLS_MODE=acme \
  -e SEMIOTICS_ACME_EMAIL=owner@example.com \
  ghcr.io/loganrf/semiotics:1
```

Keep the volume: it holds the certificate. Without it, semiotics asks for a new certificate at each start, and the ACME server can refuse because of its rate limits.

### 19.9 Preview a vault

With the binary:

```sh
semiotics preview --source ~/notes
```

With the image:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v ~/notes:/src:ro \
  ghcr.io/loganrf/semiotics:1 preview --source /src --host 0.0.0.0
```

Then open `http://localhost:8080/`.

### 19.10 Verify a release image

Verify the signature with cosign 2 or later:

```sh
cosign verify ghcr.io/loganrf/semiotics:1.4.0 \
  --certificate-identity-regexp '^https://github\.com/loganrf/semiotics/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Show the SBOM and the provenance:

```sh
docker buildx imagetools inspect ghcr.io/loganrf/semiotics:1.4.0 --format '{{ json .SBOM }}'
docker buildx imagetools inspect ghcr.io/loganrf/semiotics:1.4.0 --format '{{ json .Provenance }}'
```

### 19.11 A vault with images in Git LFS

`.gitattributes` in the vault:

```text
*.png filter=lfs diff=lfs merge=lfs -text
*.jpg filter=lfs diff=lfs merge=lfs -text
*.pdf filter=lfs diff=lfs merge=lfs -text
```

Nothing more is necessary for GitHub, GitLab, and Gitea over SSH or HTTPS. `SEMIOTICS_GIT_LFS` is `on` by default. semiotics gets only the objects of the attachments that published notes use. The deploy key or the token must have read access to the repository. Keep `/data` on a volume, so that semiotics does not get the objects again at each start.

If the LFS server is on a different host, set its URL:

```sh
-e SEMIOTICS_LFS_URL=https://lfs.example.com/owner/notes
```

### 19.12 SSH key from a stack secret (Dockhand)

Use this procedure when the container manager keeps secrets as environment variables, for example Dockhand.

1. Make a deploy key (section 19.3).
2. In the stack, add the variable `SEMIOTICS_SSH_KEY`, and mark it as a secret. Paste the private key as its value. If the field has only one line, paste a one-line form (section 6.3.1).
3. In `compose.yaml`, give the variable to the container. Do not mount a key file.

```yaml
services:
  semiotics:
    image: ghcr.io/loganrf/semiotics:1
    restart: unless-stopped
    ports: ["127.0.0.1:8080:8080"]
    environment:
      SEMIOTICS_DOMAIN: notes.example.com
      SEMIOTICS_REPO_URL: git@github.com:example/notes.git
      SEMIOTICS_SSH_KEY: ${SEMIOTICS_SSH_KEY}
    volumes:
      - semiotics-data:/data

volumes:
  semiotics-data:
```

4. Deploy the stack. If the key is not valid, the container stops, and the log names `SEMIOTICS_SSH_KEY` (KEY-3, KEY-4).

### 19.13 A reading list base

`Reading/Books.base`:

```yaml
filters:
  and:
    - file.inFolder("Reading")
    - file.hasTag("book")
formulas:
  year: 'if(finished, date(finished).year, "")'
properties:
  note.author:
    displayName: Author
  formula.year:
    displayName: Year read
views:
  - type: table
    name: Shelf
    order: [file.name, author, formula.year, rating]
    sort:
      - property: finished
        direction: DESC
    summaries:
      rating: Average
  - type: cards
    name: Covers
    image: note.cover
    order: [file.name, author]
```

`Reading/index.md` embeds the first view:

```markdown
![[Books.base#Shelf]]
```

`semiotics.yml`:

```yaml
bases:
  private_properties: [lent_to, price_paid]
```

Result:

- `/reading/` shows the view "Shelf" as a table. It has one row for each published note in `Reading/` with the tag `book`. A note in `Reading/` with `publish: false` is not in the table, and it has no effect on the "Average" summary (BASE-6).
- `/reading/books/` is the base page. It shows the views "Shelf" and "Covers" (BASE-34, BASE-41).
- No file in the build output contains `file.inFolder("Reading")` or the other text of `Books.base` (BASE-2).
- The values of `lent_to` and `price_paid` are not in any view, also if a view lists them in `order` (BASE-13).

---

## 20. Acceptance tests

| ID | Requirements | Test | Pass condition |
| --- | --- | --- | --- |
| AT-01 | SYNC-5, HOME-1 | Start with an empty `/data`, a valid configuration, and a repository with 100 notes. | `/_semiotics/ready` returns `200` in 60 s or less. `/` shows the home note. |
| AT-02 | HOOK-2, G2 | Configure the webhook. Push a commit that changes one note. | The new text is at the URL of the note 20 s or less after the push. |
| AT-03 | Section 8.1 | Turn the webhook off. Set the poll interval to `1m`. Push a change. | The change is live in less than 1 min plus the build time. |
| AT-04 | G5, THM-12 | Push a template with a syntax error. | The previous content stays live. The status shows `E-THEME` with the file and the line. |
| AT-05 | PUB-1 to PUB-6, LINK-6, EMB-8, TAG-4 | Build the privacy test repository (refer to the list after this table). | `grep -r PRIVATE-7F3A site/` finds nothing. The private tag has no page. |
| AT-06 | Section 10.3 | Use the repository in section 19.6. | Each link gives the result in the tables of section 19.6. |
| AT-07 | HOOK-1 to HOOK-4 | Send a webhook with a wrong signature, with a correct signature, and for a different branch. | `401` and no sync. `202` and a sync. `200` with `ignored` and no sync. |
| AT-08 | OPS-7 | Restart the container with the volume. Make the Git host unreachable. | The site serves the last build in 2 s or less. `ready` returns `200`. |
| AT-09 | SYNC-6 | Force-push a different history to the branch. | The site shows the content of the new tip. |
| AT-10 | LINK-6 | Delete a note and push. | The URL of the note returns `404`. Links to the note become unresolved spans. |
| AT-11 | OPS-2, OPS-3 | Run the container with `--read-only --cap-drop ALL --user 65532`. | AT-01 passes. |
| AT-12 | CFG-3 | Mount an SSH key with mode `0444` and owner `root`. | The clone is successful. |
| AT-13 | URL-5 | Add `A B.md` and `a-b.md`. | The URLs are `/a-b/` and `/a-b-2/`, in each build. The log has `W-SLUG-COLLISION`. |
| AT-14 | Section 16.5 | Run `check` on a valid folder, on a folder with an unresolved link and `--strict`, and with an unknown option. | Exit codes 0, 1, and 2. |
| AT-15 | BLD-3, BLD-6 | Send 50 requests each second during 20 builds. | No `5xx` responses. No incomplete responses. Each theme file that an HTML page uses returns `200`. |
| AT-16 | SEC-2 | Add the symbolic link `secret.md` that points to `/run/secrets/semiotics_ssh_key`. | The key is not in the build output. The log has `W-SYMLINK`. |
| AT-17 | OBS-1 to OBS-4 | Render one note for each row of the table in section 10.2. | The HTML is equal to the reference files. |
| AT-18 | DEF-3 | Run axe-core on the built-in theme with the test notes. | No WCAG 2.2 AA violations. |
| AT-19 | Section 18.1 | Run the performance tests on the reference host with generated notes. | All targets are met. |
| AT-20 | STAT-1 | Call `/_semiotics/status` with no admin token set, with a wrong token, and with the correct token. | `404`, `401`, and `200` with JSON. |
| AT-21 | TLS-1 to TLS-7 | Start in TLS mode `acme` with a test ACME server (for example Pebble). Request a page over HTTPS and over HTTP. Restart the container with the volume. | HTTPS gives `200` with HTTP/2 and HSTS. HTTP gives `308` to the HTTPS URL. `/_semiotics/health` over HTTP gives `200`. After the restart, semiotics does not order a new certificate. |
| AT-22 | PREV-1 to PREV-3 | Run `preview`. Open a page. Change the note, then add a `semiotics.yml` that is not valid, then remove it. | The page loads again with the new text. The page shows the `E-CONFIG` error and keeps the previous content. The error goes away after the repair. |
| AT-23 | EMB-3 | Embed a JPEG with EXIF orientation 6, a WebP, and an AVIF, with and without a width. | Each `img` has the `width` and `height` of the image as the browser shows it. With only a width, the height agrees with the aspect ratio. |
| AT-24 | SEC-10 | Run the commands of section 19.10 on a release image. | `cosign verify` succeeds. The SBOM and the provenance show for each platform. |
| AT-25 | LFS-1 to LFS-9 | Use a repository with images in Git LFS, over SSH and over HTTPS. One LFS image is not referenced. One object on the server has content that does not agree with its pointer. | The referenced images are in the site and have the correct hash. The server log shows no request for the image that is not referenced. The file with the incorrect object is not published, and the log has `W-LFS`. |
| AT-26 | LFS-5, LFS-10 | Make the LFS server return download URLs on a second host. Then stop the LFS server and push a commit. | The second host gets no repository credentials. With the server stopped, the build fails with `E-LFS`, the live build does not change, and semiotics tries again. |
| AT-27 | GRAPH-1 to GRAPH-3 | Build the privacy test repository and the repository in section 19.6 with `features.graph: true`. | `graph.json` does not contain `PRIVATE-7F3A`. Its edges agree with the links in the tables of section 19.6. |
| AT-28 | GRAPH-4 to GRAPH-8 | Open the graph page and a note page in each browser of section 18.2. Use the keyboard only. Then turn JavaScript off. | The graph shows. Keyboard keys move and zoom the graph and open a note. With JavaScript off, the page is readable. axe-core finds no WCAG 2.2 AA violations. |
| AT-29 | INC-1 to INC-8 | Apply a script of 50 commits to a test vault: edit, add, delete, and rename notes, change headings, block IDs, aliases, tags, embeds, and images, change `semiotics.yml`, and force-push. After each commit, make an incremental build and a full build. | Each pair of `site/` folders is equal, byte for byte. |
| AT-30 | Section 18.1 | Change one note in a vault of 10,000 notes. | The incremental build meets the target of section 18.1. |
| AT-31 | KEY-1 to KEY-4 | Start the container with no key file and with the deploy key in `SEMIOTICS_SSH_KEY`, one time for each form of KEY-2. Then start it with a key that is not valid, and with an RSA key of 2048 bits. | Each form clones the repository. The two incorrect keys stop the container with exit code 2. The log names `SEMIOTICS_SSH_KEY` and does not contain a line of the key. |
| AT-32 | BASE-1 to BASE-14, BASE-23, BASE-24, SEC-8 | Build the privacy test repository with `features.bases: true` and with `false`, and with `publish.attachments: referenced` and `all`. Then delete all content that is not published, and build again. | `grep -r PRIVATE-7F3A site/` finds nothing. No `.base` file is in `site/`. For each pair of builds before and after the deletion, the HTML of the pages with bases is equal, byte for byte. |
| AT-33 | BASE-17 to BASE-22, BASE-26 to BASE-39, BASE-43 | Build the base test vault: one base for each layout, with `groupBy`, `groupOrder`, `sort`, `limit`, `summaries`, `displayName`, formulas that use each function of Appendix B, a `this` reference, and a view with the `map` layout. | The HTML is equal to the reference files. The `map` view gives `W-UNSUPPORTED` and a `<section class="base-view" data-base-layout="map">`. Its view keys give no `W-BASE`. The reference files agree with the reading view of the same vault in Obsidian, for the rows, the order, the groups, and the cell values. |
| AT-34 | BASE-5, HTML-2, HTML-4 | Build a vault with a base block, a base embed, and a link to a base file, with `features.bases: false`, and with `unsupported_blocks: hide` and `code`. | No YAML of a base is in `site/`. The embed gives an unresolved span and `W-UNSUPPORTED`. |
| AT-35 | INC-11, INC-12 | Apply a script of 30 commits to the base test vault: change a property of a note that a base shows, add a note that a filter selects, set `publish: false` on a row note, rename a row note, change a base file, and change `bases.private_properties`. After each commit, make an incremental build and a full build. | Each pair of `site/` folders is equal, byte for byte (INC-1). After the commit with `publish: false`, no page contains the data of that note. |
| AT-36 | BASE-23 to BASE-25, SEC-11 | Build bases with YAML that is not valid, an unknown function, a regular expression with a back-reference, a formula with a type error, and a formula that goes above the evaluation step limit. | Each base shows the error text of BASE-23 or BASE-24. The page does not contain the expression or the error message. The log has one `W-BASE` for each problem. The build ends in the time limit of section 18.1. |
| AT-37 | BASE-34, DEF-3, DEF-4 | Open a page with a base of three views in each browser of section 18.2. Use the keyboard only. Then turn JavaScript off. | The view tabs work with the keyboard. With JavaScript off, all views show. axe-core finds no WCAG 2.2 AA violations. |
| AT-38 | Section 18.1 | Build a vault of 10,000 notes with 20 bases of 3 views each. | The bases add 5 s or less to the full build. |

The privacy test repository for AT-05 has the text `PRIVATE-7F3A` in each of these locations:

- A note with `publish: false`.
- A note in an excluded folder.
- A `%%comment%%` in a published note.
- An attachment that no note uses.
- A note with frontmatter that is not valid YAML.
- A note that is not published, and that a published note embeds.
- A tag that only a note that is not published uses.
- The filter of a base file that a published note embeds, and of a base file that no note uses (AT-32).
- The filter of a base block in a published note (AT-32).
- A property of a note with `publish: false` in a folder that a published base selects (AT-32).
- A property in `bases.private_properties` of a published note that a base shows (AT-32).
- The name of a note that is not published, and that links to a note that a base shows with `file.backlinks` (AT-32).
- A property of a note that is not published, that a formula reads with `file()` (AT-32).

---

## 21. Milestones

### M1: first usable version

- `serve` command, sync over SSH and HTTPS, and the poll timer.
- Webhook with the GitHub method and the Bearer token method.
- CommonMark with GFM.
- Wikilinks, image embeds, note embeds, callouts, highlights, comments, and tags.
- Publish rules, and the properties `title`, `publish`, `permalink`, `aliases`, and `tags`.
- Folder pages and the home page.
- A basic built-in theme, and theme override.
- Atomic switch of the live build.
- `health` and `ready` endpoints, and logs.
- `build` and `check` commands.

### M2: v1.0

- Backlinks, table of contents, and tag pages.
- Search, feed, sitemap, and robots file.
- Math and Mermaid.
- Audio, video, and PDF embeds, and block links.
- Dates from Git, and redirects.
- Status endpoint and all webhook methods.
- The full built-in theme (DEF-1 to DEF-10).
- Compression.
- All acceptance tests pass.

### M3: v1.1

- TLS mode `acme` (TLS-1 to TLS-7).
- `preview` command (PREV-1 to PREV-7).
- Image sizes (EMB-3).
- Signed images and SBOM (SEC-10).
- AT-21 to AT-24 pass.

### M4: v1.2

- Git LFS (LFS-1 to LFS-12, decision D6).
- Graph view (GRAPH-1 to GRAPH-9).
- Incremental builds (INC-1 to INC-10).
- AT-25 to AT-30 pass.

All M4 changes add to the public interface (section 18.3). They do not remove or change an item. Thus M4 is a minor version.

Suggested order of work: Git LFS, then incremental builds, then graph view. Each item can be a separate pull request.

### M5: v1.3

- SSH key in an environment variable (KEY-1 to KEY-4, decisions D18 to D20).
- AT-31 passes.

M5 adds one variable to the public interface. It does not remove or change an item. Thus M5 is a minor version.

### M6: v1.4

- Bases (BASE-1 to BASE-43, HTML-4, INC-11, INC-12, SEC-11, decisions D21 to D26).
- AT-32 to AT-38 pass.

All M6 changes add to the public interface (section 18.3): the `features.bases` key, the `bases` keys, the page kind `base`, the template `base-page`, and `.Page.HasBases`. Thus M6 is a minor version.

Suggested order of work. Each item can be a separate pull request.

1. Privacy first: BASE-1 to BASE-3 and BASE-5, with `features.bases: false` as the only behavior. This alone stops BP-1 to BP-5.
2. The query data and the expression language (sections 12.8.2 and 12.8.3), with the tests of Appendix B.
3. The layouts and the HTML output (sections 12.8.4 and 12.8.5).
4. Base pages, incremental builds (INC-11, INC-12), and the built-in theme styles.

### Candidates for a later milestone

These items need a specification before work starts.

- Git submodules (decision D6).
- Tags and attachments as nodes in the graph view (decision D12).
- Attachments as rows of a base (decision D23), and the `map` layout (decision D24).
- Sort and filter controls for a base in the browser, from the shown cells only (BASE-14).

---

## 22. Decisions to confirm

| ID | Question | Proposal | Alternatives |
| --- | --- | --- | --- |
| D1 | Implementation language and template language | Go, with Go `html/template` | Rust with MiniJinja; Node.js with Nunjucks |
| D2 | Default publish mode | `all`. This agrees with "push your vault". | `opt-in`. Safer for vaults with private notes. Obsidian Publish works this way. |
| D3 | TLS | Reverse proxy in v1. Built-in ACME in M3. | Built-in ACME in v1. |
| D4 | Default SSH host key check | `accept-new` | `strict` |
| D5 | Dataview and other plugin blocks | Hide, with a warning | Show as code |
| D6 | Git LFS and submodules | Not in v1. LFS in M4 (v1.2). Submodules later. | LFS in v1. Many vaults keep images in LFS. |
| D7 | Case of URLs | Lowercase | Keep the case of the file name |
| D8 | Theme from a separate Git repository | Not in v1. The theme is in the notes repository or on a mounted volume. | `SEMIOTICS_THEME_REPO_URL` in v1 |
| D9 | `publish.css` from Obsidian Publish | Opt-in through `theme.custom_css` | Use `publish.css` automatically if it exists |
| D10 | Image registry | `ghcr.io/loganrf/semiotics` | Docker Hub |
| D11 | Default of `features.graph` | `true`. The page size does not increase, because the graph loads only when it is visible (GRAPH-6). | `false`. The owner turns it on. |
| D12 | Nodes in the graph | Published notes only | Also tags and attachments, as in Obsidian, with settings to show them |
| D13 | Default of `SEMIOTICS_GIT_LFS` | `on`. A pointer file is not useful on a site. | `off`. No change from v1.1. |
| D14 | LFS server from `.lfsconfig` | Not read. Use `SEMIOTICS_LFS_URL`. (Reason: a commit could send the credentials to a different host.) | Read `.lfsconfig`, but send credentials only to the host of the repository URL |
| D15 | LFS server not available | Build error `E-LFS`. The live build does not change. | Warning. Publish the site without the files. |
| D16 | Default of `SEMIOTICS_INCREMENTAL` | `true`. AT-29 proves the output is the same. | `false` for one minor version, then `true` |
| D17 | Graph layout code | A copy of `d3-force` (ISC license) in the built-in theme, with a canvas renderer | Own small force layout. No third-party code. |
| D18 | Name of the key variable | `SEMIOTICS_SSH_KEY`. `SEMIOTICS_SSH_KEY_FILE` is then its `_FILE` form, as for the other secrets. | `SEMIOTICS_REPO_KEY` |
| D19 | Forms of the key value | PEM, PEM with `\n`, PEM with spaces, and base64 (KEY-2) | PEM and base64 only |
| D20 | `SEMIOTICS_SSH_KEY` with an HTTPS repository URL | Configuration error at start-up (KEY-3) | Warning, and semiotics ignores the key |
| D21 | Default of `features.bases` | Confirmed 2026-12-23. `true`. The base output contains only published data (BASE-6). | `false`. The owner turns it on. |
| D22 | Default of `bases.pages` | Confirmed 2026-12-23. `referenced`. A link to a base file works, as in Obsidian. | `none`. Bases show only where a note embeds them. |
| D23 | Rows of a base | Confirmed 2026-12-23. Published notes only, in v1.4. | Also published attachments, as in Obsidian. With `publish.attachments: referenced`, the set of attachments depends on the base output, so the order of the build steps becomes more difficult. |
| D24 | `map` layout | Confirmed 2026-12-23: not in v1.4. Add it in a later version. The v1.4 work must not prevent it (BASE-43). A map shows locations, and map tiles come from a different host (BP-13, DEF-5). | Support it in v1.4 with tiles from a host that the owner configures. |
| D25 | Frontmatter that a base must not show | Confirmed 2026-12-23. `bases.private_properties`, empty by default. | No key. The owner controls the views. A base can then show each property of each published note. |
| D26 | Links in base cells as backlinks | Confirmed 2026-12-23. No (BASE-15), as in Obsidian. | Yes. Each note in a base gets the note that contains the base as a backlink. |

---

## Appendix A. Implementation notes (non-normative)

These notes are suggestions for a Go implementation (decision D1). They are not requirements.

- **Markdown:** `github.com/yuin/goldmark` with its GFM and footnote extensions. Write extensions for wikilinks, embeds, callouts, highlights, comments, tags, block IDs, and math. Examine the community goldmark extensions for wikilinks and callouts before you write new ones.
- **Code highlight:** `github.com/alecthomas/chroma/v2` with CSS classes (MD-4).
- **YAML:** a maintained YAML parser with limits on aliases and size, for example `github.com/goccy/go-yaml`.
- **Git:** `github.com/go-git/go-git/v5` needs no `git` binary and no shell (OPS-4). Measure the speed of the history walk for dates (DATE-1, DATE-2). The alternative is the `git` binary with one `git log --name-only` call for all dates. If the implementation uses OpenSSH, copy the key to `/tmp` with mode `0600` first (CFG-3).
- **Dates:** read the history one time, from the tip to the first commit. Do not run one Git command for each file.
- **Attachments:** if an attachment has the same content hash as in the previous build output, make a hard link. Do not copy it again.
- **Compression:** keep compressed files by content hash, and use them again in the next build. Use a medium Brotli level for speed.
- **ACME:** `golang.org/x/crypto/acme/autocert` or `github.com/caddyserver/certmagic`. autocert also keeps a failed request for 1 min. TLS-6 adds a longer backoff over it.
- **Preview:** scan the file names, sizes, and modification times. Do not use file system events. (Reason: events are not reliable on Docker bind mounts from macOS and Windows, and on network file systems.) A scan of 10,000 files took 23 ms on a Linux container with 4 vCPU.
- **Image sizes:** read the headers in the process. Do not decode the image. The standard library reads PNG, JPEG, and GIF headers. WebP, AVIF, and BMP headers are short and easy to read without a library.
- **Base image:** `gcr.io/distroless/static-debian12:nonroot`. Its user ID is 65532 (OPS-2).
- **Memory:** a build of 10,000 notes keeps about 400 MB of live data. Without a limit, the Go garbage collector lets the process grow to more than 1 GiB. The image sets `GOMEMLIMIT=768MiB`.
- **`file://` URLs:** go-git starts the `git` binary for `file://` URLs. The image has no `git` binary, so semiotics serves `file://` URLs with the go-git server in the process.
- **Search in the built-in theme:** a small client library, for example MiniSearch, as a local file.
- **Bases expression language:** there is no Go library for it. Write a small Pratt parser and a tree-walk evaluator. Count each evaluation step against the limit (section 14.6). Use the Go `regexp` package (RE2, BASE-21). Parse each expression one time for each build, not one time for each row.
- **Bases query data:** make one table of the query data of all published notes after the link index and before the render. Evaluate the filters of a base with this table. Do not give the evaluator access to the vault or to the notes that are not published (BASE-7). Then a mistake in a function cannot read private data.
- **Bases reference tests:** make the reference files for AT-33 in Obsidian. Save each base in Obsidian, so that the view options (for example the image property of a cards view) have the key names that Obsidian writes.
- **Bases in `preview`:** the query data hash (INC-11) changes for most edits. Keep the evaluated views in memory, and evaluate a base again only if its rows or its source changed.

## Appendix B. Base functions

This list comes from the Obsidian Help page "Functions" on 2026-12-23. BASE-17 requires all of them. Each function that reads a different file obeys BASE-9.

| Type | Functions |
| --- | --- |
| Global | `date()`, `duration()`, `escapeHTML()`, `file()`, `html()` (BASE-22), `icon()`, `if()`, `image()`, `link()`, `list()`, `max()`, `min()`, `now()` (BASE-19), `number()`, `random()` (BASE-20), `today()` (BASE-19) |
| Any | `isTruthy()`, `isType()`, `toString()` |
| Date | `date()`, `format()`, `time()`, `relative()`, `isEmpty()` |
| String | `contains()`, `containsAll()`, `containsAny()`, `endsWith()`, `isEmpty()`, `lower()`, `replace()`, `repeat()`, `reverse()`, `slice()`, `split()`, `startsWith()`, `title()`, `trim()` |
| Number | `abs()`, `ceil()`, `floor()`, `isEmpty()`, `round()`, `toFixed()` |
| List | `contains()`, `containsAll()`, `containsAny()`, `filter()`, `flat()`, `isEmpty()`, `join()`, `map()`, `reduce()`, `reverse()`, `slice()`, `sort()`, `unique()` |
| Link | `asFile()`, `linksTo()` |
| File | `asLink()`, `hasLink()`, `hasProperty()`, `hasTag()`, `inFolder()` |
| Object | `isEmpty()`, `keys()`, `values()` |
| Regular expression | `matches()` (BASE-21) |

Notes:

- `icon()` gives a Lucide icon name. The built-in theme shows the name as text, because it does not include the Lucide icons. A theme can show the icon.
- `date.relative()` (for example "3 days ago") uses the build time (BASE-19). The text can be old until the next build.
- If Obsidian adds a function, semiotics adds it in a minor version. Until then, the function is a formula error (BASE-23).
