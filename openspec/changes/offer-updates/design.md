## Decisions

1. **npm decides which version is available, not GitHub.** The GitHub release exists some minutes before npm can install it.
2. **The changelog comes from the release feed, not the GitHub API.** The API allows 60 anonymous requests an hour per address, and shared addresses use that up. The feed holds 10 releases; the command links to the rest.
3. **The notice carries version numbers only.** Text from the network must not become agent instructions. Versions must match three numbers. The command prints the changelog as indented, shortened lines marked as quoted text, because agents read it and anyone can write a pull request title.
4. **The notice goes into the MCP instructions.** Claude Code acts on it. Codex shows neither the instructions to its model, nor did it pass on the same text in tool results in 3 of 3 sessions, so tool results stay unchanged.
5. **The declined version is stored in `~/.nano-brain/update-skipped`.** The server reads it for each client, so a no ends the question in every session at once. An unanswered question comes back in the next session.
6. **Without a terminal the command installs only with `--yes`.** Old notes tell agents to run `nano-brain update` to refresh indexes; that must not install anything.
7. **The new binary must report the expected version before the restart.** A failed download leaves the old server running.
8. **Only a server that launchd runs is restarted.** `nano-brain restart` drops the flags and the config the server was started with, so it could bring the server back on another database or not at all, and it trusts a PID file that may be stale.
9. **The launchd job must be the server or its parent.** launchd names the job in `XPC_SERVICE_NAME`, but every process below a job inherits that name. The command compares the PID of the job with the server before it restarts anything.
10. **A server that runs another copy stops the command before the install.** Otherwise each yes would restart it without updating it.
11. **A yes or no names its version.** Releases can be minutes apart, and a yes must not install a version whose changelog the user has not seen.

## Risks / Trade-offs

- A restart runs pending migrations and a full first scan.
- An update from a version without `launchd_service` cannot restart a launchd server; the command says so.
