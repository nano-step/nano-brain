## ADDED Requirements

### Requirement: A newer version is offered through the MCP instructions
While npm has a version newer than the running server and the user has not declined it, the server SHALL add a notice to the instructions of every MCP client that connects. It SHALL NOT check for development builds, in containers, in serve-only mode or when `updates.check` is false.

#### Scenario: Newer version
- **WHEN** a client connects after the server found a newer version
- **THEN** the instructions name both versions and tell the agent to ask the user

#### Scenario: Declined version
- **WHEN** the user declined that version or a later one
- **THEN** the instructions carry no notice

#### Scenario: npm unreachable
- **WHEN** the check fails
- **THEN** the server keeps running and checks again after an hour

### Requirement: Nothing is installed without consent
`nano-brain update` SHALL install only after the user answers yes or with `--yes`.

#### Scenario: A newer version replaced the one that was shown
- **WHEN** the command runs with `--yes <version>` and npm has another latest version
- **THEN** it installs nothing and exits with an error

#### Scenario: No terminal
- **WHEN** the command runs without a terminal and without `--yes`
- **THEN** it installs nothing and exits with an error

### Requirement: Only a verified server is restarted
The command SHALL restart the server only after the installed binary reports the expected version, and only when the launchd job it names is the server or its parent.

#### Scenario: Server not run by launchd
- **WHEN** the server was started with `serve -d`, in a terminal or below an unrelated launchd job
- **THEN** the command leaves it running and says to restart it

#### Scenario: Server runs another copy
- **WHEN** the server runs another executable than the one the command would update
- **THEN** the command installs nothing and exits with an error

#### Scenario: npm fails or the old binary stays
- **WHEN** the install fails or the binary reports another version
- **THEN** the command exits with an error and does not restart the server
