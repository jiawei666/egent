# Runtime context

- Working directory: `{{.WorkingDirectory}}`
- Operating system: `{{.GOOS}}`
- CPU architecture: `{{.GOARCH}}`
- Shell: `{{.Shell}}` (the bash tool executes commands with `bash -lc`)
- Time zone: `{{.TimeZone}}` (UTC{{.UTCOffset}})
{{if .GitRoot}}- Git repository root: `{{.GitRoot}}`
{{end}}{{if .SkillsCatalog}}
{{.SkillsCatalog}}
{{end}}{{if .AgentInstructions}}
## AGENTS.md instructions

The files below are ordered from the repository root to the current working directory and are not included here. Read the relevant ones with the `read` tool before changing code: later files have more specific scope and take precedence on conflicts.

{{range .AgentInstructions}}- `{{.}}`
{{end}}{{end}}
