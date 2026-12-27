# Kurel package examples

These files follow the [Kurel Design](../design.md). `kurel build` and `kurel validate` read this
format, through the library's `kurel.Build`. The build reports are the expected output, written by
hand; a test checks that they carry the refusals `Build` gives.

| Path | What it holds |
|---|---|
| `hello-web/` | A small web application with its configuration and one route. |
| `notes/` | A web application with PostgreSQL, a persistent volume, secrets and monitoring. |
| `profiles/` | Two Cluster Profiles both packages build against: a production and a development cluster. |

Each package directory holds:

| Path | What it holds |
|---|---|
| `kurel/` | The package: `package.yaml`, and under `examples/` the values and profile that `kurel validate` builds. |
| `values/` | What a user writes to install the package on each of the two clusters. |
| `build-report.txt` | What `kurel describe` prints for the package and for an install on each cluster, run by a test, and the refusals. |
