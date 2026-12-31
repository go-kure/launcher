# discover

Writes a first draft of a platform file (a `ClusterProfile`) from what was read from a cluster
([design §5.5](https://github.com/go-kure/launcher/blob/main/docs/kurel/design.md)). A person
finishes the draft by hand.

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

draft.Profile          // the oam.ClusterProfile
draft.Notes            // what was guessed, not read or left out and needs a check
text, err := draft.YAML() // the platform file, with the notes as comments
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

| From | In the draft |
|---|---|
| The server version | `kubernetesVersion`, major and minor |
| API discovery | `apis`: one `group/version/Kind` entry for each served API outside Kubernetes' own groups that no class covers; a subresource is not one |
| StorageClass, IngressClass, VolumeSnapshotClass | One class each; `default: true` where exactly one is annotated as the default (for a StorageClass, the beta annotation counts too). An IngressClass of ingress-nginx gets `controller: ingress-nginx` |
| Gateway with an HTTP or HTTPS listener | One class: its namespace, `tls: gateway`, the listeners' host names (`"*"` for a listener with none), `trafficFrom` its namespace |
| ClusterIssuer | One class, or none where the solvers' selectors admit no name; `zones` where every ACME solver names its domains; `default: true` where it is the only issuer that gets a class, and a note names one that gets none. A `dnsNames` entry counts only inside the solver's `dnsZones`, where it has them, and is written as a zone, which also holds the names below it: the note on `zones` lists them. A note names the `matchLabels` each solver asks of a Certificate, and an ACME issuer with no solver |
| ClusterSecretStore | One class; `default: true` where it is the only one |
| Deployment of Stakater Reloader | A note only: a platform file has no `reloader` section yet |
| Node region labels, Gateway host names | `facts.region` and `facts.baseDomain`, as suggestions |

Host names and zones are written in lower case, which names the same host. One that a platform file
does not take (an IP address as a listener's host name, a zone with `*`) is left out and noted, and a
Gateway or ClusterIssuer that had some and keeps none gets no class: a class without them takes every
name. The note names what was left out, since it is read from a cluster's object and not from a file
you wrote.

Beside each class whose type has aliases, a comment lists them. The well-known facts that the draft
does not set are comments under `facts`, or at the end of the file where it sets none. These two are
hints of the YAML text, not notes. `go.yaml.in/yaml/v3` writes the file.

A draft never states `networkPolicies` or `metrics`: the cluster does not show whether
NetworkPolicies are enforced. The comment at the top of the draft gives the two statements to
choose from, and a build that writes a NetworkPolicy fails until one is there. A draft states no
`spec.policy` either, so host access is off until a person allows it; the same comment says so.
