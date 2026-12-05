# Scanner

Scan from the network's scanners to this computer in one click. Scanner finds
the scanners on the network, keeps a Document and an Image profile (and any
you add), and, when Tesseract is installed, makes every document scan a
searchable PDF. It runs on Ubuntu, installs itself on its first run, and keeps
itself up to date from signed releases.

What it does is decided in [`docs/`](docs/README.md). Today it is the
skeleton ([`docs/01`](docs/01-overview.md), "Order of work", step 1): it
installs itself, shows its pages, and updates itself. It can't scan yet.

## Installing

Download `scanner-linux-amd64` from the
[latest release](https://github.com/jroedel/scanner/releases/latest), then:

```sh
chmod +x scanner-linux-amd64
./scanner-linux-amd64
```

It installs itself in `~/.local/bin`, adds Scanner to the list of
applications, and opens it in the browser. No `sudo`, no package.

## Developing

Go, at the version in `go.mod`. `make help` lists every target; the ones
used most:

```sh
make dev-tools   # gopls and staticcheck, pinned
make test        # the tests, with -race, and the lint
make run         # the program on a development config in local/, never the real one
```

`CLAUDE.md` is how this repository is worked in, by people and by agents.
