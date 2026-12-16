# mcp-client-setup Specification

## Purpose
TBD - created by archiving change add-chatgpt-desktop-support. Update Purpose after archive.
## Requirements
### Requirement: Codex host clients are named together
The init wizard and setup docs SHALL present the Codex config entry as serving both Codex CLI and the ChatGPT desktop app, and the docs SHALL state that ChatGPT on the web cannot use a local nano-brain server.

#### Scenario: Wizard prompt
- **WHEN** `nano-brain init` offers to configure the Codex config
- **THEN** the prompt names Codex CLI and the ChatGPT desktop app

#### Scenario: Setup docs
- **WHEN** a user reads the setup guide
- **THEN** it explains the shared config file, manual setup in the ChatGPT desktop app and the web limitation

