module github.com/jroedel/scanner

// The Go release, to the patch, and on purpose (as drop-in forms). CI installs
// exactly what this line says (setup-go reads go.mod), so `go 1.26` would build
// against the first 1.26 release and govulncheck would report every standard
// library advisory fixed since. go-version.yml raises it when a 1.26 patch
// release ships. One directive and no toolchain line: .claude/skills/writing-go.
go 1.26.11

require (
	github.com/BurntSushi/toml v1.6.0
	golang.org/x/net v0.63.0
)

require (
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/telemetry v0.0.0-20261116191925-e77a43154acb // indirect
	golang.org/x/tools v0.53.0 // indirect
	golang.org/x/vuln v1.10.0 // indirect
)

tool golang.org/x/vuln/cmd/govulncheck
