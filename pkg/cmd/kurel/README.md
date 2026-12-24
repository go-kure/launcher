# kurel CLI Reference

[![Go Reference](https://pkg.go.dev/badge/github.com/go-kure/launcher/pkg/cmd/kurel.svg)](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/kurel)

`kurel` is an OAM-native package manager for Kubernetes. Packages are described with
a launcher Application document (`app.yaml`) and an optional parameter schema
(`kurel.yaml`); build-time parameter substitution produces static, GitOps-ready
Kubernetes manifests.

This package defines the `kurel` command tree (`NewKurelCommand`) and entry point
(`Execute`). The completion and version subcommands are provided by
[`pkg/cmd/shared`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/shared).

## Command tree

```
kurel
├── build <app.yaml|package-dir>   Build Kubernetes manifests from an OAM Application
├── config                          Manage kurel configuration
│   ├── view                        View current configuration
│   └── init                        Initialize a configuration file (.kurel/config.yaml)
├── completion [bash|zsh|fish|powershell]   Generate a shell completion script
└── version                         Print version information
```

## `kurel build`

Builds static manifests from an Application (a path to `app.yaml`, or a directory
containing `app.yaml` and optionally `kurel.yaml`) plus a platform `ClusterProfile`.
Output goes to stdout by default, to one file with the global `-f/--output-file`, or to a
directory with `--output`.

All built-in component and trait handlers are registered automatically (by `NewBuiltinTransformer` in
`pkg/kurel`, through `builtinComponentHandlers()` / `builtinTraitHandlers()`, which return the library's
exported sets from `pkg/oam/builtin/registry`, unfiltered; `pkg/kurel/testdata/builtin-registries.txt`
pins the set, `TestBuiltinRegistries_TypesUnchanged`), alongside the built-in lowering rules: the trait-position ones
(`builtinTraitLoweringRules()` — currently just `expose`, registered via
`RegisterBuiltinTraitLowering` rather than `RegisterBuiltinTrait`) and the
component-position ones (`builtinComponentLoweringRules()` — `worker`,
`webservice`, `postgresql`, `helm` and `oci`, registered via `RegisterBuiltinComponentLowering`).
`worker` lowers to a `role-deployment` component plus, unless `topologySpread: false`, a
synthesized `topology-spread` trait. `webservice` lowers to a same-name `role-deployment`
and `service` pair, deployed as one component, with the same `topology-spread`
treatment on the `role-deployment`. Unless `serviceAccountName` is authored, both also
emit a same-name `serviceaccount` member for the component's ServiceAccount, and
turn each claim a `pvc` volume describes into a synthesized `pvc` trait on the
`role-deployment` member (go-kure/launcher#702), so `builtinComponentHandlers()` must
register `serviceaccount` and the `pvc` trait handler must be registered. `postgresql` lowers to a `cnpg-cluster`
(plus `cnpg-objectstore` for a backup and for an inline recovery source, `cnpg-pooler`, one `cnpg-database` per database
and one `cnpg-scheduledbackup` per backup schedule when authored), with a post-policy step on the `cnpg-cluster` for the values
postgresql derives after the policy; nothing besides the rule needs registering
for it. `helm` lowers to a `helmrelease` (plus a generated
`helmrepository`, `ocirepository`, `gitrepository` or `bucket` for an inline
source, shared within the document)
or, under `delivery: template`, to a `helmtemplate`. `oci` lowers to an
`ocirepository` and a `fluxcd-kustomization` (go-kure/launcher#784): a same-name
pair deployed as one component, or, when several `oci` components in the document
use the same artifact, version and interval with the same registry access, one
shared `ocirepository` they all reference. So `builtinComponentHandlers()` must register `ocirepository` and
`fluxcd-kustomization`, the kind-named projection of the Flux `Kustomization`,
authorable on its own; the `oci` fixture under `pkg/kurel/testdata/` builds the pair. The built-in application policy
handlers are registered too (`builtinPolicyHandlers()` — `dependency` and `placement`,
registered via `RegisterPolicy`). Every registered handler and rule
declares a `PropertySchema` for its user-facing properties, so every authored
component's, trait's and policy's properties are validated against it before dispatch
(a misspelt policy key such as `teir` fails the build). A Policy Kind with no built-in handler —
including `app-dependency`, which orders one application after others and has nothing to
order against in a single-application build — fails with `no handler for Policy Kind`.
The `reconciliation` and `health-checks` policies and the `fluxcd-patches` and
`fluxcd-postbuild` traits configure how Flux delivers an application, which launcher leaves
to the consumer that delivers it (go-kure/launcher#781): `build` has no handler for them, and
the `no handler for Policy Kind` or `no handler for Trait Kind` error says so.
Policies shape the bundle tree, which `kurel build`'s manifest
output does not include; see
[Policy Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/policies).
See
[Component Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/components)
and [Trait Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/traits)
for the full catalogue; the `deployment` component — the kind-named projection
of `appsv1.Deployment`, since go-kure/launcher#1629 the whole `DeploymentSpec`
strictly decoded (the reshaped form belongs to the role-named `webservice` and
`worker`; the `daemonset` component takes the whole `DaemonSetSpec` the same way) —
the `service` component — the kind-named projection of `corev1.Service`,
emitting only a Service in front of pods another component owns —
the `job` component — a run-to-completion workload, since go-kure/launcher#1629 the
whole `JobSpec` strictly decoded, as `cronjob` is the whole `CronJobSpec` — and the
`security-context` trait were added in this release. The `topology-spread`
trait (launcher's default spread constraints on any typed Deployment a
component generates, from its post-policy replica count, or the matching
`scaler`'s `minReplicas` under a `scaler`) is registered the
same way. The `force-replace` trait (opt-in: it lets the delivering engine
replace an object on an immutable-field change, e.g. so a `job`
can be updated in place) is registered in both `builtinTraitHandlers()` and
`pkg/oam`'s trait allowlist, and `force_replace_build_test.go` builds a `job`
with and without it. The kind-named Flux source components — `helmrepository`,
`ocirepository`, `gitrepository` and `bucket` (go-kure/launcher#347), and
`helmchart` (go-kure/launcher#351), each emitting exactly one source CR — are
registered in both `builtinComponentHandlers()` and `pkg/oam`'s component
allowlist; the `flux-sources` fixture under `pkg/kurel/testdata/` builds all five. The `cnpg-cluster` component — the full-fidelity,
opinion-free projection of a CloudNativePG `Cluster` — is registered in
`builtinComponentHandlers()` and `pkg/oam`'s component allowlist; the
`cnpg-cluster-minimal` and `cnpg-cluster-full` fixtures build it. Its siblings
`cnpg-pooler`, `cnpg-database` and `cnpg-objectstore` (one CloudNativePG
`Pooler`, `Database` or Barman Cloud `ObjectStore` each) are registered the same
way; the `cnpg-<kind>-minimal` and `cnpg-<kind>-full` fixtures build each. The
kind components `serviceaccount`, `persistentvolumeclaim` and `configmap`
(go-kure/launcher#702) are registered the same way. The `secret` trait
(go-kure/launcher#786), which emits one `Secret` beside its component, is
registered in both `builtinTraitHandlers()` and `pkg/oam`'s trait allowlist;
`helm_secret_values_test.go` builds it authored and as the `helm` component's
`secretValues` lowering. Fixtures with the same names
build each one, and the `pvc-volume-claimname` fixture mounts a
`persistentvolumeclaim` through a `pvc` volume's `claimName`.

`kurel build` also declares every built-in type's identity (`registry.DeclareTypes`), so a
document may author `type: webservice@v1` or `type: deployment.apps@v1`. The build
resolves the reference to the registered type before it validates and lowers the
document, and the plain name (`webservice`) keeps working. A reference that names no
registered type or version, such as `webservice@v9`, refuses the build with an error that
names the registered version (`v1`).

The kind components of go-kure/launcher#790 are registered the same way. Each
but `secret` is built by the fixture named after it, `<type>-component`. The
table has one row per type, in the order of the types; a new kind's row goes
at its position.

| `type` | What the fixture builds |
|---|---|
| `alertmanager` | An Alertmanager in the build namespace, and nothing else, since the operator runs the pods. What its spec says of those pods is held to the environment policy; no capability is required to build it. |
| `apiservice` | Two APIServices with no namespace, one named by the component, `<version>.<group>`, and one by `objectName`, each handing its group and version to a Service of the `metrics` namespace. Only the environment policy's object kind rules apply to it. |
| `artifactgenerator` | Two ArtifactGenerators in the build namespace, no Flux namespace being set for the build, one named by `objectName`, with a `pathPattern`, a source of another namespace, a `serviceAccountName`, an `inputsFrom` and an `optional` copy; one artifact names a literal namespace and one a `{capture}` placeholder. No capability is required to build it. |
| `backendtlspolicy` | A BackendTLSPolicy in the build namespace. No capability is required of the cluster profile to build it. |
| `certificate` | A Certificate in the build namespace. No capability is required of the cluster profile to build it; the `certificate` trait, which shares the kind's name, takes its issuer from the profile's `cert-manager.io/v1/ClusterIssuer` classes. |
| `cilium-bgpadvertisement` | A CiliumBGPAdvertisement with no namespace. No capability is required to build it. |
| `cilium-bgpclusterconfig` | A CiliumBGPClusterConfig with no namespace. No capability is required to build it. |
| `cilium-bgpnodeconfigoverride` | A CiliumBGPNodeConfigOverride with no namespace. No capability is required to build it. |
| `cilium-bgppeerconfig` | A CiliumBGPPeerConfig with no namespace. No capability is required to build it. |
| `cilium-cidrgroup` | A CiliumCIDRGroup with no namespace. No capability is required to build it. |
| `cilium-clusterwidenetworkpolicy` | Two CiliumClusterwideNetworkPolicy objects with no namespace, one with a rule for nodes under `spec`, one named by `objectName` with two rules for endpoints under `specs`. No capability is required to build it. |
| `cilium-egressgatewaypolicy` | A CiliumEgressGatewayPolicy with no namespace. No capability is required to build it. |
| `cilium-loadbalancerippool` | A CiliumLoadBalancerIPPool with no namespace. No capability is required to build it. |
| `cilium-localredirectpolicy` | A CiliumLocalRedirectPolicy in the build namespace. No capability is required to build it. |
| `cilium-networkpolicy` | The authored `spec` and `specs`. The kind refuses a policy Cilium would reject when it reads it. |
| `cilium-nodeconfig` | A CiliumNodeConfig in the build namespace. No capability is required to build it. |
| `clusterexternalsecret` | A ClusterExternalSecret with no namespace. No capability is required of the cluster profile to build it, and it does not read the profile's `external-secret` capability, which gives the `external-secret` trait its store. |
| `clusterissuer` | A ClusterIssuer with no namespace. No capability is required of the cluster profile to build it. |
| `clusterrole` | A ClusterRole with a rule of non-resource URLs and an aggregated one. No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `clusterrolebinding` | A ClusterRoleBinding with no namespace. No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `clustersecretstore` | A ClusterSecretStore with no namespace. No capability is required of the cluster profile to build it, and it does not read the profile's `external-secret` capability, which gives the `external-secret` trait its store. |
| `cnpg-backup` | Two Backup objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-clusterimagecatalog` | Two ClusterImageCatalog objects with no namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-databaserole` | Two DatabaseRole objects in the build namespace, the second named by `objectName`. The fixture authors a `validUntil` with an offset and expects it in UTC. No capability is required to build it. |
| `cnpg-imagecatalog` | Two ImageCatalog objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-publication` | Two Publication objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-scheduledbackup` | Two ScheduledBackup objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `cnpg-subscription` | Two Subscription objects in the build namespace, the second named by `objectName`. No capability is required to build it. |
| `csidriver` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `endpointslice` | A Service named by `objectName`, an EndpointSlice in the build namespace whose authored `kubernetes.io/service-name` label holds that name as a literal, and a slice that authors only its address type. |
| `externalsecret` | An ExternalSecret in the build namespace. No capability is required of the cluster profile to build it, and it does not read the profile's `external-secret` capability, which gives the `external-secret` trait its store. |
| `fluxcd-alert` | Two Alerts in the build namespace, no Flux namespace being set for the build, one named by `objectName` and reading the events of another namespace's Kustomizations. No capability is required to build it. |
| `fluxcd-provider` | Two Providers in the build namespace, no Flux namespace being set for the build, a chat provider and a git provider named by `objectName`, with its three Secrets, an address, a commit status expression and a timeout of ninety minutes, written `90m0s`. No capability is required to build it. |
| `fluxcd-receiver` | Two Receivers in the build namespace, no Flux namespace being set for the build, a GitHub receiver with its Secret and a `generic-oidc` receiver named by `objectName`, reconciling every labelled OCIRepository of another namespace, with an OIDC provider and an interval of two hours, written `2h0m0s`. No capability is required to build it. |
| `garage-bucket` | A GarageBucket in the build namespace. No capability is required of the cluster profile to build it. |
| `garage-key` | A GarageKey in the build namespace. No capability is required of the cluster profile to build it. |
| `gateway` | A Gateway in the build namespace. No capability is required of the cluster profile to build it. |
| `gatewayclass` | A GatewayClass with no namespace. No capability is required of the cluster profile to build it. |
| `grpcroute` | A GRPCRoute in the build namespace attaching to a Gateway of another namespace, one rule matching a method and one splitting its traffic over two backends. No capability is required of the cluster profile to build it. |
| `horizontalpodautoscaler` | A HorizontalPodAutoscaler in the build namespace, holding what was authored. |
| `httproute` | The authored object and, unlike the trait of the same name, no NetworkPolicy allow rule. |
| `imagepolicy` | Two ImagePolicies in the build namespace, no Flux namespace being set for the build, one named by `objectName` and selecting from the ImageRepository of another namespace. No capability is required to build it. |
| `imagerepository` | Two ImageRepositories in the build namespace, no Flux namespace being set for the build, one named by `objectName`, with its three Secrets, an ACL that opens it to the namespaces of one team and a timeout of ninety minutes, written `90m0s`. No capability is required to build it. |
| `imageupdateautomation` | Two ImageUpdateAutomations in the build namespace, no Flux namespace being set for the build, one named by `objectName`, committing through the GitRepository of another namespace with a signing key and pushing to a branch of its own. No capability is required to build it. |
| `ingress` | The authored object and, unlike the trait of the same name, no NetworkPolicy allow rule. |
| `ingressclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `issuer` | An Issuer in the build namespace. No capability is required of the cluster profile to build it. |
| `limitrange` | |
| `listenerset` | A ListenerSet in the build namespace. No capability is required of the cluster profile to build it. |
| `mariadb` | A three-replica Galera MariaDB (`k8s.mariadb.com/v1alpha1`) with an image, storage, resources and the images of the Galera agent and init container, in the build namespace (`pkg/kurel/testdata/mariadb-component`). No capability is required to build it. |
| `mariadb-backup` | A scheduled mariadb-operator Backup that names its MariaDB and a claim to write to, in the build namespace. No capability is required to build it. |
| `mariadb-physicalbackup` | A mariadb-operator PhysicalBackup that names its MariaDB and a claim to write to. No capability is required to build it. |
| `mariadb-restore` | A mariadb-operator Restore from a named Backup. No capability is required to build it. |
| `mariadb-sqljob` | A mariadb-operator SqlJob that runs one statement against a named MariaDB. No capability is required to build it. |
| `metallb-bfdprofile` | Two BFDProfile objects in the build namespace, one with every field, an authored `echoMode: false` among them, and one that authors nothing but its `objectName`. No capability is required to build it. |
| `metallb-bgpadvertisement` | Three BGPAdvertisement objects in the build namespace: one that rolls addresses up, one with a service selector alone, and one that authors nothing but its `objectName`. No capability is required to build it. |
| `metallb-bgppeer` | Two BGPPeer objects in the build namespace, at `metallb.io/v1beta2`: one with its address, its timers and the Secret of its password, and an unnumbered one named by `objectName`, which is written with the `passwordSecret: {}` the upstream type always encodes. No capability is required to build it. |
| `metallb-community` | Two Community objects in the build namespace, one with three aliases, one of them a value the writer quotes (`64512:10`, which YAML 1.1 reads as a base-60 number where it is not quoted), and one that authors nothing but its `objectName`. No capability is required to build it. |
| `metallb-ipaddresspool` | Two IPAddressPool objects in the build namespace, one with every field, one named by `objectName` with its addresses alone. No capability is required to build it. |
| `metallb-l2advertisement` | Two L2Advertisement objects in the build namespace, one with every field, one named by `objectName` that authors nothing else and is written with an empty spec. No capability is required to build it. |
| `mutatingadmissionpolicy` | Two MutatingAdmissionPolicies with no namespace: one with a parameter kind, a selector, a match condition, a variable and an apply-configuration mutation, and one named by `objectName` with a JSON patch. Only the environment policy's object kind rules apply to it. |
| `mutatingadmissionpolicybinding` | Two MutatingAdmissionPolicyBindings with no namespace: one with a named parameter and a match that excludes a rule, and one named by `objectName` that holds only its `policyName`. Only the environment policy's object kind rules apply to it. |
| `mutatingwebhookconfiguration` | Two MutatingWebhookConfigurations with no namespace: a pod-injecting webhook with every field the fixture authors, `reinvocationPolicy` among them, and one named by `objectName` that holds no webhook. Only the environment policy's object kind rules apply to it. |
| `namespace` | |
| `networkpolicy` | The authored spec. Unlike the trait of the same name, the kind selects every pod of the namespace when no `podSelector` is written. |
| `persistentvolume` | |
| `pod` | The authored spec and the selector labels. Not one of the five pod kinds named below. |
| `poddisruptionbudget` | A PodDisruptionBudget in the build namespace, holding what was authored. |
| `podmonitor` | A PodMonitor in the build namespace. No capability is required of the cluster profile to build it. |
| `podtemplate` | The authored template and the selector labels. Not one of the five pod kinds named below. |
| `priorityclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `prometheus` | A Prometheus in the build namespace, its `externalLabels` under the spec's own name, a Thanos sidecar image, and an excluded-from-enforcement entry with no group written with the operator's one group. Its pods, those of every shard, are held to the environment policy as the Alertmanager's are; no capability is required to build it. |
| `prometheus-probe` | A Probe in the build namespace. No capability is required of the cluster profile to build it. |
| `prometheusrule` | A PrometheusRule in the build namespace. No capability is required of the cluster profile to build it. |
| `referencegrant` | A ReferenceGrant in the build namespace. No capability is required of the cluster profile to build it. |
| `replicaset` | The authored spec, with the selector labels on the pod template. Not one of the five pod kinds named below. |
| `replicationcontroller` | The authored spec, with the selector labels on the pod template. Not one of the five pod kinds named below. |
| `replicationdestination` | Two ReplicationDestination objects in the build namespace, a Restic restore and an rsync-over-TLS receiver. No capability is required of the cluster profile to build them. |
| `replicationsource` | Two ReplicationSource objects in the build namespace, a Restic backup on a schedule and a Syncthing source. No capability is required of the cluster profile to build them. |
| `resourcequota` | |
| `resourcesetinputprovider` | Two ResourceSetInputProviders in the build namespace, no Flux namespace being set for the build, a GitHub pull-request provider with its Secret, a filter and a schedule whose window of ninety minutes is written `1h30m0s`, and an `ExternalArtifact` provider named by `objectName`, listing the labelled ExternalArtifacts of every namespace. No capability is required to build it. |
| `role` | A Role with two rules and one that authors none (`rules: null`). No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `rolebinding` | Two RoleBindings in the build namespace, one of them without `roleRef.apiGroup` (written `apiGroup: ""`). No capability is required to build it, and no environment policy restricts what it grants. `TestObjectName_CollidesWithAGeneratedName` holds that a component of this type and an `rbac` trait that names the same object are refused. |
| `runtimeclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `secret` | No fixture, which would be a Secret manifest with entries: `secret_twin_test.go` builds it through `kurel build` instead. The kind is the `secret` trait's twin: it emits the same Secret from the same properties, under the component's name, and is refused under a policy that forbids explicit secrets. |
| `secretstore` | A SecretStore in the build namespace. No capability is required of the cluster profile to build it, and it does not read the profile's `external-secret` capability, which gives the `external-secret` trait its store. |
| `servicecidr` | A ServiceCIDR with no namespace, holding what was authored. |
| `servicemonitor` | A ServiceMonitor in the build namespace. No capability is required of the cluster profile to build it. |
| `storageclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `tcproute` | Two TCPRoutes in the build namespace, one with a single backend, one named by `objectName` that attaches to a Gateway of another namespace and splits its traffic over two backends, one of them in another namespace. No capability is required of the cluster profile to build them. |
| `thanosruler` | A ThanosRuler in the build namespace, its Prometheus external labels authored as `externalLabels` and its own labels as `labels`, and an excluded-from-enforcement entry with no group written with the operator's one group. Its pods are held to the environment policy as the Alertmanager's are; no capability is required to build it. |
| `tlsroute` | Two TLSRoutes as the `tcproute` fixture's, each naming its host names, one of them a wildcard. No capability is required of the cluster profile to build them. |
| `udproute` | Two UDPRoutes as the `tcproute` fixture's. No capability is required of the cluster profile to build them. |
| `validatingadmissionpolicy` | Two ValidatingAdmissionPolicies with no namespace: one with a parameter kind, a selector, a match condition, a variable, a validation and an audit annotation, and one named by `objectName` that holds only an audit annotation. Only the environment policy's object kind rules apply to it. |
| `validatingadmissionpolicybinding` | Two ValidatingAdmissionPolicyBindings with no namespace: one with a named parameter and a namespace selector, and one named by `objectName` whose parameters a selector chooses. Only the environment policy's object kind rules apply to it. |
| `validatingwebhookconfiguration` | Two ValidatingWebhookConfigurations with no namespace: one whose webhook a Service serves, with a rule, a selector and a match condition, and one named by `objectName` whose webhook a URL serves. Only the environment policy's object kind rules apply to it. |
| `vl-agent` | Each component emits one VLAgent of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vl-cluster` | Each component emits one VLCluster of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vl-distributed` | Each component emits one VLDistributed of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vl-single` | Each component emits one VLSingle of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-agent` | Each component emits one VMAgent of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-alert` | Each component emits one VMAlert of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-alertmanager` | Each component emits one VMAlertmanager of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-alertmanager-config` | Each component emits one VMAlertmanagerConfig of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-anomaly` | Each component emits one VMAnomaly of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-auth` | Each component emits one VMAuth of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-cluster` | Each component emits one VMCluster of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-distributed` | Each component emits one VMDistributed of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-estimator` | Each component emits one VMEstimator of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vm-single` | Each component emits one VMSingle of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `volumeattributesclass` | Each component emits one object, named after the component unless `objectName` names it, with no namespace. |
| `vt-agent` | Each component emits one VTAgent of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vt-cluster` | Each component emits one VTCluster of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |
| `vt-single` | Each component emits one VTSingle of the VictoriaMetrics operator, named after the component unless `objectName` names it, in the build namespace, with the authored spec as written and no label of the handler's. |

The
`webservice-pvc-volumes` and `worker-pvc-volumes` fixtures pin the claims both
role components generate, byte-identical to before the `serviceaccount` member
and the synthesized `pvc` traits. The five pod kinds generate no ServiceAccount
and no claim: their fixtures emit the workload alone, with
`automountServiceAccountToken: false` on the pod when no account is authored.

`TestLabelReach_EveryFieldIsHeldOrListed` (`label_reach_test.go`) holds the kind
components to the component label and the reserved metadata keys of
go-kure/launcher#790. It walks the API type of the object each kind builds from its
fixture and finds every field through which labels and annotations reach what the
cluster creates from the object: one that holds `labels` and `annotations`, and a map
of strings named for labels or annotations. Each such field is either refused through
by both checks, which a passthrough object of the kind shows; or refused through by the
reserved keys alone, as metadata an operator copies onto objects that are no pods, and
listed in `labelReachReservedOnly` with what it reaches; or listed in
`labelReachNotRead` with its reason. A field a dependency bump adds fails the test until
it is one of them, and so does a listed field no kind has any more. A field whose name and type say neither is not found; the
test lists those by hand.

Because a lowering rule may claim types the parser would otherwise reject, `build`
constructs the transformer BEFORE parsing the Application: `kurel.NewBuiltinTransformer()`
runs first, and its `LowerableTypes()` (the kinds/component-types/trait-types claimed
by its registered lowering rules — `worker`, `webservice`, `postgresql`, `helm`, `oci` and
`expose` today) is passed into
`oam.ParseWithExtraTypes` alongside the `--capability-def`-supplied custom trait
types. The [component models](#component-models) of the build are registered on the
transformer first, so a model's type is among them. See the
[OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)'s
Parsing and Lowering sections for the general mechanism.

Once the application is parsed and the profile evaluated, `build` calls
`ValidateAuthoredPropertiesForTargetWithGates` with the evaluated bindings and the profile's
`spec.kubernetesVersion` and `spec.featureGates`, so a component or trait property that neither its handler or
lowering rule declares nor the engine reads itself (`scope` on a trait; `objectName`,
`labels` and `annotations` on a component whose type declares an object) is a build
error naming the field and the allowed set, rather than being silently dropped
(go-kure/launcher#408). A type that declares no schema keeps its own properties
unchecked. With a version set, a property whose Kubernetes feature gate
is off by default at that release is refused too, naming the property, the gate, the
release where it turns on and the profile's version (go-kure/launcher#1183); with no
version nothing is checked, as before. The profile's `spec.featureGates`, which needs
`spec.kubernetesVersion`, overrides a gate's state in both directions, so a cluster that
differs from its release's defaults says so (go-kure/launcher#1231); a refusal it causes
names `spec.featureGates`. The call returns the document it validated, a
copy with each explicit nested `null` stripped and each value normalized under the
schema-declared fields, and `build` transforms that copy; the parsed application is
never edited (go-kure/launcher#1282). A key accepted through `AdditionalProperties`
is left as authored, as before. The
bindings are what let a trait leave a nested required key to the capability
rendering (go-kure/launcher#765):

```text
Error: validating application file "app.yaml": component "web": trait "expose": properties: unsupported field "tls" (allowed: allowedGroups, allowedHostnameWildcard, annotations, authResponseHeaders, authSigninURL, authURL, certManagerClusterIssuer, controllerType, forceSslRedirect, gatewayName, gatewayNamespace, hostnames, ingressClassName, name, networkPolicy, rules, scope, secretName, serviceName, servicePort, sslRedirect)
```

The same check type-checks every declared property, so a value of the wrong YAML
type fails the build instead of being coerced. A handler that reads a string
property with a lenient type assertion turns a non-string into `""` and then treats
it as absent, so on such a handler alone a wrongly typed value silently becomes the
default. Through `build` it is rejected (go-kure/launcher#325):

```text
Error: validating application file "app.yaml": component "podinfo" (type "helmrelease"): properties.interval: expected string, got int
```

In package mode this runs *after* parameter resolution, because an authored `${...}`
placeholder is a bare string until it is substituted — checking a typed property
before that point would reject a document that is correct. See the OAM model's
Property schemas section for what the check does and does not cover.

`build` also hands the profile's `spec.kubernetesVersion` to the transformer as its
target version, with `spec.featureGates` beside it: a gate set there replaces the
release's answer for the Service name check too. Below Kubernetes 1.36, where the `RelaxedServiceNameValidation` feature
gate is off by default, the build refuses an application that would generate a Service
name starting with a digit: a core Service, the Services a CloudNativePG Pooler or
Cluster declares, and the `spec.serviceName` of a Prometheus, PrometheusAgent,
Alertmanager or ThanosRuler. The error names the object, the field and the name, and
is a violation of the component that owns the object. From 1.36 on, or with no version
set, nothing is checked (go-kure/launcher#1230).

### Component definitions

`build` reads every `*.yaml` file of `<app dir>/definitions/` whose `kind` is
`ComponentDefinition` (go-kure/launcher#1704) and registers the component type each declares. A
file of another kind there is left to its own loader, such as the `CapabilityDefinition` one. The
file names set no order (go-kure/launcher#1873): a definition whose type name is the short or the
qualified name of another definition's identity registers before that one, and otherwise the files
keep file name order. So two versions of one kind, declared as `batchjob` (the kind's short name) and
`batchjob-v1alpha1`, build whatever their files are called; with both, a plain `batchjob` names two
versions, so an application authors `batchjob@<version>` or `batchjob-v1alpha1`. Two definitions
that each need the other first that way are refused, naming both files. A type name that is the
short name of an unrelated kind, one the type itself does not emit, is refused for the definitions
of that kind in every file order, naming both files, since the name would no longer reach its own
type. A type name that is the short name of its own kind, as `batchjob` above, is not. A definition adds a type for a custom resource with no Go code:

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: ComponentDefinition
metadata:
  name: batch-job              # the type app.yaml authors
spec:
  emits:
    apiVersion: example.gokure.dev/v1alpha1
    kind: BatchJob
  schema:
    crd: crds/batchjob.yaml    # a path inside the definitions directory
    sha256: cfb60f39a4e9a865e50e0e0a4d176aff45c02d69a7cb87318ef0041de243df36
  markerClasses: [secret, image, url, replicas, storage, hostPath, resources, claimSpec]   # the classes the CRD was read for
  markers:
    - path: spec.image         # a node that holds an image reference
      class: image
```

The CRD file is pinned by its SHA-256, and a build refuses a file whose digest differs. A
component of the type takes the custom resource's `spec` as its properties. `build` checks the
whole object offline against the CRD's schema and refuses an unknown field, a value of the wrong
type, a missing required field and a value outside an enum or a bound. It then emits the object
as the `passthrough` component does. The document names no scope: the CRD's `spec.scope`
decides whether the object gets a namespace. The type is also known by its identity,
`<kind>.<group>@<version>` (`batchjob.example.gokure.dev@v1alpha1`). A type name that a
built-in type or another definition already holds refuses the build, and so does a model
(loaded after the definitions, so that it may name a defined type) whose short name is a defined
type's name, since it would take that type over. The model registry refuses that model, in this
build and for any library caller. The example is
[`examples/custom-component`](https://github.com/go-kure/launcher/tree/main/examples/custom-component);
the loader is [`pkg/oam/definition`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/definition).

**Definitions that ship in the binary** (go-kure/launcher#1735). `build` registers them before it reads
`definitions/`, so an application authors them with no file of its own: `vm-rule`, `vm-service-scrape`,
`vm-pod-scrape`, `vm-node-scrape`, `vm-probe`, `vm-static-scrape`, `vm-scrape-config` and `vm-user`, which
emit the kinds of the same names of `operator.victoriametrics.com/v1beta1`, each checked against the CRD of
the VictoriaMetrics operator release v0.76.0 that the binary carries. Two more emit the snapshot kinds of external-snapshotter v8.7.1,
`volume-snapshot` (`VolumeSnapshot`) and `volume-snapshot-class` (`VolumeSnapshotClass`,
cluster-scoped, whose properties are the fields of the object, as the kind has no `spec`;
go-kure/launcher#1821). `nfd-node-feature-rule` emits the cluster-scoped `NodeFeatureRule`
(`nfd.k8s-sigs.io/v1alpha1`) of node-feature-discovery v0.20.1. Six definitions of the mariadb-operator's kinds
that start no pod ship the same way: `mariadb-database`, `mariadb-user`, `mariadb-grant`, `mariadb-connection`,
`mariadb-pointintimerecovery` and `mariadb-externalmariadb` (`k8s.mariadb.com/v1alpha1`, operator
release 26.10.2; go-kure/launcher#1819). A model names such a kind by its identity, for example
`vmrule.operator.victoriametrics.com@v1beta1` or `database.k8s.mariadb.com@v1alpha1`. One model ships too, `workload@v1`: a service, a
worker or a job with an optional volume, exposure, database, monitoring, scaling and backup
(go-kure/launcher#1737; its inputs are in
[`pkg/oam/shipped`](https://github.com/go-kure/launcher/blob/main/pkg/oam/shipped/README.md), and
[`examples/workload-model`](https://github.com/go-kure/launcher/tree/main/examples/workload-model)
builds it in each mode). A definition in `definitions/` that has a shipped
type's name, or its identity, refuses the build, naming both files; a shipped type is never
replaced. [`pkg/oam/shipped`](https://github.com/go-kure/launcher/blob/main/pkg/oam/shipped/README.md)
lists what ships and where the CRDs come from.

**Models that ship in the binary.** `s3-access.launcher.gokure.dev@v1` (go-kure/launcher#1738) says how to
reach an S3 bucket: a ConfigMap of the settings and, by the credentials route, a Secret or an ExternalSecret
whose keys a `format` names. An application authors it by its identity with no `models/` directory
(`examples/s3-access`); the shipped README lists its inputs and the keys of each format.

**The check is structural.** It is the API server's own schema check, run without a cluster. CEL
rules in the CRD (`x-kubernetes-validations`) are not evaluated, and the API server's defaults
are not applied to the object that is checked or emitted, so an object that passes can still be
refused by a cluster that runs those rules. The environment policy alone reads the object with
the CRD's defaults applied (go-kure/launcher#1833), so a defaulted field can refuse the build. Only the version `emits` names is read, from a local file. An explicit `null` on a
property is refused, so a CRD's `nullable` is not reachable. The type's properties are the
CRD's declared `spec` fields: a CRD whose `spec` is open (`additionalProperties` or
`x-kubernetes-preserve-unknown-fields` on `spec` itself) is refused at load, and so is one with
a field marked `x-kubernetes-embedded-resource`, whose apiVersion, kind and metadata checks the
build does not run. A definition file and a pinned CRD file each hold one YAML document; a
second is refused.

**Pods inside the resource** (go-kure/launcher#1705). The document may list the nodes that hold a
pod spec in `spec.podSpecs` (`- spec.template.spec`; `[]` steps into array items and `{}` into map
values). `build` refuses a path the CRD cannot hold, and holds each node it finds to the checks a
Pod gets: a privileged container or host networking is refused under a policy that forbids it
(`kurel` sets none, so `NoopPolicy` denies both), with the node in the error. A pod spec the CRD's
schema shows (a node that holds the properties of a Kubernetes `PodSpec`, whatever its key is called) is
listed by `build` itself (go-kure/launcher#1833). A definition that lists no `podSpecs` and whose CRD shows none has
no pods checked: a type that embeds a pod template in a node the CRD leaves open builds with whatever it holds. The
[definition README](https://github.com/go-kure/launcher/blob/main/pkg/oam/definition/README.md#pod-specs-inside-the-resource)
has the rules.

**Hints** (go-kure/launcher#1833). When `kurel build` loads a definition from `definitions/` it writes to
stderr one line per hint, `hint: <type>: <path>: <text>`, sorted by path, for a node of the CRD the definition
does not cover where a `podSpecs` path or a marker may be wanted: a field named like a credential, an image,
a replica count or a size that no marker covers, a pod spec recognition could not list, or a node of a marker
class `markerClasses` does not state. **A hint changes no check and none of what `build` writes to stdout.** A
definition that ships with launcher draws none. The
[definition README](https://github.com/go-kure/launcher/blob/main/pkg/oam/definition/README.md#hints) has the
rules.

**Fields of the other classes** (go-kure/launcher#1818, go-kure/launcher#1833). `spec.markers` lists the
nodes that hold a secret, an image, a fetch URL, a replica count, a storage size, a volume array, resource
requirements or a claim spec, each with its class, and the build holds each to the check of that class; the
CRD is read for the resource requirements, claim specs, container images and volume arrays outside a pod spec
too, for the classes stated. `spec.markerClasses` lists the classes the author read the
CRD for. **A definition must state the classes the policy bounds, and `kurel`'s `NoopPolicy` bounds
`image` and `hostPath`, so a definition with no `markerClasses` is refused by `kurel build`**; a policy with a cpu,
memory or storage maximum also bounds `resources` and `claimSpec`, so a definition that states only the six
older classes is refused under it as `marker-class-unstated` until `resources` and `claimSpec` are added; list every
class the CRD has no field of too. The
[definition README](https://github.com/go-kure/launcher/blob/main/pkg/oam/definition/README.md#field-markers)
has the classes and the rules.

### Platform key domain

kurel derives its platform label/annotation keys under the **`launcher.gokure.dev`**
domain: the tier annotation is `launcher.gokure.dev/tier`, and synthesized
NetworkPolicies select pods via `launcher.gokure.dev/component`, valued at the
component's label value (the name itself at 63 characters or fewer, a projection beyond —
`ComponentLabelValue` in the OAM model). Every object a component owns and each of its
pod templates carries that label in the build output, and a `HelmRelease` carries a
post-renderer that sets it on the chart's pod templates, so a synthesized policy selects
its component's pods as emitted (go-kure/launcher#788); a generated source shared by the
application carries none. This is kurel's fixed
choice over the launcher library default (`gokure.dev`); other embedders set their own
domain through `TransformContext.Domain`. See the
[OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam) for the derivation
and precedence rules. kurel leaves `TransformContext.GroupsWaitForFluxObjects` unset: its
delivery is the default, so a late maker of anything a Flux object requires, a trait or a
component, and a late component making the source a Flux object names, are admitted.

| Flag | Description |
|------|-------------|
| `--profile` | Path to the `ClusterProfile` YAML. Required unless `--environment` is set; the two are mutually exclusive. |
| `--environment` | Named environment whose profile and values stand in for `--profile`/`--values` (see [Named environments](#named-environments)). Mutually exclusive with `--profile` and `--values`. |
| `--environments` | `EnvironmentSet` file declaring the `--environment` names (default: `environments.yaml` next to `app.yaml`). Requires `--environment`. |
| `-o, --output` | Output directory (default: stdout). Refused together with `-f/--output-file`. |
| `-f, --output-file` | The global flag: write the whole stream to this file instead of stdout. The file's directory must exist. A new file is created owner-only (`0600`), since the stream can carry Secret values; an existing file is replaced and keeps its mode. The path is opened like a shell `>` redirect, following a symlink, so name one only you can write to. Refused when empty, and together with `--output` or `--dry-run`. |
| `-n, --namespace` | Namespace override; must be a DNS-1123 label (at most 63 characters, no dots), like `metadata.namespace`. |
| `--cluster-id` | Cluster identifier (default `local`). |
| `--values` | Path to a values YAML file (requires a `kurel.yaml` package). The only flag that can supply an `array` or `object` parameter. |
| `--set key=value` | Set a parameter value (repeatable; requires `kurel.yaml`). Scalars only: an `array` or `object` parameter set this way is refused; use `--values` or the parameter's default. |
| `--capability-def` | Additional `CapabilityDefinition` file (repeatable). |
| `--model` | [Component model](#component-models) or [trait](#trait-documents) file (repeatable). Loaded with the package's `models/` directory, each document after the documents it names. |
| `--strict-capabilities` | Error (instead of warn) on unvalidated custom capabilities. |

Every document, the values file and the `EnvironmentSet` file are read the same way: an unquoted
date or time, such as `2026-01-01`, is its text, and a map key that is a number or a boolean is its
text as written, so `0x10` stays `0x10`. Number and boolean values keep their type. A map key is
written as plain or quoted text: a key that is an alias, that has an anchor or that has a tag is
refused, with its line.

With `--output`, the written file is named `<app.Metadata.Name>.yaml` inside that
directory. `Metadata.Name` is safe to use unescaped here because parsing already
rejects any Application whose name fails `validation.IsDNS1123Subdomain` (see the
[OAM model](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam)'s Parsing
section) before `build` ever reaches the write step, so the filename can't carry a
`/` or `..` path-traversal segment.

### Component models

A component model is a YAML document of `kind: Model` that adds a component type: it
declares inputs, computes locals with CEL and lists the components and traits it expands
to. [Component Models](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model)
describes the format. `build` loads models from two places (go-kure/launcher#1570):

1. the `models/` directory next to `app.yaml`: every `*.yaml` file in it. Subdirectories
   and other files are not read. No `models/` directory is fine.
2. each `--model <file>`.

```
my-app/
├── app.yaml
└── models/
    ├── consumers.yaml        # Model that names the other
    └── queue-consumer.yaml   # Model
```

```yaml
spec:
  components:
  - name: shop
    type: queue-consumers.example.org@v1
    properties: {image: myregistry/consumer:v1.0.0, queues: [orders, invoices]}
```

`build` reads every model file of both places first, then registers each model after the
models its components name (go-kure/launcher#1873), so the file names and the order of the flags
set no order, and a model of `models/` and a `--model` file may each name the other. Otherwise
the files keep their order, `models/` in file name order and then the flags in the order given:
a model moves only as far as the models it names require.
Two models that name each other, directly or through others, are refused, naming the files of
the cycle. The models that ship in the binary
(go-kure/launcher#1735) load before all of these, after the shipped definitions, so any model may
name them. A model of a shipped model's identity, or whose short name is a shipped type's name, is
refused, naming both files. The model's inputs are the schema of
the component's properties. A model file is read as written: `kurel.yaml` parameters are
not substituted in it.

Every `*.yaml` file in `models/` must be a model or a [trait document](#trait-documents). A bad model refuses the build with the
library's reason and the file's path: an unknown field, another `kind`, a component type that
no model file declares and nothing registered holds, a type that is already declared. One model identity given twice,
even as the same file through both places, is refused as already registered. A missing
`--model` file is an error, and so is a `models` that is not a directory. A `Model`
placed in `definitions/` is not loaded: that directory is read for
`ComponentDefinition` and `CapabilityDefinition` files only.

`build` evaluates the CEL expressions a model holds, under the library's cost, time and
size limits (see [Component Models](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/model)).
**Loading model files relies on that evaluation budget**: every call that copies a value
pays for it, including `format`, `sort` and `reverse`. The budget bounds the work of an
evaluation, and not the memory it allocates in total, so the limits are not a memory limit
of the process.

[`examples/custom-model`](https://github.com/go-kure/launcher/tree/main/examples/custom-model)
is a package with two models.

### Trait documents

A `kind: Trait` document adds a trait type that an author defines in YAML instead of Go
(go-kure/launcher#1923). It goes in the same two places as a model, `models/` and `--model`,
and the kind of each file says which loader reads it. A trait is registered by its full
identity, `<name>.<domain>@<version>`, and an `app.yaml` attaches it by that identity: a short
name is refused, naming the identity. Trait and model files order together: a trait registers
after the models its components name, and after the trait types its components and carrier traits ask for,
and a model that puts the trait on one of its components registers after the trait. Two documents
that name each other in a cycle are refused, naming the files. A trait of a shipped identity is
refused, naming both files; no trait ships yet. The environment policy's lists judge each trait
the document writes. The `kurel build` command has no policy flag, so the lists reach a build
through the library only. See the
[trait documents reference](https://github.com/go-kure/launcher/blob/main/site/content/api-reference/oam/trait-documents.md)
for the format, and
[`examples/custom-trait`](https://github.com/go-kure/launcher/tree/main/examples/custom-trait)
for a package.

**Fetches** (go-kure/launcher#1994). `kurel build` fetches the `url` of a `manifests` or `crd` component
and the chart of a `helmtemplate` component, or of a `helm` component under template delivery, from the
network. It refuses a plain `http://` request, checked on the url before any proxy is chosen, and a
connection to a non-public address (loopback, private, link-local, shared, multicast, reserved or
unspecified). The address check has one exception: where Go selects a proxy from the environment for the
request (not for a host `NO_PROXY` names, nor a loopback one), the proxy is dialled in place of the target, so
the check sees the proxy's address. `kurel` sets no policy, so no host is named as an internal source, and the
command has no flag to name one: a build that must fetch from an internal source runs through the library,
with a policy that implements `oam.InternalSourcePolicy`.

### Named environments

An environments file binds a name to a `ClusterProfile` and, optionally, a values
file, so `kurel build --environment staging` replaces a script that pairs
`--profile` with `--values` by hand (go-kure/launcher#291):

```yaml
apiVersion: launcher.gokure.dev/v1alpha1
kind: EnvironmentSet
metadata:
  name: my-app-environments   # optional
spec:
  environments:
  - name: staging
    profile: profiles/staging.yaml
    values: values/staging.yaml
  - name: prod
    profile: profiles/prod.yaml
    values: values/prod.yaml
```

`--environment <name>` behaves exactly as if the bound `--profile` and `--values` had
been passed: the output is byte-identical to that invocation. `profile` and `values`
are relative to the environments file's own directory, not the working directory, and
may not leave it: an absolute path, a `..` element, or a symlink whose target lies
outside that directory is an error, because the file's content (and, by default, its
location inside the package) is not the operator's own command line. Pass `--profile`/`--values` directly for a file elsewhere. Each name
must be a unique DNS-1123 label; `profile` is required, `values` is optional (an
Application without a `kurel.yaml` can still be bound to a profile, and a binding
with `values` on such an Application fails the same way `--values` does). The file is
strict-decoded and holds exactly one YAML document, so an unknown field or a trailing
`---` document is an error. An explicitly empty `--environment=` or `--environments=`
(an unset variable in a wrapper script) is also an error, never read as absent.

`--profile` or `--values` together with `--environment` is an error rather than an
override, so a build never silently mixes an environment's half with an explicit
flag. `--set` stays available and overrides the environment's values key by key, as
it overrides `--values`.

The file is a deployer input, deliberately separate from `kurel.yaml`: the package
descriptor is the package author's public API, while the profile belongs to whoever
operates the target cluster. Bindings carry no policy, constraint or limit model —
they name a profile+values pair and nothing more.

`build` generates the manifests it outputs directly from the transform result
(`oam.GenerateApplications`), each application once, and refuses the document when two
of its applications generate the same object (API group, kind, namespace and name): a
component and another component's trait, two components, or two traits, which would each
deploy that object, the last applied winning. The error names the object and both
producers, and nothing is written (go-kure/launcher#646). That generation never
constructs or walks a kure `layout.ManifestLayout`. A component whose config implements the optional
`layout.LayoutAugmenter` interface fails the build outright, naming the
component, **unless** it also implements `oam.LayoutAugmentationCoverage` and
its `GenerateCoversAugmentLayout()` returns `true` — meaning its plain
`Generate` output is already a complete superset of whatever `AugmentLayout`
would otherwise add, so skipping the layout walk loses nothing. The `helmtemplate` component (which
only repartitions `Generate`'s own flat output into hook-group child layouts,
adding no resources) opts in and builds normally, and so does a `helm` component
under `delivery: template`, which lowers to it — see the
[Component Handlers](https://pkg.go.dev/github.com/go-kure/launcher/pkg/oam/builtin/components)
helmtemplate section. Any other `LayoutAugmenter` that doesn't implement
`oam.LayoutAugmentationCoverage` at all still fails closed, the same as before
this opt-out existed. A `helm` component under `valuesMode: configMap` is not a
`LayoutAugmenter` either: its values `ConfigMap` comes from a `configmap` trait
on the `helmrelease` it lowers to, ordinary trait output, so `build` emits it
after the HelmRelease. The same holds for `secretValues`: its values `Secret`
comes from a `secret` trait and is written to the output in clear form (base64),
so a build's output is as sensitive as the `secretValues` it was given.

### Warnings

A build that renders no objects warns `no resources generated` on stderr and writes no
`<app>.yaml` (one an earlier build wrote stays). With `-f` it writes the empty stream, so
the file never keeps an earlier build's manifests. A build also warns, on stderr and with
unchanged output, once per PersistentVolume or PersistentVolumeClaim that carries the Flux
force annotation itself or that the `force-replace` trait covers. One that carries the
annotation is force-applied: Flux deletes and recreates it on an immutable-field change, and
the warning lists the trait's intent as a second reason where both hold. One under the
trait's intent alone gets a conditional warning: the output carries no mapping of that
intent, so the warning describes what a consumer's delivery workflow would do where it maps
the intent, not what the output does (go-kure/launcher#720; `force_warning_test.go`).

### No delivery output

`build` writes the application's objects and nothing that delivers them. The
`--oci-repository` and `--oci-tag` flags are gone, with the per-bundle artifact directories
and the Flux `OCIRepository` and `Kustomization` objects they wrote
(go-kure/launcher#781): how an application is delivered belongs to the consumer that
delivers it, see `docs/delivery-scope.md`.

The `prune-protection` and `force-replace` traits state a delivery intent on the
application (`Application.Delivery`, go-kure/launcher#782), which this output has no
place for: the two traits no longer show in it. A consumer that applies the output
through a Kustomization of its own loses the effect; to keep it, it builds through the
library and reads `Application.Delivery`.

## Global flags

Available on all commands (defined in [`pkg/cmd/shared/options`](https://pkg.go.dev/github.com/go-kure/launcher/pkg/cmd/shared/options)):

| Flag | Description |
|------|-------------|
| `-c, --config` | Config file (default `$HOME/.kurel.yaml`). |
| `-v, --verbose` | Verbose output. |
| `--debug` | Debug output (implies verbose). |
| `--strict` | Treat warnings as errors. |
| `-o, --output` | Output format: `yaml`\|`json`\|`table`\|`wide`\|`name`. |
| `-f, --output-file` | Write output to a file instead of stdout (`build` honours it, go-kure/launcher#795). |
| `--no-headers`, `--show-labels`, `--wide` | Table-output controls. |
| `--dry-run` | Print generated resources without writing files. |
| `-n, --namespace` | Target namespace. |

## Examples

```bash
# Render to stdout using a cluster profile
kurel build ./app.yaml --profile profiles/minimal.yaml

# Render a parameterized package to a directory with overrides
kurel build ./mypackage --profile profiles/prod.yaml -o out/ \
  --values values.yaml --set replicas=3

# Render the prod environment declared in ./mypackage/environments.yaml
kurel build ./mypackage --environment prod -o out/
```

The package comment in `doc.go` gives the one-paragraph summary of the command's parts.
