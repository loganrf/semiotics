# semiotics

semiotics publishes a Git repository of Markdown notes as a web site. It is for Obsidian vaults and for plain Markdown folders. You host it yourself, in one container.

When you push to the repository, semiotics gets the change and makes the site again. If a build fails, the previous site stays live.

semiotics supports wikilinks, embeds, callouts, tags, block references, math, Mermaid diagrams, backlinks, folder pages, tag pages, a feed, a sitemap, and search. Private notes stay private: you can exclude folders, and `publish: false` removes a note.

The full specification is in [SPEC.md](SPEC.md).

## Quick start

1. Put your notes in a Git repository.
2. Make a deploy key that can only read the repository (SPEC.md, section 19.3). The key file must be readable by the user ID 65532.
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

4. Put a reverse proxy with TLS in front of port 8080, for example Caddy. SPEC.md, section 19.2 has a Docker Compose example.
5. Optional: add a webhook on your Git host to `https://<domain>/_semiotics/webhook` and set `SEMIOTICS_WEBHOOK_SECRET`. Without a webhook, semiotics polls the repository each 5 minutes.

## Main settings

| Variable | Description |
| --- | --- |
| `SEMIOTICS_DOMAIN` | Domain of the site, for example `notes.example.com`. Necessary. |
| `SEMIOTICS_REPO_URL` | Repository URL: `git@host:path`, `ssh://`, `https://`, or `file://`. Necessary. |
| `SEMIOTICS_REPO_BRANCH` | Branch to publish. The default is the default branch of the remote. |
| `SEMIOTICS_SSH_KEY_FILE` | SSH key for the repository. The default is `/run/secrets/semiotics_ssh_key`. |
| `SEMIOTICS_REPO_TOKEN` | Token for a private HTTPS repository. |
| `SEMIOTICS_HOME_NOTE` | Note for the home page, for example `Home.md`. |
| `SEMIOTICS_THEME_PATH` | Theme folder. A relative path is in the repository. |
| `SEMIOTICS_WEBHOOK_SECRET` | Turns on the webhook endpoint. |
| `SEMIOTICS_ADMIN_TOKEN` | Turns on `/_semiotics/status`. |

Each secret also has a `_FILE` form, for example `SEMIOTICS_WEBHOOK_SECRET_FILE`. SPEC.md, section 6 lists all variables. Put site options, such as the title and the publish rules, in `semiotics.yml` at the root of the repository (SPEC.md, section 6.4).

## Command-line interface

| Command | Function |
| --- | --- |
| `semiotics serve` | Runs the full service. This is the default command of the image. |
| `semiotics build --source <dir> --out <dir>` | Makes one build from a local folder. |
| `semiotics check --source <dir> [--strict]` | Shows all errors and warnings. Use it in CI before a merge. |
| `semiotics healthcheck` | Exits with 0 if the server is healthy. |
| `semiotics version` | Writes the version. |

To see your site before you publish it, build it:

```sh
semiotics build --source ~/notes --out /tmp/site
```

Then serve the folder `/tmp/site/site` with a static file server.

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
| `internal/markdown` | Markdown and Obsidian syntax. |
| `internal/build` | Link index, pages, feed, sitemap, search index, and build outputs. |
| `internal/theme` | Theme engine and the built-in theme. |
| `internal/gitsync` | Repository sync and dates from the Git history. |
| `internal/server` | HTTP server and webhook. |
| `internal/service` | Job queue, triggers, and retries. |

To publish an image, push a tag `vX.Y.Z`. The release workflow pushes `ghcr.io/loganrf/semiotics` for `linux/amd64` and `linux/arm64`.

## Not in this version

These items are for milestone M3 (SPEC.md, section 21): built-in TLS with Let's Encrypt, `semiotics preview`, Git LFS, Git submodules, and signed images.

## License

MIT. The built-in theme includes KaTeX and Mermaid, which have the MIT license. Their license files are in `internal/theme/builtin/static/vendor/`.
