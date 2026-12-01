---
title: "otelsight mcp: test Collector configs from an AI agent"
description: "otelsight mcp serves run, diff, lint, coverage and init as MCP tools, so coding agents test OpenTelemetry Collector configs while they edit them."
---
# otelsight mcp

`otelsight mcp` is a [Model Context Protocol](https://modelcontextprotocol.io) server over stdio.
An agent that edits a Collector config (Claude Code, Cursor, VS Code, any MCP client) can run your
tests, compare the change with the base, lint it and see what the fixtures cover, then read the
result the way it reads a compiler error.

```
otelsight mcp
```

It runs on your machine and reads files relative to the directory it starts in. Nothing leaves the
machine: the tools are otelsight's own commands, run in process, with the same output and exit
codes as on the command line.

## Tools

| tool | runs | arguments |
|---|---|---|
| `otelsight_run` | `otelsight run --format json` | `test_file`, `run` |
| `otelsight_diff` | `otelsight diff --format json` | `config`, `fixtures`, `base` or `base_config`, `pipeline`, `fail_on`, `cost_per_gb`, `monthly_input`, `set` |
| `otelsight_lint` | `otelsight lint --format json` | `config`, `fixtures`, `pipeline`, `no_pii`, `strict`, `set` |
| `otelsight_coverage` | `otelsight coverage --format json` | `config`, `fixtures`, `pipeline`, `set` |
| `otelsight_init` | `otelsight init` | `config` (required), `out`, `force`, `no_run` |

Every argument maps to the flag of the same name ([test file](test-file.md), [diff](diff.md),
[lint](lint.md), [coverage](coverage.md), [init](init.md)); an argument left out takes the
[settings file](settings.md) value or the default. The result is the command's output followed by
its exit code and what it means:

- `exit code 0: ok`
- `exit code 1`: a test failed, a `--fail-on` rule triggered or lint found problems; the output
  above says which and why. The tool call itself succeeded.
- `exit code 2`: a usage, config or setup error; the call is marked as an error.

## Set it up

Install otelsight first ([Install](install.md)), so `otelsight` is on the `PATH`.

**Claude Code**, in the repository that holds the config:

```sh
claude mcp add otelsight -- otelsight mcp
```

or commit it for the team in `.mcp.json`:

```json
{
  "mcpServers": {
    "otelsight": { "command": "otelsight", "args": ["mcp"] }
  }
}
```

**Cursor**: the same `mcpServers` block in `.cursor/mcp.json`.

**VS Code** (Copilot agent mode), in `.vscode/mcp.json`:

```json
{
  "servers": {
    "otelsight": { "type": "stdio", "command": "otelsight", "args": ["mcp"] }
  }
}
```

**Container**, when otelsight is not installed: mount the repository and keep stdin open.

```json
{
  "mcpServers": {
    "otelsight": {
      "command": "docker",
      "args": ["run", "-i", "--rm", "-v", "${PWD}:/work", "-w", "/work", "ghcr.io/otelsight/otelsight", "mcp"]
    }
  }
}
```

The image is distroless and has no `git`, so `otelsight_diff` there takes `base_config` (a file),
not `base` (a git ref). For base refs, install otelsight on the machine.

## What an agent does with it

Ask "drop the health check logs in the collector config and prove nothing else changes". The agent
edits the `filter` processor, calls `otelsight_lint` (a condition on `http.target` while the
fixtures carry `url.path` comes back with the fix), then `otelsight_diff` with `base: main` to see
records and cost before and after, and `otelsight_run` until the tests pass. The same checks run
again in CI on the pull request, so the agent's claim and the PR comment agree.

The checks stay deterministic: the server adds no model of its own and needs no API key
([decision 47](decisions.md)).
