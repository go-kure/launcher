# discover

Writes a first draft of a platform file (a `ClusterProfile`) from what was read from a cluster
([design §5.5](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md)). A person
finishes the draft by hand; the head of the draft names
[`kurel profile check`](/pkg/cmd/kurel/README.md#kurel-profile-check), which prints what is still
open.

The package reads data, not a cluster. It holds no Kubernetes client: the caller fetches the
objects in any way it likes and passes them in. `kurel profile discover` does so with
[`discover/cluster`](/pkg/discover/cluster/README.md).

## Use

```go
want := discover.Resources() // the kinds to fetch, and the fields of each that are read

draft, err := discover.FromCluster(discover.Cluster{
    Name:          "prod",       // metadata.name of the draft, "discovered" where empty
    ServerVersion: "v1.35.2",    // the server's version
    APIs:          apis,         // []metav1.APIResourceList, from API discovery
    Objects:       objects,      // []unstructured.Unstructured; a `v1` `kind: List` stands for its items
    Unread:        []discover.Unread{{Group: "gateway.networking.k8s.io", Resource: "gateways", Reason: "forbidden"}},
})

draft.Profile          // the oam.ClusterProfile: what the draft states
draft.Notes            // what was guessed, not read or left out and needs a check
text, err := draft.YAML() // the platform file, with the notes and the suggestions as comments
```

## What goes in

- The objects of the kinds `Resources` names. Only the listed fields of an object are read, so a
  caller can send just those.
- **No Secret.** `Resources` asks for none, and an input that holds one is refused, also inside a
  `kind: List`. The error names nothing of the Secret.
- A list of one kind, such as a `StorageClassList` as the API server answers it, is refused: its
  items state no kind. Send a `kind: List`, or the items themselves.
- An object of another kind, or of another version of a listed kind, is left out with a note.
- A namespaced object needs `metadata.namespace`. The same object twice is refused.

## What comes out

The draft is a valid platform file, and the same input in any order gives the same bytes.

It is finished by removing `#` characters. A comment line is `##` and an explanation, or `#`
directly before YAML: a **suggestion**, part of the file without that `#`. Suggestions on adjacent
lines go together, and an indented one needs the `#` line it stands under. The draft stays a valid
platform file with any one suggestion switched on, and with all that do not exclude each other.
What is certain is stated; a guess, and what only a person knows, is suggested.

| From | In the draft |
|---|---|
| The server version | `kubernetesVersion`, major and minor |
| API discovery | `apis`: one `group/version/Kind` entry for each served API outside Kubernetes' own groups that no class covers; a subresource is not one |
| StorageClass, IngressClass, VolumeSnapshotClass | One class each; `default: true` where exactly one is annotated as the default (for a StorageClass, the beta annotation counts too). An IngressClass of ingress-nginx gets `controller: ingress-nginx`. A StorageClass's `provisioner` and a VolumeSnapshotClass's `driver` are written as `driver`; one that a platform file does not take is left out and noted. So a draft names the storage drivers of the cluster |
| IngressClass, and the Ingresses | Suggested: `hostnames` from the hosts of the Ingresses of the class (the wildcard of each parent domain; `preferred` the one with the most hosts), or an example where the Ingresses give none (switched on, `hostnames` also makes a build refuse a host that lies under none of them); `trafficFrom` the namespace `ingress-nginx`; `controller: ingress-nginx` where the controller's name only starts like it |
| Gateway with an HTTP or HTTPS listener | One class: its namespace, `tls: gateway`, the listeners' host names (`"*"` for a listener with none). Suggested: `trafficFrom` its namespace; where it has several wildcards, `preferred`, the one most Ingress hosts lie under, else the first |
| ClusterIssuer | One class, or none where the solvers' selectors admit no name; `zones` where every ACME solver names its domains; `default: true` where it is the only issuer that gets a class, and a note names one that gets none. A `dnsNames` entry counts only inside the solver's `dnsZones`, where it has them, and is written as a zone, which also holds the names below it: the note on `zones` lists them. A note names the `matchLabels` each solver asks of a Certificate, and an ACME issuer with no solver |
| ClusterSecretStore | One class; `default: true` where it is the only one |
| Deployment of Stakater Reloader | A note only: a platform file has no `reloader` section yet |
| Node region labels, Gateway host names | Suggested: `facts.region` and `facts.baseDomain` |

Host names and zones are written in lower case, which names the same host. One that a platform file
does not take (an IP address as a listener's host name, a zone with `*`) is left out and noted, and a
Gateway or ClusterIssuer that had some and keeps none gets no class: a class without them takes every
name. The note names what was left out, since it is read from a cluster's object and not from a file
you wrote.

Also suggested, in the YAML text only and not as notes:

- `serves`, the words of the class's type. For a ClusterIssuer: `public` for Let's Encrypt's
  production directory, `internal` for a `selfSigned` or `ca` issuer, none for Let's Encrypt's
  staging directory, else `internal` as an example.
- `default: true` on each class of a type that has none stated; one is switched on. An IngressClass
  and a Gateway count as one type.
- Every well-known fact, with the value found or an example, and `policy.allowHostNetwork`.
- `metrics`, with the namespace `monitoring` as an example. A build of a component with monitoring
  and a NetworkPolicy stops without `metrics`.

An explanation is wrapped at 100 characters.

`zones` are suggested instead of stated where a name had to be left out of an issuer's list: the
list would refuse hosts the issuer serves. `go.yaml.in/yaml/v3` writes the file.

A draft never states `networkPolicies` or `metrics`: the cluster does not show whether
NetworkPolicies are enforced. It suggests the two statements to choose from, and a build that
writes a NetworkPolicy fails until one is there. A draft states no `spec.policy` either, so host
access is off until a person allows it. It states no `trafficFrom`: a route built against an
unedited draft adds no NetworkPolicy rule for its traffic.
