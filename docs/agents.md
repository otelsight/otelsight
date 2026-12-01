---
title: "otelsight for AI agents: skill, plugin and MCP tools"
description: "Give a coding agent the otelsight skill and MCP tools, so it tests OpenTelemetry Collector configs and reads diffs before it claims a change works."
---
# otelsight for AI agents

Coding agents edit Collector configs well and prove them poorly: a filter that looks right can drop
every record, a renamed attribute matches nothing. otelsight gives an agent the same checks your CI
runs, while it works:

- the **MCP tools** ([`otelsight mcp`](mcp.md)): `run`, `diff`, `lint`, `coverage` and `init` as
  tools that return JSON;
- the **skill** (`skills/otelsight/SKILL.md`): how to write `otelsight.yaml` tests and fixtures,
  the lint, run, diff loop, and the rules otelsight keeps (no real personal data in fixtures, no
  skipped processors);
- the **Claude Code plugin**, which bundles both.

## Claude Code plugin

Install otelsight first ([Install](install.md)), then in Claude Code:

```
/plugin marketplace add otelsight/otelsight
/plugin install otelsight@otelsight
```

The plugin starts `otelsight mcp` and loads the skill when the work touches a Collector config.

## Other agents

- **MCP tools only**: any MCP client, set up as in [mcp](mcp.md).
- **The skill only**: copy `skills/otelsight/` into the agent's skills directory
  (`.claude/skills/` for Claude Code in one repository), or point the agent's rules file at
  `https://otelsight.io/llms.txt`.

## What stays deterministic

The agent decides what to change; otelsight decides whether it works. Every check is the same code
CI runs, with no model in it and no API key, and the PR comment shows the same numbers the agent
saw ([decision 47](decisions.md)).
