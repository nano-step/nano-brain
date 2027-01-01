# Agent Skills

This directory contains [skills](https://docs.claude.com/en/docs/claude-code/skills) that teach AI coding agents (Claude Code, OpenCode, MCP-aware tools) how to use nano-brain effectively.

## Available

| Skill | Purpose |
|---|---|
| [`nano-brain/`](./nano-brain/SKILL.md) | When to call the nano-brain MCP tools and how to set up a project. CLI and HTTP recipes are in `references/` |

## Install

`nano-brain install` copies the `nano-brain` skill for Claude Code, Codex, Pi and omp. `nano-brain uninstall` removes it. The folder is built into the binary by `skills.go`.

For other agents, copy the folder into the agent's skills folder:

```bash
cp -r skills/nano-brain ~/.config/opencode/skills/
```

## Contribute

To add a new skill or update an existing one:

1. Branch off `master`
2. Edit `skills/<name>/SKILL.md` (and `references/*.md` if multi-file)
3. Open a PR

Skills follow the `name + description + body` contract — frontmatter `description` is the trigger string an agent matches against to decide when to load the skill, so keep it specific and discoverable.
