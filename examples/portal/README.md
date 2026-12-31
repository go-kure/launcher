# portal

A web application served over HTTPS. It teaches where the certificate comes from: the cluster sees to
it, or you bring your own in a Secret. The image `ghcr.io/example/portal` stands for your own.
[All examples](/examples/README.md).

## Build it

Run it from the top of a checkout of launcher: see [Build one](/examples/README.md#build-one).

```bash
kurel build examples/portal --profile examples/cluster-profiles/getting-started.yaml -n portal
```

`kurel` also tells you what to check:

```text {shows="messages"}
warning: component "portal-web" trait "expose": the IngressClass "traefik" names no controller, so launcher writes no HTTPS redirect annotation and the controller decides; if the class runs ingress-nginx, state controller: ingress-nginx on it
```

## What comes out

It writes: `Deployment`, `Service`, `ServiceAccount`, `Ingress`, `NetworkPolicy`.

The `Ingress` serves `https://portal.example.com`. Its annotation `cert-manager.io/cluster-issuer` asks
the cluster's issuer, Let's Encrypt on this profile, for a certificate, and cert-manager puts it in the
Secret `portal-web-tls`. The `NetworkPolicy` lets the cluster's router, Traefik here, reach the
application.

<details><summary>All manifests</summary>

```yaml {shows="stdout"}
apiVersion: apps/v1
kind: Deployment
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: portal
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: portal.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: portal
    launcher.gokure.dev/component: portal-web
    launcher.gokure.dev/part: portal-web
  name: portal-web
  namespace: portal
spec:
  replicas: 1
  selector:
    matchLabels:
      launcher.gokure.dev/application: portal
      launcher.gokure.dev/component: portal-web
      launcher.gokure.dev/part: portal-web
  strategy: {}
  template:
    metadata:
      labels:
        app.kubernetes.io/component: web
        app.kubernetes.io/instance: portal
        app.kubernetes.io/name: portal.example.org
        launcher.gokure.dev/application: portal
        launcher.gokure.dev/component: portal-web
        launcher.gokure.dev/part: portal-web
    spec:
      containers:
      - image: ghcr.io/example/portal:2.1.0
        name: portal-web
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
      serviceAccountName: portal-web
---
apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: portal
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: portal.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: portal
    launcher.gokure.dev/component: portal-web
    launcher.gokure.dev/part: portal-web
  name: portal-web
  namespace: portal
spec:
  ports:
  - name: http
    port: 8080
    protocol: TCP
    targetPort: 8080
  selector:
    launcher.gokure.dev/application: portal
    launcher.gokure.dev/component: portal-web
    launcher.gokure.dev/part: portal-web
  type: ClusterIP
---
apiVersion: v1
automountServiceAccountToken: false
kind: ServiceAccount
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: portal
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: portal.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: portal
    launcher.gokure.dev/component: portal-web
    launcher.gokure.dev/part: portal-web
  name: portal-web
  namespace: portal
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  annotations:
    cert-manager.io/cluster-issuer: letsencrypt
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: portal
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: portal.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: portal
    launcher.gokure.dev/component: portal-web
    launcher.gokure.dev/part: portal-web
  name: portal-web
  namespace: portal
spec:
  ingressClassName: traefik
  rules:
  - host: portal.example.com
    http:
      paths:
      - backend:
          service:
            name: portal-web
            port:
              number: 8080
        path: /
        pathType: Prefix
  tls:
  - hosts:
    - portal.example.com
    secretName: portal-web-tls
---
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  labels:
    app.kubernetes.io/component: web
    app.kubernetes.io/instance: portal
    app.kubernetes.io/managed-by: kurel
    app.kubernetes.io/name: portal.example.org
    app.kubernetes.io/version: 1.0.0
    launcher.gokure.dev/application: portal
    launcher.gokure.dev/component: portal-web
    launcher.gokure.dev/part: portal-web
  name: portal-web-allow-ingress-traffic
  namespace: portal
spec:
  ingress:
  - from:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: traefik
      podSelector:
        matchLabels:
          app.kubernetes.io/name: traefik
    ports:
    - port: 8080
      protocol: TCP
  podSelector:
    matchLabels:
      launcher.gokure.dev/application: portal
      launcher.gokure.dev/component: portal-web
  policyTypes:
  - Ingress
```

</details>

## The package

- `inputs`: the image, who reaches the application (`exposure`), the host name, and the name of your
  own certificate Secret.
- `locals`: the host name, worked out once: `portal.` and the domain the cluster gives for that
  exposure.
- `traits`: one of the two applies. `expose` asks the cluster for a route and leaves the certificate to
  it. `ingress` writes an `Ingress` that names your Secret.
- `examples`: the builds that `kurel validate` runs.

<details><summary>package.yaml</summary>

```yaml {file="examples/portal/package.yaml"}
# A web application served over HTTPS, with the cluster's certificate or your own.
# Builds on minimal, getting-started, nginx-certmanager-vault, gateway-certmanager-aws and prod of
# examples/cluster-profiles/; minimal has no certificate issuer, so there it serves plain HTTP.
# On dev add --values examples/portal/examples/internal.yaml.
apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: portal.example.org
  version: v1.0.0
  description: A web application served over HTTPS.
spec:
  inputs:
    image:
      type: image
      default:
        registry: ghcr.io
        repository: example/portal
        tag: 2.1.0
    exposure:
      type: class
      of:
        - gateway.networking.k8s.io/v1/Gateway
        - networking.k8s.io/v1/IngressClass
      default: public
      description: Who reaches the application (public or internal)
    host:
      type: string
      description: Host name; default portal.<domain of the exposure>
    certificateSecret:
      type: string
      default: ""
      description: A TLS Secret you made yourself; empty, the cluster sees to the certificate

  locals:
    - name: host
      expr: "${ inputs.host != null ? inputs.host : 'portal.' + platform.domain(inputs.exposure, 'localtest.me') }"

  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ inputs.image.ref }"
        port: 8080
      traits:
        - type: expose@v1             # the cluster sees to the certificate: its issuer or its Gateway
          when: "${ inputs.certificateSecret == '' }"
          properties:
            class: "${ inputs.exposure }"
            hostnames:
              - "${ locals.host }"
        - type: ingress@v1            # your own certificate: an Ingress that names your Secret
          when: "${ inputs.certificateSecret != '' }"
          properties:
            class: "${ inputs.exposure }"
            rules:
              - host: "${ locals.host }"
                paths:
                  - path: /
            tls:
              - hosts:
                  - "${ locals.host }"
                secretName: "${ inputs.certificateSecret }"

  examples:
    issuer:
      profile: examples/cluster-profile.yaml
    internal:
      values:
        - examples/internal.yaml
      profile: examples/dev-profile.yaml
    own-certificate:
      values:
        - examples/own-certificate.yaml
      profile: examples/cluster-profile.yaml
```

</details>

## Where the certificate comes from

The package is the same on every cluster. The profile decides, by the class it has for `exposure`.

- The class is an `IngressClass` and the cluster has an issuer: the `Ingress` asks the issuer that
  serves your `exposure`, as above. Where no issuer serves it, or the issuer does not cover the host
  name, the build fails and says so.
- The class is a `Gateway`: the `Gateway` holds the certificate. The package writes an `HTTPRoute` and
  asks for no certificate.
- The class is an `IngressClass` and the cluster has no issuer, as on `minimal`: the `Ingress` serves
  plain HTTP, and `kurel` warns you.

On a `Gateway`:

```bash
kurel build examples/portal --profile examples/cluster-profiles/prod.yaml -n portal
```

```yaml {shows="part"}
kind: HTTPRoute
```

## Your own certificate

Your certificate goes through the `ingress` trait and not through `expose`, because `expose` takes a
certificate from an issuer or a `Gateway` only.

Make the Secret from a certificate file and a key file, in the namespace of the application. Where that
namespace does not exist yet, make it first:

```bash {run="never"}
kubectl create namespace portal
kubectl create secret tls portal-certificate --cert=tls.crt --key=tls.key -n portal
```

Then name it, here with a values file that holds `certificateSecret: portal-certificate`:

```bash
kurel build examples/portal --profile examples/cluster-profiles/getting-started.yaml -n portal \
  --values examples/portal/examples/own-certificate.yaml
```

The `Ingress` uses your Secret:

```yaml {shows="part"}
    secretName: portal-certificate
```

It also gives `minimal` HTTPS.

This `Ingress` has a name of its own, `portal-web-ingress`. On an application that already runs, delete
the old one, or the two claim the same host: `kubectl apply` does not remove it.

```bash {run="never"}
kubectl delete ingress portal-web -n portal
```

## Cluster profiles

It builds on `minimal`, `getting-started`, `nginx-certmanager-vault`, `gateway-certmanager-aws` and
`prod`. `minimal` has no certificate issuer, so there it serves plain HTTP unless you bring your own
certificate. Your own certificate needs an `IngressClass` for the exposure you ask: `prod` has none, and
`gateway-certmanager-aws` has one for `internal` only.

`minimal`, `nginx-certmanager-vault` and `gateway-certmanager-aws` give no domain for `public`, so the
host there is `portal.localtest.me`: set `host` to a name of yours.

`dev` has no `public` address, so ask for `internal` there:

```bash
kurel build examples/portal --profile examples/cluster-profiles/dev.yaml -n portal \
  --values examples/portal/examples/internal.yaml
```

```yaml {shows="part"}
  - host: portal.dev.example.internal
```

For your own cluster, [write a platform file](/site/content/getting-started/write-a-platform-file.md).

## Try a change

**Your own host name.** The cluster must accept it, and its issuer must sign for it.

```bash
kurel build examples/portal --profile examples/cluster-profiles/getting-started.yaml -n portal \
  --set host=shop.example.com
```

```yaml {shows="part"}
  - host: shop.example.com
```

**Your own image.**

```bash
kurel build examples/portal --profile examples/cluster-profiles/getting-started.yaml -n portal \
  --set image=registry.example.com/portal:3.0.0
```

```yaml {shows="part"}
      - image: registry.example.com/portal:3.0.0
```
