# kk-factory

Polls Asana for tasks assigned to you, runs `claude` on the vivaa repo, and opens a draft PR. Confluence pages linked in task descriptions are fetched for additional context.

## How it works

1. **Discover** — polls Asana for tasks assigned to you in allowlisted projects with the `ai-ready` label
2. **Inspect** — fetches task description, comments, attachments, and any linked Confluence pages
3. **Implement** — runs `claude` in `~/code/vivaa` with full task context, creates a branch
4. **Review** — runs the repo's tests, then a `claude` review of the full diff (including uncommitted files). Review output that can't be parsed fails the run rather than passing it
5. **Repair loop** — sends failing test output or review findings back to `claude`, bounded by `MAX_ATTEMPTS`
6. **Publish** — pushes branch and opens a draft PR (never auto-merges)
7. **Monitor** — watches PR for new inline review comments (skipping threads already resolved) and remediates them

Each run's state names the phase in progress, so if the process stops mid-run, it resumes that phase on the next start. Ctrl-C waits for in-flight agent containers to be stopped and leaves interrupted runs resumable rather than failed.

## Setup

```sh
cp .env.example .env
# fill in .env — see required fields below
go build -o factory ./cmd/factory
./factory --dry-run   # lists eligible tasks, no writes
./factory             # run the full loop
```

## Required .env fields

| Field | Description |
|---|---|
| `ASANA_PAT` | Asana Personal Access Token (Profile → Apps → Manage Developer Apps) |
| `ASANA_WORKSPACE_GID` | Your Asana workspace GID (visible in the URL at app.asana.com) |
| `ASANA_PROJECT_GIDS` | Comma-separated GIDs of projects the agent is allowed to work on |
| `ATLASSIAN_EMAIL` | Your Atlassian account email |
| `ATLASSIAN_TOKEN` | Atlassian API token |
| `ATLASSIAN_BASE_URL` | e.g. `https://yourorg.atlassian.net` |
| `GITHUB_TOKEN` | GitHub PAT with `repo` scope |
| `GITHUB_OWNER` | GitHub org or username that owns the vivaa repo |

## Flags

```
--dry-run      List eligible tasks without running the agent or pushing to GitHub
--once         Run one poll cycle, wait for the work it started, then exit
--task-gid     Process only this Asana task GID (it must still have the opt-in tag
               and be in an allowlisted project)
--pr <url>     Bootstrap the agent loop from an existing open PR URL
--port         Dashboard HTTP port (default 8080)
--build        Build the agent Docker image and exit
```

## Starting from a PR

If you have an open PR with review comments to address:

```sh
./factory --pr https://github.com/owner/repo/pull/123
```

This skips Asana discovery and runs the monitoring loop on that PR only. The agent will poll for unresolved inline review threads and address them in bounded iterations, pushing new commits to the existing branch.

You can also start from a PR via the dashboard — use the **Start from PR #** form at the top of the Jobs panel.

## Development

```sh
make test    # go test -race ./...
make vet     # go vet + gofmt check
make check   # everything CI runs (vet, tests, web build)
```

The dashboard (`web/`) is a React + Vite app embedded into the binary from `web/dist`, so run `make build-web` after frontend changes. It supports System, Light, Dark, Solarized Light/Dark, Nord, and High Contrast themes (picker in the header).

## Safety

- Tasks require the `ai-ready` label (configurable via `ASANA_OPT_IN_LABEL`) before the agent touches them
- PRs are always opened as drafts; merge requires human approval
- Dry run is enabled **only** by the `--dry-run` flag; without it the tool runs the agent and writes to GitHub
- Max repair iterations: `MAX_ATTEMPTS` (default 3)
- Per-task wall-clock timeout: `TASK_TIMEOUT` (default 30m)
