# Test coverage

Statement coverage, measured the plain way:

    go test -race -coverprofile=cover.out ./...
    go tool cover -func=cover.out

Target: 90% overall, 100% for input parsing and the write guards (`internal/wow`
Lua/TOC/WTF parsers, `ValidateName`, `ValidateRelPath`, `WriteFileSafely`,
`internal/server` scope and write guards).

## Exclusions

Nothing is filtered out of the profile. The code that stays uncovered is:

| Where | Why |
| --- | --- |
| `internal/wow/install.go` `Candidates()`, the `windows`, `darwin` and WSL `/mnt/<letter>` branches | OS-specific search paths; they only run on those systems. |
| `internal/wow/running.go` `WoWRunning()` `windows` branch, `IsWSL()` non-Linux return | OS-specific; only run on Windows or non-Linux systems. |
| `internal/wow/fs.go` `WriteFileSafely()` error from closing the temp file | `Close` on a file that was just written cannot be made to fail on a real file system. |
