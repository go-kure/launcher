# Design: paths and redirects on `expose`

Status: accepted on 2026-12-25 and built: see "Build order" for each step. The routes were tested on two
controllers, see "Test". What is built is described under "The expose trait" in the README of the built-in trait
handlers (`pkg/oam/builtin/traits`).

## What an author gets

An application says once which component answers which part of a hostname. It builds on an IngressClass and on a
Gateway, whichever the Cluster Profile's class is. Before, a path had to be written in `rules`, in the words of one of
the two.

The example shows the whole design.

    components:
      - name: web
        traits:
          - type: expose
            properties:
              class: public
              hostnames: [www.example.com]
          - type: expose
            properties:
              name: apex
              class: public
              hostnames: [example.com]
              redirectTo: www.example.com       # example.com/x goes to www.example.com/x
      - name: api
        traits:
          - type: expose
            properties:
              class: public
              hostnames: [www.example.com]
              path: /api
              stripPath: true                   # api receives /users for /api/users

## Decisions

1. **Each component states its own `path`.** There is no field that names another component. Without `path`, the
   component takes everything that no other path takes.
2. **No field closes a path.** It was designed and tested, and it did not close the path fully; see "Not solved".
3. **`redirectTo` sends visitors on.** A hostname keeps the rest of the address. A path sends everything below the old
   path to that one page. Time limits are not part of this design.
4. **`stripPath: true` cuts the path off** before the request reaches the component. Unwritten, it sees the full address.
5. **The design is for Ingress and Gateway, never for one controller.** Where the Ingress standard has no word for a field,
   launcher translates it for the controller that the Cluster Profile's class names. The first translation is for
   ingress-nginx.
6. **The short form of a consumer that has one route only does not get these fields.**

## Rules

- A path covers itself and everything below it: `/api` takes `/api/users`, never `/apix`. The longest path wins. There
  are no patterns, headers or methods.
- A class whose controller cannot do what is written stops the build. There is never half a route.
- These stop the build, with the component and the field named:
  - `rules` beside any of the three fields;
  - `redirectTo` beside `stripPath`, `allowedGroups`, `servicePort` or `serviceName`, or without `hostnames`;
  - a redirect to itself: a path at or below the redirected `path`, or a host name among `hostnames`;
  - through the same class, a host name redirect into another host name redirect, or a path redirect into another path
    redirect; a request that a route serves, on either host name, makes no chain (a route that matches by regular
    expression is not counted: its precedence is the controller's);
  - `stripPath` without `path`;
  - one hostname, class and path claimed twice in the application;
  - on ingress-nginx, where the translation asks for more: a host name redirect with a `path`, or with another route of
    the application on its hostname and class; a path redirect with two hostnames or a wildcard hostname;
  - on ingress-nginx, on a hostname and class where a route has `stripPath`: what "The ingress-nginx translation" lists.
- One hostname on an IngressClass and on a Gateway is two addresses, which do not clash (go-kure/launcher#2170).
- Where one component on a hostname of an IngressClass asks for a sign-in and another does not, the build report says
  which path is open. A sign-in is an `auth-url` or `auth-type` annotation of ingress-nginx. A client certificate
  (`auth-tls-secret`) does not count: ingress-nginx asks for it on the whole hostname, so it leaves no path open.
- A redirect is permanent (301). One exception: a hostname redirect on ingress-nginx is temporary (302), because its permanent
  redirect cannot keep the rest of the address.
- The hostname in `redirectTo` is only a target, so it need not be one the class accepts.
- An `expose` with `redirectTo` sends nothing to its component: it needs no Service or port and opens nothing in the network rules.

## What launcher writes

| Field | On a Gateway | On an Ingress |
|---|---|---|
| `path` | one HTTPRoute per `expose`, `PathPrefix` | standard: one Ingress per `expose`, `Prefix` |
| `redirectTo` | the standard `RequestRedirect` filter | translated for the controller |
| `stripPath` | the standard `URLRewrite` filter | translated for the controller |

### The controller of an Ingress class

An IngressClass class of the Cluster Profile gets one new field that names the program behind it:

    - name: nginx-external
      type: networking.k8s.io/v1/IngressClass
      serves: [public]
      controller: ingress-nginx

The value names one exact controller, from a list that launcher owns. `ingress-nginx` is the Kubernetes project of that name
and the only word now; any other is refused when the profile is loaded. A bare `nginx` is refused too: the NGINX Ingress
Controller of F5 is another program with other settings. A controller joins the list with its own word, its translation and
a test; Traefik documents that it can read the ingress-nginx settings, so its translation may be the same. The value is not
the IngressClass object's `spec.controller`: that is free text, and a cluster that runs one controller twice gives each its
own.

`path` needs no controller. `redirectTo` and `stripPath` stop the build where the class names none; the
message names the class and the field. Another controller is one more word with its translation, and applications do not
change.

The same field guards the sign-in. Under another controller than ingress-nginx the sign-in annotations would leave the
application open with no error, so a class with `auth` and no `controller` is refused when the classes are checked, at load
and at every build. A profile whose IngressClass has `auth` names its controller. On an Ingress with TLS, launcher writes
the HTTPS redirect for a known controller only; otherwise the build report says, once for each route, that it was left
out.

### The ingress-nginx translation

- `redirectTo` a path: the `permanent-redirect` annotation, on an Ingress of its own. It names one hostname in full.
- `redirectTo` a hostname: the `rewrite-target` annotation with the full new address, on an Ingress of its own with the
  path `/(.*)`. The controller refuses a variable in `permanent-redirect`. It takes the whole hostname.
- An Ingress path must name a Service, whether or not it exists: the component's (its own name where it has none,
  `redirect-backend` where that can be no Service's) and the port launcher routes to on it, else 80.
- `stripPath`: the path `/api(/|$)(.*)` and `rewrite-target: /$2`.
- `rewrite-target` makes ingress-nginx read every path of the hostname as a pattern, also those of other Ingresses,
  **those of other applications too**: the patterns are matched from the start of the address, without regard to upper
  and lower case, the longest first. A hostname redirect takes the whole hostname in the application, so nothing of it
  is read differently there.
- One `stripPath` makes launcher write all paths of that hostname and IngressClass in the application as patterns: a
  `Prefix` path `/x` as `/x(/|$)(.*)`, an `Exact` path as `/x(?:$)(?:$)`, one character longer so that it is tried first;
  `/` stays unless it is `Exact`. So they take the requests they took before, with two differences: `/API` now matches
  where `/api` does, which a Gateway does not do, and a `Prefix` `/docs/` also takes `/docs`, as the Kubernetes API says
  and ingress-nginx did not. A build cannot see another application on the same hostname, where a path `/x` then takes
  `/xyz` too; the build report says that the hostname is read as patterns. `oam.SettleSharedRoutes` writes the paths of
  the applications it is given (go-kure/launcher#2213).
- On that hostname these stop the build: an `ImplementationSpecific` path other than `/` or an empty one; a
  `rewrite-target` or `use-regex` annotation written by hand (other than a copy of one the platform writes);
  `affinity: cookie` without `session-cookie-path` written in the same place; two paths that differ in case and would
  take each other's requests; a path redirect whose target, without regard to case, is redirected again; an Ingress
  with no `ingressClassName` that has a path other than a root one (a `Prefix` of `/` characters alone, or an
  `ImplementationSpecific` `/` or empty path); and a route launcher cannot write the paths of, on a path other than a
  `/` that is not `Exact`. The two annotation stops read an Ingress that names the class.
- An Ingress a `manifests` or `helmtemplate` component carries stays as written; a report line names the component where
  one of its paths reads differently as a pattern.
- `stripPath` on a canary stops the build: the canary is handed requests as the route it shadows rewrites them.
- A canary that sends to the same Service and port as the route that strips its path can take that route away, and with
  its rewrite gone the other paths of the hostname written as patterns can stop answering. Launcher does not stop such a
  build; give the canary a Service of its own. Read in the controller's source (v1.15.1), not measured.

## Build order

The build started after go-kure/launcher#2076, which changes the same files. Each step is one pull request that is useful
alone, except step 1, which is two.

1. `path`, with one check over the whole application, on the finished routes: `expose` is lowered one trait at a time, and a
   component model can add more. The check covers a path claimed twice, the sign-in report line, and
   one certificate per hostname. **Built.**
2. The `controller` field of an IngressClass class, with the sign-in and the HTTPS redirect following it. **Built.**
3. `redirectTo`. **Built**: on a Gateway class the rule is written with an empty `backendRefs`, so no Service is filled
   in; on an ingress-nginx class as below.
4. `stripPath`. **Built**: on a Gateway class the standard filter; on an ingress-nginx class as below.

`pkg/kurel/testdata/applications/16-expose-paths.yaml` is the example above, and builds on a class of each type.

## One certificate per hostname

On an IngressClass, one Ingress asks for the certificate of a hostname. Others with the same issuer, whose hostnames it
all lists, name its Secret and ask for none, also across two IngressClasses. The one that asks is the one with a written
`secretName` or with TLS entries beside the managed one; else one that is no canary, then the one with the most
hostnames, then the one that takes `/`, then the first component name. So a canary with neither asks after every
Ingress that is none, and removing it moves no certificate of those. An Ingress with cert-manager annotations of its own
keeps its certificate. Where a hostname still gets two certificates, the build report says so and says what would make
them one.

An `expose` with `certificateSecret` names a Secret that the author made. Its Ingress asks for no certificate and takes
no part in this: sharing gives it no other Ingress's Secret, and gives its Secret to none. launcher claims no name for it,
so an Ingress or a `certificate` that writes the same `secretName` still has cert-manager write into that Secret.

**A running application:** the asking Ingress keeps its Secret, and the others switch to that Secret, which already lists
their hostnames. A gap remains only where the asking Ingress is new, gains a hostname in the same release, or never had
its certificate issued. The old Certificate of an Ingress that stops asking stays, owned by that Ingress, until the
Ingress is deleted.

**An Ingress switches to another Secret later** when a new Ingress that is no canary covers the same hostnames with
more of them, or with as many and takes `/` or sorts first, or when the one it shares from is removed, becomes a canary,
changes its `secretName`, or no longer covers it (other hostnames, issuer or cert-manager annotations). Where that
Secret holds no certificate yet, the hostname has no valid one until it is issued. A written `secretName` pins it.

## Not solved

- Closing a path, such as `/admin`. A rule to a Service with nothing behind it closes the plain address, but other spellings
  still reach the program (see "Test"), and some programs read those as `/admin`. A field that promises to close a path must
  close all of them. Until a design does, an application opens only its public paths with `path`, or keeps its own `rules`.
- Time limits per route.
- A redirect loop through another application is found by `oam.SettleSharedRoutes`, not by a build, where the same loop
  inside one application would be. Neither finds a loop that runs through another class, DNS, a controller setting or a
  redirect written by hand, that alternates a host name and a path redirect, or that runs through a redirect whose target
  only another redirect's wildcard hostname matches.
- A path redirect behind a proxy that ends TLS, on an ingress-nginx class, from an Ingress with no TLS, sends to `http://`.
- The build of one application does not check its paths against another's. A caller that transforms the applications
  of a cluster one by one checks them with `oam.SettleSharedRoutes`, which also writes one application's paths as
  patterns for another's `stripPath`, and reaches no Ingress of an application it is not given (go-kure/launcher#2213).
- An Ingress marked canary on a redirected host name, with no main path there, was not measured.
- Certificates are compared by the managed TLS entry only: a written `tls` list, a component of kind `ingress` and the
  `certificate` trait are left out. Hostnames are compared as written, so a wildcard covers nothing.
- The remedy in the report does not look at the hostnames a class accepts. Where the IngressClass of the component that
  is to list them does not accept one, `expose` refuses it, and that class needs it too.
- The sign-in line reads the Ingress annotations only, not a sign-in set in the controller's configuration.
- A component with `stripPath` that does not know its prefix sends visitors to `/login` instead of `/api/login`.
- Beside a `stripPath` on ingress-nginx, not reached: an Ingress carried by a `manifests` or `passthrough` component or
  rendered by a chart, another IngressClass of the same controller, and an issuer set to edit an existing Ingress for its
  challenge.
- The controller settings `no-auth-locations` and `no-tls-redirect-locations` are compared with the written pattern, so
  an entry for a path with a `.` or another character of a regular expression stops matching.

## Test

Run on 2026-12-25 on a throwaway cluster with ingress-nginx 1.15.1 (chart 4.15.1), with and without a default backend, and
Cilium 1.20.5 with Gateway API 1.6.1. Traefik was not tested.

| Case | ingress-nginx | Cilium Gateway |
|---|---|---|
| Two components on one hostname | works | works |
| A rule that closes `/admin`: `/admin`, `/admin/users` | 503 | 503 |
| the same rule: `/admin%2Fusers` | 503 | open; 503 with the extra pattern |
| the same rule: `/x%2F..%2Fadmin` | 503 | open |
| the same rule: `/Admin`, `/admin;x` | open | open |
| Path redirect | 301 | 301 |
| Hostname redirect that keeps the address | 302 with `rewrite-target`; `permanent-redirect` refused | 301 |
| `stripPath` | works; `/API` matches too | works |
| `stripPath` without patterns on the other paths | a closed `/admin` also closes `/administrator` | does not apply |
| One path claimed by two routes | the second is refused | both accepted, and one component silently loses the path |
| Path redirect, query string | dropped | kept |
| Redirect with nothing behind it | redirects, though the Service named does not exist | accepted with no backend, redirects |
| `/.well-known/acme-challenge/` on a redirecting hostname, from a second route | reaches its backend over HTTP | reaches its backend over HTTP |
| Port in the address redirected to | left out | written, `:80` or `:443` |

"Open" means that the request reached the component with that address; what the program does with it is its own choice.
The last four rows were measured on 2026-12-26 with the same two controllers. So a certificate can still be proven over
HTTP on a hostname that redirects.
