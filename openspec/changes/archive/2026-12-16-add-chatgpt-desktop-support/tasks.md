## 1. Tests first (red)

- [x] 1.1 `TestServerInstructions`. Scenarios: Client initializes, Self-contained opening
- [x] 1.2 `TestServerInstructionsNameRegisteredTools`. Scenario: Tool names stay valid
- [x] 1.3 Codex prompt test asserts "ChatGPT desktop app". Scenario: Wizard prompt
- [x] 1.4 Red run in `.omc/state/803/red.txt`

## 2. Implementation

- [x] 2.1 `ServerInstructions` constant and `ServerOptions.Instructions`
- [x] 2.2 `codexClientLabel` in the Codex wizard strings
- [x] 2.3 `docs/SETUP_AGENT.md` client list and ChatGPT desktop section. Scenario: Setup docs
- [x] 2.4 Green run in `.omc/state/803/green.txt`

## 3. Gates, E2E, archive

- [x] 3.1 gofmt, vet, build, `-race -count=3 ./internal/mcp/ ./cmd/nano-brain/`, short suite, integration suite, `git diff --check`
- [x] 3.2 E2E: old vs new initialize on `:3199`, plus a ChatGPT desktop thread against the new server
- [x] 3.3 `openspec archive add-chatgpt-desktop-support -y` and validate
