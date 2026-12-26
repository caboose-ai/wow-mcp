# Coverage notes for internal/server and cmd/wow-mcp

Measure the plain way (see the repository's COVERAGE.md for the target):

    go test -race -coverprofile=cover.out ./...
    go tool cover -func=cover.out

Nothing is filtered out of the profile. What stays uncovered:

| Where | Why |
| --- | --- |
| `cmd/wow-mcp/main.go` `main()` | Three lines of process wiring (signal context, stdio transport, `os.Exit`). `cli()` holds the logic and is fully tested. |
| `internal/server/tools_files.go` `insideAddon()` "escapes the addon folder" | Unreachable: `wow.ValidateRelPath` already refuses `..` and absolute paths, so the joined path cannot leave the folder. Kept as a second check. |
| `internal/server/tools_files.go` `addonFile()` `ReadAt` error | Needs a read error on a file that was just opened and stat-ed. |
| `internal/server/tools_read.go` `addon()` file walk `Info()` error | Needs a file that disappears between the directory read and its stat. |
| `internal/server/tools_read.go` `savedVariables()` `out.Variables = []string{}` | Dead guard: `SavedVariables.Names()` never returns nil. |
| `internal/server/tools_write.go` `savedVariableSet()` `DeletePath` error | Dead: `DeletePath` only fails on an empty path, and `ParsePath` never returns one. |

Known problem, not covered by a test on purpose: `wow_addon_file` and
`wow_addon_grep` follow symbolic links inside an addon folder (see the PR text).
