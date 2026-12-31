# hello-web

A small web service with a configuration file and one address. Start here, and start from it for an
application that keeps no data. The image `ghcr.io/example/hello` stands for your own.
[All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/hello-web --profile examples/cluster-profiles/dev.yaml -n hello
```

## What comes out

It writes: `Deployment`, `Service`, `ServiceAccount`, `ConfigMap`, `Ingress`.

The `Deployment` runs the web service, and the `ConfigMap` holds its configuration file. The `Service`
and the `Ingress` serve it at `https://hello.dev.example.internal`.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: hello
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: hello.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: hello
    launcher.gokure.dev/component: hello-web
    launcher.gokure.dev/part: hello-web
  name: hello-web
  namespace: hello
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: hello
      launcher.gokure.dev/component: hello-web
      launcher.gokure.dev/part: hello-web
  strategy: {}
  template:
    metadata:
      annotations:
        checksum/hello-web-config: db13db189ddbe60d721159e818a9267947bbbd2ff284aabc8100b033dbd1cc26
      labels:
        app.kubernetes.io/component: web
        app.kubernetes.io/instance: hello
        app.kubernetes.io/name: hello.example.org
        launcher.gokure.dev/application: hello
        launcher.gokure.dev/component: hello-web
        launcher.gokure.dev/part: hello-web
    spec:
      containers:
      - env:
        - name: PUBLIC_URL
          value: https://hello.dev.example.internal
        image: ghcr.io/example/hello:1.4.0
        name: hello-web
        ports:
        - containerPort: 8080
          name: http
          protocol: TCP
        resources:
          limits:
            memory: 128Mi
          requests:
            cpu: 100m
            memory: 128Mi
        volumeMounts:
        - mountPath: /etc/hello
          name: config
      serviceAccountName: hello-web
      volumes:
      - configMap:
          name: hello-web-config
        name: config
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: hello
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: hello.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: hello
    launcher.gokure.dev/component: hello-web
    launcher.gokure.dev/part: hello-web
  name: hello-web
  namespace: hello
spec:
  ports:
  - name: http
    port: 8080
    protocol: TCP
    targetPort: 8080
  selector:
    launcher.gokure.dev/application: hello
    launcher.gokure.dev/component: hello-web
    launcher.gokure.dev/part: hello-web
  type: ClusterIP
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: hello
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: hello.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: hello
    launcher.gokure.dev/component: hello-web
    launcher.gokure.dev/part: hello-web
  name: hello-web
  namespace: hello
---
apiVersion: v1
data:
  config.yaml: |
    greeting: Hello
    logLevel: info
kind: ConfigMap
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: hello
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: hello.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: hello
    launcher.gokure.dev/component: hello-web
    launcher.gokure.dev/part: hello-web
  name: hello-web-config
  namespace: hello
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  annotations:
    cert-manager.io/cluster-issuer: office-ca
    nginx.ingress.kubernetes.io/force-ssl-redirect: "true"
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: hello
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: hello.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: hello
    launcher.gokure.dev/component: hello-web
    launcher.gokure.dev/part: hello-web
  name: hello-web
  namespace: hello
spec:
  ingressClassName: nginx
  rules:
  - host: hello.dev.example.internal
    http:
      paths:
      - backend:
          service:
            name: hello-web
            port:
              number: 8080
        path: /
        pathType: Prefix
  tls:
  - hosts:
    - hello.dev.example.internal
    secretName: hello-web-tls
```

</details>

## The package

- `inputs`: what you may change, each with a default or worked out for you.
- `locals`: the host name, from `host` or from the cluster's own domain.
- `components`: one web service.
- `traits`: the configuration file, and the address from outside. The profile decides whether that
  becomes an `Ingress` or an `HTTPRoute`.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/hello-web/package.yaml"}
# Kurel package format, design docs/kurel/design.md: `kurel build` and `kurel validate` read it.
# Reference package 1: a simple web application with exposure and configuration.
# Uses only first-release features (design section 14).
# Builds on dev, gateway-certmanager-aws and prod of examples/cluster-profiles/. On getting-started,
# minimal and nginx-certmanager-vault add --values examples/hello-web/examples/production.yaml.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: hello.example.org
  version: v1.0.0
  description: A small web application with its configuration and one route.
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/hello
        tag: 1.4.0
    replicas:
      type: integer
      default: 1
    memory:
      type: string
      default: 128Mi
    exposure:
      type: class
      of:
        - gateway.networking.k8s.io/v1/Gateway
        - networking.k8s.io/v1/IngressClass
      default: internal
      description: Who reaches the application (public or internal)
    host:
      type: string
      description: Host name; default hello.<domain of the exposure>
    greeting:
      type: string
      default: Hello
    logLevel:
      type: string
      default: info
      enum:
        - debug
        - info
        - warn

  locals:
    - name: host                    # platform.domain takes the class input itself
      expr: "${ inputs.host != null ? inputs.host : 'hello.' + platform.domain(inputs.exposure, 'localtest.me') }"

  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        replicas: "${ inputs.replicas }"
        port: 8080
        resources:
          requests:
            memory: "${ inputs.memory }"
        env:
          - name: PUBLIC_URL
            value: "${ 'https://' + locals.host }"
      traits:
        - type: configmap@v1          # ConfigMap hello-web-config; checksum/ added by the build (8.4)
          properties:
            name: config
            mountPath: /etc/hello
            data:
              config.yaml: "${ yaml.encode({'greeting': inputs.greeting, 'logLevel': inputs.logLevel}) }"
        - type: expose@v1             # Ingress or HTTPRoute, as the profile's class says
          properties:
            class: "${ inputs.exposure }"
            hostnames:
              - "${ locals.host }"

  examples:
    laptop:
      values:
        - examples/laptop.yaml
      profile: examples/kind-profile.yaml
    production:
      values:
        - examples/production.yaml
      profile: examples/production-profile.yaml
```

</details>

## Cluster profiles

It builds on `dev`, `gateway-certmanager-aws` and `prod`. The application is internal unless you say
otherwise, and `getting-started`, `minimal` and `nginx-certmanager-vault` have no `internal` address. A
values file makes it public:

```yaml {file="examples/hello-web/examples/production.yaml"}
# What a user writes to install hello for the public, with two replicas. Everything else comes from the
# package defaults and the platform file. The example "production" builds it on production-profile.yaml.
exposure: public
replicas: 2
```

```bash
kurel build examples/hello-web --profile examples/cluster-profiles/minimal.yaml -n hello \
  --values examples/hello-web/examples/production.yaml
```

For your own cluster, [write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Three copies.**

```bash
kurel build examples/hello-web --profile examples/cluster-profiles/dev.yaml -n hello --set replicas=3
```

The `Deployment` asks for three, and spreads them over the nodes:

```yaml {shows="part"}
  replicas: 3
```

**Another greeting.**

```bash
kurel build examples/hello-web --profile examples/cluster-profiles/dev.yaml -n hello --set greeting=Hallo
```

The configuration file changes, and with it a checksum on the pods, so they restart:

```yaml {shows="part"}
    greeting: Hallo
```

**Public, on the production cluster.**

```bash
kurel build examples/hello-web --profile examples/cluster-profiles/prod.yaml -n hello \
  --values examples/hello-web/examples/production.yaml
```

That cluster has a Gateway, so the address is an `HTTPRoute`:

```yaml {shows="part"}
kind: HTTPRoute
```
