# Kurel package examples

These files follow the [Kurel Design](../design.md). Launcher does not build this format yet, so
nothing here has run. The build reports are the expected output, written by hand.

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
| `build-report.txt` | The expected build reports, refusals included. |
