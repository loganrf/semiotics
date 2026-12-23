# semiotics

semiotics publishes a Git repository of Markdown notes as a web site. It is for Obsidian vaults and for plain Markdown folders. You host it yourself, in one container.

When you push to the repository, semiotics gets the change and makes the site again. If a build fails, the previous site stays live.

semiotics supports wikilinks, embeds, callouts, tags, block references, math, Mermaid diagrams, backlinks, folder pages, tag pages, a feed, a sitemap, and search. Private notes stay private: you can exclude folders, and `publish: false` removes a note.

The full specification is in [SPEC.md](SPEC.md).

## Quick start

1. Put your notes in a Git repository.
2. Make a deploy key that can only read the repository (SPEC.md, section 19.3). The key file must be readable by the user ID 65532. If your container manager keeps secrets as environment variables, refer to [SSH key from an environment variable](#ssh-key-from-an-environment-variable).
3. Start the container:

   ```sh
   docker run -d --name semiotics --restart unless-stopped \
     -p 127.0.0.1:8080:8080 \
     -v semiotics-data:/data \
     -v /srv/semiotics/deploy_key:/run/secrets/semiotics_ssh_key:ro \
     -e SEMIOTICS_DOMAIN=notes.example.com \
     -e SEMIOTICS_REPO_URL=git@github.com:example/notes.git \
     ghcr.io/loganrf/semiotics:latest
   ```

4. For TLS, put a reverse proxy in front of port 8080, for example Caddy (SPEC.md, section 19.2). Or let semiotics get a certificate from Let's Encrypt itself (refer to [TLS without a reverse proxy](#tls-without-a-reverse-proxy)).
5. Optional: add a webhook on your Git host to `https://<domain>/_semiotics/webhook` and set `SEMIOTICS_WEBHOOK_SECRET`. Without a webhook, semiotics polls the repository each 5 minutes.

## Main settings

| Variable | Description |
| --- | --- |
| `SEMIOTICS_DOMAIN` | Domain of the site, for example `notes.example.com`. Necessary. |
| `SEMIOTICS_REPO_URL` | Repository URL: `git@host:path`, `ssh://`, `https://`, or `file://`. Necessary. |
| `SEMIOTICS_REPO_BRANCH` | Branch to publish. The default is the default branch of the remote. |
| `SEMIOTICS_SSH_KEY` | SSH key for the repository, as text. For secret stores that give environment variables, for example Dockhand. |
| `SEMIOTICS_SSH_KEY_FILE` | SSH key file for the repository. The default is `/run/secrets/semiotics_ssh_key`. Do not set it together with `SEMIOTICS_SSH_KEY`. |
| `SEMIOTICS_REPO_TOKEN` | Token for a private HTTPS repository. |
| `SEMIOTICS_HOME_NOTE` | Note for the home page, for example `Home.md`. |
| `SEMIOTICS_THEME_PATH` | Theme folder. A relative path is in the repository. |
| `SEMIOTICS_WEBHOOK_SECRET` | Turns on the webhook endpoint. |
| `SEMIOTICS_ADMIN_TOKEN` | Turns on `/_semiotics/status`. |
| `SEMIOTICS_TLS_MODE` | `off` (default) or `acme`. |
| `SEMIOTICS_ACME_EMAIL` | Contact email for Let's Encrypt. Necessary for TLS mode `acme`. |
| `SEMIOTICS_GIT_LFS` | `on` (default) gets the Git LFS objects of the published files. `off` does not publish LFS files. |
| `SEMIOTICS_INCREMENTAL` | `true` (default) renders again only the notes that changed. The output is the same as a full build. |

Each secret also has a `_FILE` form, for example `SEMIOTICS_WEBHOOK_SECRET_FILE`. SPEC.md, section 6 lists all variables. The graph view is on by default: each note page shows a local graph, and `/graph/` shows all notes. Set `features.graph: false` in `semiotics.yml` to turn it off. Obsidian Bases (`.base` files, `base` code blocks and `![[X.base]]` embeds) show as static tables, cards, lists and kanban boards. Only published notes are rows, and the YAML source of a base is never published. Set `features.bases: false` to turn them off, and use `bases.private_properties` to keep properties off the site (SPEC.md, section 12.8). Put site options, such as the title and the publish rules, in `semiotics.yml` at the root of the repository (SPEC.md, section 6.4).

## Command-line interface

| Command | Function |
| --- | --- |
| `semiotics serve` | Runs the full service. This is the default command of the image. |
| `semiotics build --source <dir> --out <dir>` | Makes one build from a local folder. |
| `semiotics check --source <dir> [--strict]` | Shows all errors and warnings. Use it in CI before a merge. |
| `semiotics preview --source <dir> [--port <p>] [--host <addr>]` | Serves a local folder, and makes a new build when a file changes. |
| `semiotics healthcheck` | Exits with 0 if the server is healthy. |
| `semiotics version` | Writes the version. |

To see your site before you publish it, use `preview`:

```sh
semiotics preview --source ~/notes
```

Then open `http://localhost:8080/`. When you save a note, the page in the browser loads again with the change. If a build fails, the page shows the errors and keeps the last good build. With Docker, add `--host 0.0.0.0`:

```sh
docker run --rm -p 127.0.0.1:8080:8080 -v ~/notes:/src:ro \
  ghcr.io/loganrf/semiotics:latest preview --source /src --host 0.0.0.0
```

## SSH key from an environment variable

Some container managers, for example Dockhand and Portainer, keep secrets as stack variables and cannot mount a file. Put the private deploy key in `SEMIOTICS_SSH_KEY`:

```yaml
services:
  semiotics:
    image: ghcr.io/loganrf/semiotics:1
    environment:
      SEMIOTICS_DOMAIN: notes.example.com
      SEMIOTICS_REPO_URL: git@github.com:example/notes.git
      SEMIOTICS_SSH_KEY: ${SEMIOTICS_SSH_KEY}
    volumes:
      - semiotics-data:/data
volumes:
  semiotics-data:
```

In Dockhand, add `SEMIOTICS_SSH_KEY` to the stack variables, mark it as a secret, and paste the key. semiotics accepts these forms of the value:

- The key file as it is, with line breaks.
- The key on one line, with `\n` in place of each line break: `awk '{printf "%s\\n", $0}' deploy_key`.
- The key on one line, with spaces in place of the line breaks.
- The base64 encoding of the key file: `base64 -w0 deploy_key` (on macOS, `base64 -i deploy_key`).

semiotics checks the key at start-up. If the key is not valid, the container stops, and the log names the variable but does not show the key. A user who can run `docker inspect` can read environment variables, so use a secret file if your container manager can mount one. SPEC.md, section 6.3.1 has the details.

## TLS without a reverse proxy

semiotics can get and renew a certificate from Let's Encrypt. Point the DNS record of the domain to the server, and map the host ports 80 and 443:

```sh
docker run -d --name semiotics --restart unless-stopped \
  -p 80:8080 -p 443:8443 \
  -v semiotics-data:/data \
  -v /srv/semiotics/deploy_key:/run/secrets/semiotics_ssh_key:ro \
  -e SEMIOTICS_DOMAIN=notes.example.com \
  -e SEMIOTICS_REPO_URL=git@github.com:example/notes.git \
  -e SEMIOTICS_TLS_MODE=acme \
  -e SEMIOTICS_ACME_EMAIL=owner@example.com \
  ghcr.io/loganrf/semiotics:latest
```

semiotics keeps the certificate in `/data/acme`, so keep the volume. HTTP requests get a redirect to HTTPS. For a first test, set `SEMIOTICS_ACME_DIRECTORY=https://acme-staging-v02.api.letsencrypt.org/directory` to use the staging server. SPEC.md, section 15.1 has the details.

## Verify an image

Each release image has a Sigstore signature, an SBOM, and a provenance attestation. To verify the signature, use cosign:

```sh
cosign verify ghcr.io/loganrf/semiotics:1.1.0 \
  --certificate-identity-regexp '^https://github\.com/loganrf/semiotics/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

To show the SBOM:

```sh
docker buildx imagetools inspect ghcr.io/loganrf/semiotics:1.1.0 --format '{{ json .SBOM }}'
```

## Development

You need Go 1.26 or later.

```sh
go test ./...                     # all tests (some tests need the git command)
go build -o semiotics ./cmd/semiotics
docker build -t semiotics .
```

| Folder | Content |
| --- | --- |
| `cmd/semiotics` | Command-line interface. |
| `internal/config` | Environment variables and `semiotics.yml`. |
| `internal/content` | File scan, frontmatter, and publish rules. |
| `internal/imagesize` | Pixel sizes from image headers (PNG, JPEG, GIF, WebP, AVIF, BMP). |
| `internal/markdown` | Markdown and Obsidian syntax. |
| `internal/build` | Link index, pages, feed, sitemap, search index, and build outputs. |
| `internal/theme` | Theme engine and the built-in theme. |
| `internal/gitsync` | Repository sync and dates from the Git history. |
| `internal/server` | HTTP server and webhook. |
| `internal/certs` | Certificates from an ACME server, for TLS mode `acme`. |
| `internal/lfs` | Git LFS pointers, the batch API client, and the object store. |
| `internal/preview` | The `preview` command: change scan and page reload. |
| `internal/service` | Job queue, triggers, and retries. |

To publish an image, push a tag `vX.Y.Z`. The release workflow pushes `ghcr.io/loganrf/semiotics` for `linux/amd64` and `linux/arm64`, with an SBOM and a provenance attestation, and signs it with cosign.

## Not in this version

semiotics does not fetch Git submodules. Tags and attachments are not nodes in the graph view. These items are candidates for a later milestone (SPEC.md, section 21).

## License

MIT. The built-in theme includes KaTeX and Mermaid, which have the MIT license, d3-force, which has the ISC license, and the fonts Archivo and IBM Plex Mono, which have the SIL Open Font License 1.1. Their license files are in `internal/theme/builtin/static/vendor/`.
