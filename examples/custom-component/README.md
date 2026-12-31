# custom-component

A component for your own custom resource, here a `BatchJob` that an operator on the cluster runs. Start
from it when your application is one object of a kind kurel does not know.
[All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/custom-component \
  --profile examples/custom-component/examples/cluster-profile.yaml -n analytics
```

## What comes out

It writes: `BatchJob`.

The properties of the component become the `spec` of the object.

```yaml {shows="stdout"}
apiVersion: example.gokure.dev/v1alpha1
kind: BatchJob
metadata:
  labels:
    app.kubernetes.io/component: nightly
    app.kubernetes.io/instance: reports
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: reports.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: reports
    launcher.gokure.dev/component: reports-nightly
    launcher.gokure.dev/part: reports-nightly
  name: reports-nightly
  namespace: analytics
spec:
  env:
  - name: REPORT_DATE
    value: yesterday
  image: registry.example.com/reports:1.4.2
  mode: batch
  parallelism: 4
  port: 8080
  resources:
    cpu: 500m
    memory: 1Gi
```

## The package

It has one component, of the type `batchjob.example.gokure.dev@v1alpha1`.

```yaml {file="examples/custom-component/package.yaml"}
# A package with one component of the type definitions/batchjob.yaml declares. Its properties are
# the BatchJob's spec, checked against the pinned CRD.
# Builds only on its own profile, examples/cluster-profile.yaml: no shared profile offers the BatchJob API.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: reports.example.org
  version: v1.0.0
spec:
  inputs:
    image:
      type: image
      default:
        registry: registry.example.com
        repository: reports
        tag: 1.4.2

  components:
    - id: nightly
      type: batchjob.example.gokure.dev@v1alpha1
      properties:
        image: "${ inputs.image.ref }"
        mode: batch
        parallelism: 4
        port: 8080
        resources:
          cpu: 500m
          memory: 1Gi
        env:
          - name: REPORT_DATE
            value: yesterday

  examples:
    analytics:
      profile: examples/cluster-profile.yaml
      namespace: analytics
```

A `ComponentDefinition` in the package's `definitions/` directory declares that type. It names the
custom resource definition (CRD) to check against, and pins that file by its SHA-256:

```yaml {file="examples/custom-component/definitions/batchjob.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: ComponentDefinition
metadata:
  # The component type the definition adds, batchjob.example.gokure.dev@v1alpha1 in full.
  name: batch-job
spec:
  emits:
    apiVersion: example.gokure.dev/v1alpha1
    kind: BatchJob
  schema:
    # A path from the package root, and the SHA-256 of that file. A build refuses a CRD
    # whose digest differs.
    crd: definitions/crds/batchjob.yaml
    sha256: cfb60f39a4e9a865e50e0e0a4d176aff45c02d69a7cb87318ef0041de243df36
  # The classes of field this definition was checked for: the CRD was read for each. A build
  # under a policy that bounds a class (a registry list, a replica maximum, a ban on explicit
  # secrets, the image reference level) refuses a definition that does not state that class.
  # A class the CRD has no field of is listed too: it says that none applies.
  markerClasses: [secret, image, url, replicas, storage, hostPath, resources, claimSpec]
  # The nodes that hold a field of one of those classes, as paths from the object root.
  # spec.image is an image reference, so the registry list and the image level apply to it.
  markers:
    - path: spec.image
      class: image
```

The CRD here is a small one, written for this example:

<details><summary>definitions/crds/batchjob.yaml</summary>

```yaml {file="examples/custom-component/definitions/crds/batchjob.yaml"}
# A small CustomResourceDefinition written for this example. It stands in for the file a
# real operator ships: copy that file next to the ComponentDefinition and pin its digest.
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: batchjobs.example.gokure.dev
spec:
  group: example.gokure.dev
  names:
    kind: BatchJob
    listKind: BatchJobList
    plural: batchjobs
    singular: batchjob
  scope: Namespaced
  versions:
  - name: v1alpha1
    served: true
    storage: true
    schema:
      openAPIV3Schema:
        type: object
        properties:
          apiVersion:
            type: string
          kind:
            type: string
          metadata:
            type: object
          spec:
            type: object
            required:
            - image
            - mode
            properties:
              image:
                type: string
                minLength: 1
              mode:
                type: string
                enum:
                - batch
                - stream
              parallelism:
                type: integer
                minimum: 1
                maximum: 64
              port:
                x-kubernetes-int-or-string: true
              resources:
                type: object
                properties:
                  cpu:
                    type: string
                  memory:
                    type: string
              env:
                type: array
                items:
                  type: object
                  required:
                  - name
                  properties:
                    name:
                      type: string
                    value:
                      type: string
```

</details>

The check reads the structure only: the CRD's CEL rules are not evaluated, and the object does not get
the API server's defaults. [Component definitions](/pkg/oam/definition/README.md) says what is checked.

## Cluster profiles

It builds on none of the shared profiles:

- every shared profile: none offers the `BatchJob` API.

Its own profile does:

```yaml {file="examples/custom-component/examples/cluster-profile.yaml"}
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: example
spec:
  # The cluster's controller for BatchJob objects: a package build refuses a kind the profile
  # does not serve.
  apis:
    - example.gokure.dev/v1alpha1/BatchJob
```

For your own cluster, list the API of your resource under `apis` in your
[platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Your own image.**

```bash
kurel build examples/custom-component \
  --profile examples/custom-component/examples/cluster-profile.yaml -n analytics \
  --set image=registry.example.com/reports:2.0.0
```

```yaml {shows="part"}
  image: registry.example.com/reports:2.0.0
```

**A second install under another name.**

```bash
kurel build examples/custom-component \
  --profile examples/custom-component/examples/cluster-profile.yaml -n analytics --name weekly
```

```yaml {shows="part"}
  name: weekly-nightly
```
