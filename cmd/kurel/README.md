# kurel (binary entrypoint)

Package `main` is the `kurel` binary entrypoint; it simply calls
`pkg/cmd/kurel.Execute()`. There is no API surface here. `kurel` builds a
`Package` document and its input values into static Kubernetes manifests.

User-facing CLI usage is documented in the
[kurel CLI reference](../../pkg/cmd/kurel).

The package comment is in `doc.go`; it gives the same one-line purpose.
