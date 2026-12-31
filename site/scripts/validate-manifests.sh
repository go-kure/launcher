#!/usr/bin/env bash
# validate-manifests.sh — Builds a representative subset of the examples and
# validates the generated manifests against fluxcd/flux-schema's `default`
# (embedded) catalog plus its `ecosystem` catalog (fetched from
# schemas.fluxoperator.dev — network access required).
#
# Scope: the Application documents of pkg/kurel/testdata/applications, rendered
# through the library by internal/tools/renderapp against the profiles of
# examples/cluster-profiles (go-kure/launcher#292): 15 of the 16 numbered ones,
# and s3-access and workload-model, which use the models that ship in the
# binary. Then the packages examples/custom-component, custom-model, custom-trait
# and redis-trait, built with `kurel build`, and examples/hello-web and notes on
# the dev and prod profiles. One is deliberately excluded, and echoed below:
#   - 12-daemonset.yaml: mounts a hostPath volume, which is default-deny. No
#     EnvironmentPolicy is supplied, transform normalizes that to NoopPolicy
#     (pkg/oam/transform.go), and NoopPolicy.AllowHostPathVolumes() is false
#     (pkg/oam/policy.go), so enforceHostPathVolumes rejects it
#     (pkg/oam/builtin/components/enforce.go). That is by design, not a bug: the
#     example demonstrates the node-agent shape, and building it needs a policy.
#
# Two kinds are schema-skipped rather than excluded outright:
#   - 15-passthrough-minimal.yaml's SparkApplication is deliberately minimal (it
#     demonstrates the `passthrough` extension point, not a deployable resource) and
#     fails schema validation by design. Skipped via --skip-kind, not silently
#     dropped from the fixture set.
#   - workload-model/app.yaml's VolSync ReplicationSource has no schema in the
#     flux-schema catalogs ("no schema for kind ReplicationSource"), so the validator
#     can say nothing about it. Skipped via --skip-kind, with the rest of the
#     example validated.
# The BatchJob of custom-component is a kind of the example's own, skipped too.
#
# Usage: bash site/scripts/validate-manifests.sh
# (invoked via `make validate-manifests`, which builds bin/kurel and
#  bin/renderapp first)

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$REPO_ROOT"

KUREL_BIN="${KUREL_BIN:-bin/kurel}"
RENDERAPP_BIN="${RENDERAPP_BIN:-bin/renderapp}"

# The sole pin site for the flux-schema plugin (ci.yml's validate-manifests job
# used to pre-warm the same version via a `plugins: schema@<version>` input;
# that was deleted as redundant — ensure_schema_plugin() below already installs
# on mismatch). Tracked by the flux-schema-plugin customManager in renovate.json.
SCHEMA_PLUGIN_VERSION="0.18.1"

# app.yaml -> cluster-profile pairs (the table of the Application documents'
# README), skipping the exclusion noted above. 14-full-stack.yaml needs its
# table-listed profile: it asks for `class: internal`, which only that one serves.
# A value may name more than one profile: 16-expose-paths.yaml is one file for
# both class types.
APPS=pkg/kurel/testdata/applications
declare -A APP_PROFILE=(
  [01-webservice-minimal.yaml]=minimal
  [02-webservice-with-expose.yaml]=minimal
  [03-webservice-with-tls.yaml]=nginx-certmanager-vault
  [04-webservice-full.yaml]=nginx-certmanager-vault
  [05-worker-minimal.yaml]=minimal
  [06-worker-with-traits.yaml]=nginx-certmanager-vault
  [07-cronjob-minimal.yaml]=minimal
  [08-cronjob-full.yaml]=nginx-certmanager-vault
  [09-postgresql-minimal.yaml]=minimal
  [10-postgresql-ha.yaml]=minimal
  [11-helm.yaml]=minimal
  [13-statefulset.yaml]=minimal
  [14-full-stack.yaml]=gateway-certmanager-aws
  [15-passthrough-minimal.yaml]=minimal
  [16-expose-paths.yaml]="nginx-certmanager-vault gateway-certmanager-aws"
  [s3-access/app.yaml]=minimal
  [workload-model/app.yaml]=minimal
)

echo "Skipping 12-daemonset.yaml: mounts a hostPath volume, which is default-deny under NoopPolicy (by design — no EnvironmentPolicy is supplied)"

for bin in "$KUREL_BIN" "$RENDERAPP_BIN"; do
  if [[ ! -x "$bin" ]]; then
    echo "ERROR: $bin not found or not executable — run 'make build-kurel build-renderapp' first" >&2
    exit 1
  fi
done

# Ensure the flux-schema plugin is installed at the pinned version. A stale
# locally-installed plugin would otherwise silently pass a presence-only check and
# validate against different catalog rules than CI.
ensure_schema_plugin() {
  if ! command -v flux >/dev/null; then
    echo "ERROR: flux CLI not found — install via mise (see mise.toml)" >&2
    exit 1
  fi
  local installed
  installed="$(flux plugin list | awk -F'\t' '$1 ~ /^schema[[:space:]]*$/ {gsub(/[[:space:]]+$/, "", $2); print $2}')"
  if [[ "$installed" != "$SCHEMA_PLUGIN_VERSION" ]]; then
    echo "Installing flux-schema plugin ${SCHEMA_PLUGIN_VERSION} (found: ${installed:-none})..."
    flux plugin install "schema@${SCHEMA_PLUGIN_VERSION}"
  fi
}
ensure_schema_plugin

OUTDIR="$(mktemp -d)"
trap 'rm -rf "$OUTDIR"' EXIT

fail=0
for app in "${!APP_PROFILE[@]}"; do
  slug="${app%/app.yaml}"
  slug="${slug%.yaml}"
  read -ra profiles <<<"${APP_PROFILE[$app]}"
  for profile in "${profiles[@]}"; do
    echo "Rendering $APPS/$app (profile: $profile)..."
    if ! "$RENDERAPP_BIN" "$APPS/$app" "examples/cluster-profiles/$profile.yaml" >"$OUTDIR/$slug-$profile.yaml"; then
      echo "ERROR: rendering $APPS/$app failed (profile: $profile)" >&2
      fail=1
    fi
  done
done

for pkg in custom-component custom-model custom-trait redis-trait; do
  echo "Building the package examples/$pkg..."
  if ! "$KUREL_BIN" build "examples/$pkg" --profile "examples/$pkg/examples/cluster-profile.yaml" -f "$OUTDIR/$pkg.yaml"; then
    echo "ERROR: kurel build failed for examples/$pkg" >&2
    fail=1
  fi
done

# The reference packages install on the two shared profiles, the production one
# with the values a user writes for it.
for pkg in hello-web notes; do
  for env in dev prod; do
    values=()
    if [[ "$env" == prod ]]; then
      values=(--values "examples/$pkg/examples/production.yaml")
    fi
    echo "Building the package examples/$pkg (profile: $env)..."
    if ! "$KUREL_BIN" build "examples/$pkg" --profile "examples/cluster-profiles/$env.yaml" "${values[@]}" -f "$OUTDIR/$pkg-$env.yaml"; then
      echo "ERROR: kurel build failed for examples/$pkg (profile: $env)" >&2
      fail=1
    fi
  done
done

if [[ "$fail" -ne 0 ]]; then
  echo "ERROR: one or more examples failed to build; skipping schema validation" >&2
  exit 1
fi

echo "Validating generated manifests under $OUTDIR against flux-schema (default + ecosystem catalogs)..."
if ! flux schema validate "$OUTDIR" \
  --schema-location default \
  --schema-location ecosystem \
  --skip-kind sparkoperator.k8s.io/v1beta2/SparkApplication \
  --skip-kind volsync.backube/v1alpha1/ReplicationSource \
  --skip-kind example.gokure.dev/v1alpha1/BatchJob \
  --verbose; then
  echo "ERROR: flux schema validate reported one or more invalid resources" >&2
  exit 1
fi

echo "All generated manifests are schema-valid."
