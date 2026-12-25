package components

import (
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/oam"
)

// The bounds the workload types declare (oam.PropertySchema.BoundedBy,
// go-kure/launcher#1580): which classes of refusal by the environment policy an
// authored value can cause, by property.
//
// No schema fragment carries one. A type states its own in its PropertySchema,
// through oam.DeclareBounds and with the arguments that say which of these
// properties it has, so a type that shares a fragment and is held to no test
// publishes none. The registry package's TestBoundedBy tests hold every entry
// to a refusal, and fail for one with no row.

// containerBounds are the bounds of one container's fields: the main
// container's with prefix "", an init container's or a sidecar's with the path
// of its list's items. Each probe and lifecycle hook is an open node, and a
// credential header in its httpGet is refused under a policy that forbids
// explicit secrets (go-kure/launcher#1860).
func containerBounds(prefix string) map[string][]oam.RefusalClass {
	maximum := []oam.RefusalClass{oam.RefusalResourceMaximum}
	// A request alone is also held to the limit the policy defaults.
	request := []oam.RefusalClass{oam.RefusalResourceMaximum, oam.RefusalResourceDefaultLimit}
	secret := []oam.RefusalClass{oam.RefusalExplicitSecret}
	return map[string][]oam.RefusalClass{
		prefix + "probes.readiness":                           secret,
		prefix + "probes.liveness":                            secret,
		prefix + "probes.startup":                             secret,
		prefix + "lifecycle.postStart":                        secret,
		prefix + "lifecycle.preStop":                          secret,
		prefix + "image":                                      {oam.RefusalRegistry},
		prefix + "resources.requests.cpu":                     request,
		prefix + "resources.requests.memory":                  request,
		prefix + "resources.limits.cpu":                       maximum,
		prefix + "resources.limits.memory":                    maximum,
		prefix + "securityContext.privileged":                 {oam.RefusalPrivileged},
		prefix + "securityContext.windowsOptions.hostProcess": {oam.RefusalPrivileged},
		prefix + "securityContext.capabilities.add":           {oam.RefusalContainerCapability},
	}
}

// workloadBounds are the bounds of a type built from the shared container and
// pod fragments. sidecars and replicas say whether the type has `sidecars` and
// a `replicas` the policy holds.
func workloadBounds(sidecars, replicas bool) map[string][]oam.RefusalClass {
	maximum := []oam.RefusalClass{oam.RefusalResourceMaximum}
	hostNamespace := []oam.RefusalClass{oam.RefusalHostNamespace}
	b := map[string][]oam.RefusalClass{
		"hostNetwork": hostNamespace,
		"hostPID":     hostNamespace,
		"hostIPC":     hostNamespace,
		"podSecurityContext.windowsOptions.hostProcess": {oam.RefusalPrivileged},
		"podResources.requests.cpu":                     maximum,
		"podResources.requests.memory":                  maximum,
		"podResources.limits.cpu":                       maximum,
		"podResources.limits.memory":                    maximum,
		// A hostPath volume is refused by its type. The two nested sources are
		// open: the storage a claim template asks for, and the image reference.
		"volumes[].type":      {oam.RefusalHostPath},
		"volumes[].ephemeral": {oam.RefusalStorageMaximum},
		"volumes[].image":     {oam.RefusalRegistry},
	}
	maps.Copy(b, containerBounds(""))
	maps.Copy(b, containerBounds("initContainers[]."))
	if sidecars {
		maps.Copy(b, containerBounds("sidecars[]."))
	}
	if replicas {
		b["replicas"] = []oam.RefusalClass{oam.RefusalReplicaMaximum}
	}
	return b
}

// roleBounds are the bounds of webservice and worker: those of the deployment
// they emit, and the storage a `pvc` volume asks for with `size`. Only these two
// types read that key, and their claim is held to the storage maximum. The
// schema declares no `size` on a volume, so the volume, an open node, lists the
// class.
func roleBounds() map[string][]oam.RefusalClass {
	b := workloadBounds(true, true)
	b["volumes[]"] = []oam.RefusalClass{oam.RefusalStorageMaximum}
	return b
}

// podBounds are the bounds of a pod written as the API type (the pod kind).
// Its containers, volumes, security context and resources are open nodes, so
// each lists the classes of every value below it: a container's credential
// header in a probe or lifecycle hook is explicit-secret (go-kure/launcher#1860).
func podBounds() map[string][]oam.RefusalClass {
	containers := []oam.RefusalClass{oam.RefusalPrivileged, oam.RefusalContainerCapability, oam.RefusalRegistry, oam.RefusalResourceMaximum, oam.RefusalExplicitSecret}
	hostNamespace := []oam.RefusalClass{oam.RefusalHostNamespace}
	return map[string][]oam.RefusalClass{
		"containers":      containers,
		"initContainers":  containers,
		"hostNetwork":     hostNamespace,
		"hostPID":         hostNamespace,
		"hostIPC":         hostNamespace,
		"securityContext": {oam.RefusalPrivileged},
		"resources":       {oam.RefusalResourceMaximum},
		"volumes":         {oam.RefusalHostPath, oam.RefusalRegistry, oam.RefusalStorageMaximum},
	}
}

// registryBounds are the bounds of a type that has the policy hold the properties
// at paths, each an address or an image reference the object is fetched from, to
// the allowed registries. The types that use it:
//   - the url of gitrepository, helmrepository, ocirepository and
//     resourcesetinputprovider, and `source.url` of oci and helm (whose generated
//     HelmRepository, OCIRepository or GitRepository, and under template delivery
//     helmtemplate, raise the refusal);
//   - bucket, and the inline Bucket source of helm (`source.`), on `endpoint` and,
//     for the gcp provider, on `provider`, whose host Flux does not read from the
//     endpoint;
//   - `image` of imagerepository;
//   - `chart` of helmrelease, an open node: only a chart template of kind
//     OCIRepository names a host, in its `spec.url`;
//   - the `url` of crd, a redirect to another host included. Its `inline` source
//     declares nothing: a CustomResourceDefinition passes the check on the
//     objects of a document, and any other object is refused as no CRD, a plain
//     error.
func registryBounds(paths ...string) map[string][]oam.RefusalClass {
	b := map[string][]oam.RefusalClass{}
	for _, path := range paths {
		b[path] = []oam.RefusalClass{oam.RefusalRegistry}
	}
	return b
}

// documentClasses are the classes of the refusals of the objects of a document a
// handler reads object by object. A core Secret is refused under a policy that
// forbids explicit secrets (enforceExplicitSecretObject), an object that cannot
// be read is refused (an unregistered workload version, an autoscaler whose
// maxReplicas is no integer), and every other object is held to the check a
// chart's rendered objects are held to (enforceRenderedObjectPolicy): the pod
// classes of podBounds on a pod, the storage a claim asks for and a
// PersistentVolume's capacity and hostPath source, and the replica maximum. The
// image reference level (ValidateImageRefAt) and the refusal of ephemeral
// containers are plain errors and no class. RefusalObjectKind is the transform's
// check on every application, which no property carries.
func documentClasses() []oam.RefusalClass {
	return slices.Concat(podTemplateBoundsOn("template", false)["template"],
		[]oam.RefusalClass{oam.RefusalReplicaMaximum, oam.RefusalExplicitSecret, oam.RefusalUnreadableObject})
}

// manifestsBounds are the bounds of the manifests type. The url is held to the
// allowed registries, on every redirect hop too. The objects of the source,
// written inline or fetched from the url, are held to the checks of
// documentClasses (enforceManifestPolicy), so both properties list those
// classes: the document is the value of inline and is what url names.
func manifestsBounds() map[string][]oam.RefusalClass {
	return map[string][]oam.RefusalClass{
		"inline": documentClasses(),
		"url":    documentClasses(),
	}
}

// persistentVolumeBounds are the bounds of persistentvolume
// (enforcePersistentVolumePolicy): a hostPath or a local source, each a path on
// the node, refused unless the policy allows hostPath volumes, and the storage a
// volume's capacity gives, held to the storage maximum. `capacity` is an open
// object and only its `storage` key is read, so the class sits on the node. A csi
// or flexVolume source is not checked, and declares nothing.
func persistentVolumeBounds() map[string][]oam.RefusalClass {
	hostPath := []oam.RefusalClass{oam.RefusalHostPath}
	return map[string][]oam.RefusalClass{
		"hostPath": hostPath,
		"local":    hostPath,
		"capacity": {oam.RefusalStorageMaximum},
	}
}

// issuerBounds are the bounds of issuer and clusterissuer (enforceIssuerPolicy):
// the cpu and memory of the pod an ACME HTTP01 solver starts, written below
// `acme`, an open node.
func issuerBounds() map[string][]oam.RefusalClass {
	return map[string][]oam.RefusalClass{"acme": {oam.RefusalResourceMaximum}}
}

// secretStoreBounds are the bounds of secretstore and clustersecretstore
// (enforceSecretStorePolicy): a credential written as the `value` of a union, or
// as the data of the fake provider, below `provider`, an open node.
func secretStoreBounds() map[string][]oam.RefusalClass {
	return map[string][]oam.RefusalClass{"provider": {oam.RefusalExplicitSecret}}
}

// targetManifestBounds are the bounds of the object an ExternalSecret has the
// operator write instead of a Secret, `target.manifest` (enforceTargetManifest),
// on the open node that holds it: `target` of externalsecret, and
// `externalSecretSpec` of clusterexternalsecret. A core Secret is refused under a
// policy that forbids explicit secrets; a kind the policy reads is refused under
// any applied policy, which no limit lifts.
func targetManifestBounds(node string) map[string][]oam.RefusalClass {
	return map[string][]oam.RefusalClass{node: {oam.RefusalExplicitSecret, oam.RefusalUnreadableObject}}
}

// monitoringBounds are the bounds the three Prometheus operator workload kinds
// share (enforceMonitoringWorkloadPolicy): the pod count, the main container's
// image (also refused unset under an allowlist, the operator then choosing it),
// the claim the storage block makes, and its cpu and memory, and the pod fields
// the operator copies into its pods. Those are open nodes, so each lists the
// classes of every value below it: the containers and init containers include
// the patch of a container the operator generates, whose reloader image the
// allowlist cannot hold unless a patch names one; the volumes, a hostPath, the
// claim of an ephemeral volume and an image volume. The operator fills a memory
// request of 200Mi where alertmanager's and thanosruler's `resources` names none:
// that refusal sits on `resources`, which decides it.
func monitoringBounds() map[string][]oam.RefusalClass {
	pod := podBounds()
	return map[string][]oam.RefusalClass{
		"replicas":       {oam.RefusalReplicaMaximum},
		"image":          {oam.RefusalRegistry},
		"storage":        {oam.RefusalStorageMaximum},
		"resources":      {oam.RefusalResourceMaximum},
		"volumes":        pod["volumes"],
		"containers":     pod["containers"],
		"initContainers": pod["initContainers"],
	}
}

// monitoringPodBounds are the bounds of the pod fields a Prometheus or an
// Alertmanager has and a ThanosRuler has not: the host network, and the
// pod-level hostProcess switch, which the API refuses without it.
func monitoringPodBounds() map[string][]oam.RefusalClass {
	pod := podBounds()
	return map[string][]oam.RefusalClass{
		"hostNetwork":     pod["hostNetwork"],
		"securityContext": pod["securityContext"],
	}
}

// secretBounds are the bounds of the properties that hold a credential in the
// clear, refused under a policy that forbids explicit secrets.
func secretBounds(paths ...string) map[string][]oam.RefusalClass {
	b := map[string][]oam.RefusalClass{}
	for _, path := range paths {
		b[path] = []oam.RefusalClass{oam.RefusalExplicitSecret}
	}
	return b
}

// prometheusBounds are the bounds of prometheus: those of monitoringBounds and
// monitoringPodBounds, the `shards` that multiply `replicas`, the Thanos sidecar
// (`thanos`: its image and its resources), and the bearer token of the remote
// write and remote read endpoints and of the API server.
func prometheusBounds() map[string][]oam.RefusalClass {
	b := monitoringBounds()
	maps.Copy(b, monitoringPodBounds())
	maps.Copy(b, secretBounds("remoteWrite", "remoteRead", "apiserverConfig"))
	b["shards"] = []oam.RefusalClass{oam.RefusalReplicaMaximum}
	b["thanos"] = []oam.RefusalClass{oam.RefusalRegistry, oam.RefusalResourceMaximum}
	return b
}

// alertmanagerBounds are the bounds of alertmanager: monitoringBounds and
// monitoringPodBounds. It holds no credential in the clear.
func alertmanagerBounds() map[string][]oam.RefusalClass {
	b := monitoringBounds()
	maps.Copy(b, monitoringPodBounds())
	return b
}

// thanosRulerBounds are the bounds of thanosruler: monitoringBounds and the
// bearer token of its remote write endpoints. It has no host network, and its
// pod-level hostProcess is refused as invalid before the policy (the API needs
// the host network for it), so `securityContext` declares nothing.
func thanosRulerBounds() map[string][]oam.RefusalClass {
	b := monitoringBounds()
	maps.Copy(b, secretBounds("remoteWrite"))
	return b
}

// volsyncBounds are the bounds of replicationsource and replicationdestination
// (enforceVolsyncMovers). Every mover holds the storage of the volume it
// provisions (`capacity`, and for restic `cacheCapacity`, for a source's
// syncthing `configCapacity`) to the storage maximum, and the cpu and memory of
// `moverResources` to the maxima. The rsync-over-SSH mover is run as root with
// seven added capabilities whenever it is authored, so the mover itself declares
// `container-capability`, and it has no security context; every other mover
// declares `privileged` at `moverSecurityContext.windowsOptions.hostProcess`. A
// destination has no syncthing mover.
func volsyncBounds(syncthing bool) map[string][]oam.RefusalClass {
	b := map[string][]oam.RefusalClass{
		"rsync": {oam.RefusalContainerCapability},
	}
	storage := []string{"rsync.capacity", "rsyncTLS.capacity", "rclone.capacity", "restic.capacity", "restic.cacheCapacity"}
	movers := []string{"rsync", "rsyncTLS", "rclone", "restic"}
	if syncthing {
		storage = append(storage, "syncthing.configCapacity")
		movers = append(movers, "syncthing")
	}
	for _, path := range storage {
		b[path] = []oam.RefusalClass{oam.RefusalStorageMaximum}
	}
	for _, mover := range movers {
		b[mover+".moverResources"] = []oam.RefusalClass{oam.RefusalResourceMaximum}
		if mover != "rsync" {
			b[mover+".moverSecurityContext.windowsOptions.hostProcess"] = []oam.RefusalClass{oam.RefusalPrivileged}
		}
	}
	return b
}

// passthroughBounds are the bounds of the passthrough type: its `object`, an
// open node, is the one object it emits, held to the checks of documentClasses
// (enforcePassthroughPolicy).
func passthroughBounds() map[string][]oam.RefusalClass {
	return map[string][]oam.RefusalClass{"object": documentClasses()}
}

// renderedClasses are the classes of the refusals of the objects a chart
// renders (enforceRenderedObjectPolicy): those of documentClasses without
// explicit-secret, since a Secret a chart renders is not refused
// (enforceExplicitSecretObject is no part of that check).
func renderedClasses() []oam.RefusalClass {
	return slices.DeleteFunc(documentClasses(), func(c oam.RefusalClass) bool { return c == oam.RefusalExplicitSecret })
}

// helmTemplateBounds are the bounds of helmtemplate: the host source.url is
// fetched from, and the two open nodes a value of which reaches the render.
// `values` lists renderedClasses: a value there alone can cause each. A value at
// `secretValues` can cause the same and also the refusal of the property itself
// (HelmTemplateConfig.ApplyPolicy), under a policy that forbids explicit
// secrets, so it lists every class of documentClasses. source.url, chart and
// version name the chart and no value at one causes a rendered class alone: they
// declare none of these (the contract of oam.PropertySchema.BoundedBy).
func helmTemplateBounds() map[string][]oam.RefusalClass {
	b := registryBounds("source.url")
	b["values"] = renderedClasses()
	b["secretValues"] = documentClasses()
	return b
}

// helmBounds are the bounds of helm: the registry bounds of its sources, and
// explicit-secret on secretValues, which a secret trait on the HelmRelease
// refuses under delivery: flux and the helmtemplate it lowers to refuses under
// delivery: template. `values` declares none: under delivery: flux the cluster
// renders the chart and no object is read, and under delivery: template the
// helmtemplate holds it as helmTemplateBounds says.
func helmBounds() map[string][]oam.RefusalClass {
	b := registryBounds("source.url", "source.endpoint", "source.provider")
	maps.Copy(b, secretBounds("secretValues"))
	return b
}

// podTemplateBounds are the bounds of a type that holds its pod below one open
// `template` node: every class of podBounds, on that node. replicas says
// whether the type has a `replicas` the policy holds.
func podTemplateBounds(replicas bool) map[string][]oam.RefusalClass {
	return podTemplateBoundsOn("template", replicas)
}

// podTemplateBoundsOn is podTemplateBounds for a type whose open node is key, as
// `jobTemplate` is for a CronJob, whose pod sits below it.
func podTemplateBoundsOn(key string, replicas bool) map[string][]oam.RefusalClass {
	b := map[string][]oam.RefusalClass{key: slices.Concat(slices.Collect(maps.Values(podBounds()))...)}
	if replicas {
		b["replicas"] = []oam.RefusalClass{oam.RefusalReplicaMaximum}
	}
	return b
}

// The bounds of the CloudNativePG kinds and of postgresql, which lowers onto
// them. Each is read from the kind's ApplyPolicy; the structured properties of a
// kind are open nodes, so a class sits on the node and is raised by a value below
// it.

// cnpgClusterBounds are the bounds of cnpg-cluster (CnpgClusterConfig.ApplyPolicy):
// the instance count, the cpu and memory requests and limits of `resources`, the
// storage request of every volume the Cluster asks for (`storage`, `walStorage`,
// each of `tablespaces` and the claim of `ephemeralVolumeSource`), the image
// (`imageName`, and the image of each of the `postgresql.extensions`), and the
// privilege of the two security contexts. A Cluster that names neither
// `imageName` nor `imageCatalogRef` is refused under an allowlist, since the
// operator then chooses the image: the class and the property of the authored form.
func cnpgClusterBounds() map[string][]oam.RefusalClass {
	storage := []oam.RefusalClass{oam.RefusalStorageMaximum}
	return map[string][]oam.RefusalClass{
		"instances":             {oam.RefusalReplicaMaximum},
		"resources":             {oam.RefusalResourceMaximum},
		"storage":               storage,
		"walStorage":            storage,
		"tablespaces":           storage,
		"ephemeralVolumeSource": storage,
		"imageName":             {oam.RefusalRegistry},
		"postgresql":            {oam.RefusalRegistry},
		"securityContext":       {oam.RefusalPrivileged, oam.RefusalContainerCapability},
		"podSecurityContext":    {oam.RefusalPrivileged},
	}
}

// cnpgPoolerBounds are the bounds of cnpg-pooler (CnpgPoolerConfig.ApplyPolicy):
// the image PgBouncer runs (a Pooler that names it by none of `pgbouncer.image`,
// `pgbouncer.imageCatalogRef` and an image of a template container named
// "pgbouncer" leaves it to the operator, and is refused under an allowlist),
// and every class the pod template
// is held to (enforcePodTemplatePolicy), those of a pod on the one `template`
// node. The instance count is deliberately not policed.
func cnpgPoolerBounds() map[string][]oam.RefusalClass {
	b := podTemplateBoundsOn("template", false)
	b["pgbouncer"] = []oam.RefusalClass{oam.RefusalRegistry}
	return b
}

// cnpgObjectStoreBounds are the bounds of cnpg-objectstore: the cpu and memory
// of the plugin sidecar, in `instanceSidecarConfiguration.resources`, an open
// node below an open node.
func cnpgObjectStoreBounds() map[string][]oam.RefusalClass {
	return map[string][]oam.RefusalClass{"instanceSidecarConfiguration": {oam.RefusalResourceMaximum}}
}

// cnpgImageCatalogBounds are the bounds of cnpg-imagecatalog and
// cnpg-clusterimagecatalog (enforceCnpgImageCatalogPolicy): the registry of the
// three fields that name an image, `images[].image`, the image volume of
// `images[].extensions[]` and `componentImages[].image`, declared on the two lists.
func cnpgImageCatalogBounds() map[string][]oam.RefusalClass {
	return registryBounds("images", "componentImages")
}

// postgresqlBounds are the bounds of postgresql, from the Cluster and the Pooler
// it lowers to: `replicas` is the Cluster's instance count, `imageName` its
// image (the default composed from `version` is refused as an authored one is),
// `resources` and `storageSize` its cpu and memory and its storage (the 1Gi
// fallback included), and the open `pooler` node holds the PgBouncer image, which
// a pooler that names none leaves to the operator.
func postgresqlBounds() map[string][]oam.RefusalClass {
	maximum := []oam.RefusalClass{oam.RefusalResourceMaximum}
	return map[string][]oam.RefusalClass{
		"replicas":                  {oam.RefusalReplicaMaximum},
		"imageName":                 {oam.RefusalRegistry},
		"pooler":                    {oam.RefusalRegistry},
		"resources.requests.cpu":    maximum,
		"resources.requests.memory": maximum,
		"resources.limits.cpu":      maximum,
		"resources.limits.memory":   maximum,
		"storageSize":               {oam.RefusalStorageMaximum},
	}
}
