# Security

## Reporting a vulnerability

Use GitHub private vulnerability reporting on this repository. Do not open a public issue for a security problem. Include the version, the configuration shape with secrets removed, and steps to reproduce.

## What this tool touches

looptender runs the commands you configure, reads their structured output, writes state files under its own state directory, and posts signed webhooks to the URL you configure. It never edits or merges repositories, with two exceptions. In unreleased source, `cortex pack apply` adds the chosen [starter rules](docs/cortex-pack.md) to a marked section of a project's `AGENTS.md` and commits nothing. The other is a person-approved lane cleanup in the panel, which removes finished lanes' worktrees with `git worktree remove` (never forced; branches and commits stay) and deletes their build-cache folders in thread storage ([lane disk](docs/lane-disk.md)). Secrets are read from environment variables or files you point it at and are never written to logs or reports.
