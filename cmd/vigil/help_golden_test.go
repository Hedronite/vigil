package main

// helpGoldens is every help text as the binary prints it. They are source and
// not files under testdata: the repository scrub reads any dotted name in a
// fixture as a hostname, and help names the documents, such as vigil.summary.
var helpGoldens = map[string]string{
	"root": `Vigil reads named backends (Prometheus, Grafana) and authority documents
through names in its config. No command takes a URL, a selector or PromQL.

Usage:
  vigil [flags]
  vigil [command]

Available Commands:
  gate        Decide whether the subjects you need are fit and fresh
  grafana     Check the named Grafana backend
  help        Help about any command
  prom        Query the named Prometheus backend
  serve       Listen for vigil.summary/v0 over HTTP
  sources     List the configured backends and their reachability
  summary     Print vigil.summary/v0 from what the mesh published
  validate    Validate config and optional overlay without probing
  version     Print the version, the commit and the Go runtime

Flags:
      --config string    path to the vigil.config/v0 file
  -h, --help             help for vigil
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)

Use "vigil [command] --help" for more information about a command.
`,
	"gate": `Decide whether the subjects named by --needs may be used, and print one
vigil.gate/v0 document. A subject is kind:name, where kind is host, cluster,
authority or source. A subject the summary does not name fails, a colour
worse than --max-severity fails, and a stale source fails while
--require-fresh is set. The summary is read from a live Vigil (--url-file
with --token-file), built from the config (--config), or read from a saved
document (--from-summary): exactly one. The exit code is 0 when every
subject passes and 2 when one does not, and the document is printed either
way.

Usage:
  vigil gate [flags]

Flags:
      --from-summary string   path to a saved vigil.summary/v0 document
  -h, --help                  help for gate
      --max-severity string   the worst colour a subject may carry: green or yellow (default "green")
      --needs strings         a subject to require, kind:name where kind is host, cluster, authority or source; repeatable and comma-separated
      --require-fresh         fail a subject whose source is stale (default true)
      --token-file string     path to the read token file of a live Vigil
      --url-file string       path to a file holding the base URL of a live Vigil

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"summary": `Print vigil.summary/v0 for the configured authorities and informational
sources. Simplex's probe document and Augur's verdict combine into overall.
Scry's status file and each Cubit host add source rows and data blocks that
never colour it. This command reads files only, so a pushed authority or
Cubit host is unavailable here. The exit code is the verdict: 0 GREEN,
1 YELLOW, 2 RED, and 4 when no authority could be read.

Usage:
  vigil summary [flags]

Flags:
  -h, --help   help for summary

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"simplex": `Alias of vigil summary, kept through v0

Usage:
  vigil simplex [flags]
  vigil simplex [command]

Available Commands:
  summary     Print vigil.summary/v0 from what the mesh published

Flags:
  -h, --help   help for simplex

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)

Use "vigil simplex [command] --help" for more information about a command.
`,
	"simplex-summary": `Print vigil.summary/v0 for the configured authorities and informational
sources. Simplex's probe document and Augur's verdict combine into overall.
Scry's status file and each Cubit host add source rows and data blocks that
never colour it. This command reads files only, so a pushed authority or
Cubit host is unavailable here. The exit code is the verdict: 0 GREEN,
1 YELLOW, 2 RED, and 4 when no authority could be read.

Usage:
  vigil simplex summary [flags]

Flags:
  -h, --help   help for summary

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"serve": `Start the HTTP listener that serves vigil.summary/v0 and related
read routes. The bind address comes from the config listen field.

Usage:
  vigil serve [flags]

Flags:
      --allow-nonloopback   permit a listen address that is not loopback
  -h, --help                help for serve

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"sources": `List the configured backends and their reachability

Usage:
  vigil sources [flags]

Flags:
  -h, --help   help for sources

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"validate": `Validate config and optional overlay without probing

Usage:
  vigil validate [flags]

Flags:
  -h, --help   help for validate

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"version": `Print the version, the commit and the Go runtime

Usage:
  vigil version [flags]

Flags:
  -h, --help   help for version

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"prom": `Query the named Prometheus backend

Usage:
  vigil prom [flags]
  vigil prom [command]

Available Commands:
  query       Run one named query from the config
  targets     List scrape targets: host slug, health, last scrape

Flags:
  -h, --help   help for prom

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)

Use "vigil prom [command] --help" for more information about a command.
`,
	"prom-targets": `List scrape targets: host slug, health, last scrape

Usage:
  vigil prom targets [flags]

Flags:
  -h, --help   help for targets

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"prom-query": `Run one named query from the config. The name is the only handle:
there is no free-form PromQL. --host fills the {{.host}} placeholder.

Usage:
  vigil prom query <name> [flags]

Flags:
  -h, --help          help for query
      --host string   host slug for the {{.host}} placeholder

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
	"grafana": `Check the named Grafana backend

Usage:
  vigil grafana [flags]
  vigil grafana [command]

Available Commands:
  health      Call the Grafana health endpoint (a source, never a verdict)

Flags:
  -h, --help   help for grafana

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)

Use "vigil grafana [command] --help" for more information about a command.
`,
	"grafana-health": `Call the Grafana health endpoint (a source, never a verdict)

Usage:
  vigil grafana health [flags]

Flags:
  -h, --help   help for health

Global Flags:
      --config string    path to the vigil.config/v0 file
      --json             print the document alone on stdout
      --now string       pin the clock to an RFC 3339 time (tests and deterministic renders)
      --overlay string   path to the vigil.overlay/v0 file (backend addresses)
`,
}
