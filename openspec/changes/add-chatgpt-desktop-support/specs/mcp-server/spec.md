## ADDED Requirements

### Requirement: Server instructions on initialize
The MCP server SHALL return non-empty `instructions` in its initialize result. The text before the first blank line SHALL be at most 512 characters and SHALL explain how to choose a workspace with `memory_workspaces_resolve`, including `covered_by`, the `memory_workspaces_list` fallback when no project path is known, and the case where the project is not indexed. Every tool name in the instructions SHALL be a registered tool.

#### Scenario: Client initializes
- **WHEN** an MCP client sends initialize
- **THEN** the result carries the nano-brain instructions

#### Scenario: Self-contained opening
- **WHEN** a client reads only the first 512 characters of the instructions
- **THEN** it has the workspace selection rule and the first tool to use

#### Scenario: Tool names stay valid
- **WHEN** the instructions mention a `memory_*` tool
- **THEN** that tool is registered on the server
