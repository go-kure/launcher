package components

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	mdbv1 "github.com/mariadb-operator/mariadb-operator/v26/api/v1alpha1"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// imageFieldPolicy lists the registries images may come from and is the no-op
// policy otherwise.
type imageFieldPolicy struct {
	oam.NoopPolicy
	allowed []string
}

func (p *imageFieldPolicy) AllowedRegistries() []string { return p.allowed }

// mdbListedImage is a MariaDB image from the registry
// TestImageFields_HeldOrListed allows.
const mdbListedImage = "registry.example/team/mariadb:11.8.5"

// mdbReplicated is a MariaDB with replication enabled, running the agent and
// the init container, with the instance image from the allowed registry.
func mdbReplicated(agent mdbv1.Agent, init mdbv1.InitContainer) *mdbv1.MariaDBSpec {
	return &mdbv1.MariaDBSpec{Image: mdbListedImage, Replication: &mdbv1.Replication{Enabled: true, ReplicationSpec: mdbv1.ReplicationSpec{Agent: agent, InitContainer: init}}}
}

// mdbGalera is mdbReplicated for galera.
func mdbGalera(agent mdbv1.Agent, init mdbv1.InitContainer) *mdbv1.MariaDBSpec {
	return &mdbv1.MariaDBSpec{Image: mdbListedImage, Galera: &mdbv1.Galera{Enabled: true, GaleraSpec: mdbv1.GaleraSpec{Agent: agent, InitContainer: init}}}
}

// amListedImage is an Alertmanager image from the registry
// TestImageFields_HeldOrListed allows.
func amListedImage() *string {
	image := "registry.example/prometheus/alertmanager:v0.28.1"
	return &image
}

// amPatched is spec with both config-reloader containers the operator
// generates patched with an image from the registry
// TestImageFields_HeldOrListed allows: under allowed registries an unpatched
// one is refused, as the operator would choose its image.
func amPatched(spec monitoringv1.AlertmanagerSpec) *monitoringv1.AlertmanagerSpec {
	const reloader = "registry.example/prometheus-operator/prometheus-config-reloader:v0.94.1"
	spec.Containers = append(slices.Clone(spec.Containers), corev1.Container{Name: "config-reloader", Image: reloader})
	spec.InitContainers = append(slices.Clone(spec.InitContainers), corev1.Container{Name: "init-config-reloader", Image: reloader})
	return &spec
}

// trListedImage is a thanos-ruler image from the registry
// TestImageFields_HeldOrListed allows.
const trListedImage = "registry.example/thanos/thanos:v0.39.2"

// trPatched is spec with the config-reloader container the operator generates
// patched with an image from that registry: under allowed registries an
// unpatched one is refused, as the operator would choose its image.
func trPatched(spec monitoringv1.ThanosRulerSpec) *monitoringv1.ThanosRulerSpec {
	spec.Containers = append(slices.Clone(spec.Containers), corev1.Container{Name: "config-reloader", Image: "registry.example/prometheus-operator/prometheus-config-reloader:v0.94.1"})
	return &spec
}

// pmListedImage is a Prometheus image from the registry
// TestImageFields_HeldOrListed allows.
func pmListedImage() *string {
	image := "registry.example/prometheus/prometheus:v3.5.0"
	return &image
}

// pmPatched is spec with both config-reloader containers the operator
// generates patched with an image from that registry: under allowed registries
// an unpatched one is refused, as the operator would choose its image.
func pmPatched(spec monitoringv1.PrometheusSpec) *monitoringv1.PrometheusSpec {
	const reloader = "registry.example/prometheus-operator/prometheus-config-reloader:v0.94.1"
	spec.Containers = append(slices.Clone(spec.Containers), corev1.Container{Name: "config-reloader", Image: reloader})
	spec.InitContainers = append(slices.Clone(spec.InitContainers), corev1.Container{Name: "init-config-reloader", Image: reloader})
	return &spec
}

// imageFieldType is a type whose document can name an image, and how each of
// its fields that could is accounted for.
type imageFieldType struct {
	name string
	typ  reflect.Type
	// held is, by json path, each field whose image is held to the allowed
	// registries: the check the build runs on a value of the type whose field
	// at that path names reference. For a field that is an image volume source
	// the path is the source's and the image is its reference.
	held map[string]func(reference string, p oam.EnvironmentPolicy) error
	// tagged is, for each held field, the check the build runs with or without
	// a policy on a value of the type whose field at that path names reference:
	// the tag rule (ValidateImageRef).
	tagged map[string]imageTagCheck
	// notHeld is, by json path, each field with "image" in its name that is not
	// held, and why.
	notHeld map[string]string
}

// imageTagCheck is the tag rule on one held field.
type imageTagCheck struct {
	check func(reference string) error
	// emptyRefused says why the field must name an image. Left empty for a
	// field the document may leave out: an empty reference names no image
	// there, and the tag rule skips it, as the registry rule does unless
	// emptyNotAllowed says otherwise.
	emptyRefused string
	// emptyNotAllowed says why the registry rule refuses an empty reference
	// that the tag rule skips: the document may leave the field out, and
	// something outside it then chooses an image no allowlist reaches.
	emptyNotAllowed string
}

// podSpecTagRule is the tag rule of the pod-spec kinds on ps
// (validateAuthoredPodSpec), which refuses a pod spec that lists no container:
// one is added when ps has none.
func podSpecTagRule(ps corev1.PodSpec) error {
	if ps.Containers == nil {
		ps.Containers = []corev1.Container{{Name: "app", Image: "registry.example/team/app:1.0.0"}}
	}
	return validateAuthoredPodSpec("", &ps, false)
}

// poolerTagRule is the cnpg-pooler kind's parse-time check on spec, for the
// Pooler "pool" of the cluster "db".
func poolerTagRule(spec cnpgv1.PoolerSpec) error {
	spec.Cluster.Name = "db"
	if spec.PgBouncer == nil {
		spec.PgBouncer = &cnpgv1.PgBouncerSpec{}
	}
	return (&CnpgPoolerConfig{Name: "pool", Spec: spec}).validate("pool")
}

// poolerTemplateTagRule is poolerTagRule on a Pooler whose pod template has
// the given spec.
func poolerTemplateTagRule(ps corev1.PodSpec) error {
	if ps.Containers == nil {
		ps.Containers = []corev1.Container{}
	}
	return poolerTagRule(cnpgv1.PoolerSpec{Template: &cnpgv1.PodTemplateSpec{Spec: ps}})
}

// imageFieldTypes are the types the registry rule and the tag rule are derived
// over.
var imageFieldTypes = []imageFieldType{
	{
		// The alertmanager kind: its own image, and the containers and volumes
		// it lists through the shared check. A listed container named for none
		// the operator generates must name its image; one named for a container
		// the operator generates is merged into that container and may leave it
		// out. Under allowed registries the spec's own image and the images of
		// the two config-reloaders may not be left to the operator, so the
		// checks of the other fields name them from the allowed registry.
		name: "alertmanager spec",
		typ:  reflect.TypeFor[monitoringv1.AlertmanagerSpec](),
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"image": func(reference string, p oam.EnvironmentPolicy) error {
				return alertmanagerKind.enforce(amPatched(monitoringv1.AlertmanagerSpec{Image: &reference}), p)
			},
			"containers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return alertmanagerKind.enforce(amPatched(monitoringv1.AlertmanagerSpec{Image: amListedImage(), Containers: []corev1.Container{{Name: "sidecar", Image: reference}}}), p)
			},
			"initContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return alertmanagerKind.enforce(amPatched(monitoringv1.AlertmanagerSpec{Image: amListedImage(), InitContainers: []corev1.Container{{Name: "init", Image: reference}}}), p)
			},
			"volumes[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return alertmanagerKind.enforce(amPatched(monitoringv1.AlertmanagerSpec{Image: amListedImage(), Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}}), p)
			},
		},
		tagged: map[string]imageTagCheck{
			"image": {check: func(reference string) error {
				return validateAlertmanager(&monitoringv1.AlertmanagerSpec{Image: &reference, Version: "v0.28.1"})
			}, emptyNotAllowed: "unset, the operator chooses the image the pods run"},
			"containers[].image": {check: func(reference string) error {
				return validateAlertmanager(&monitoringv1.AlertmanagerSpec{Containers: []corev1.Container{{Name: "sidecar", Image: reference}}})
			}, emptyRefused: "a listed container the operator generates none of is added as written, and no pod runs one without an image"},
			"initContainers[].image": {check: func(reference string) error {
				return validateAlertmanager(&monitoringv1.AlertmanagerSpec{InitContainers: []corev1.Container{{Name: "init", Image: reference}}})
			}, emptyRefused: "a listed init container the operator generates none of is added as written, and no pod runs one without an image"},
			"volumes[].image": {check: func(reference string) error {
				return validateAlertmanager(&monitoringv1.AlertmanagerSpec{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}})
			}},
		},
		notHeld: map[string]string{
			"baseImage":                        "refused when not empty, with or without a policy (validateAlertmanager): the operator composes the image it yields outside what the object states",
			"imagePullPolicy":                  "says when the image is pulled, not which image",
			"containers[].imagePullPolicy":     "says when the image is pulled, not which image",
			"initContainers[].imagePullPolicy": "says when the image is pulled, not which image",
			"imagePullSecrets":                 "names the Secrets holding registry credentials, not an image",
			"volumes[].rbd.image":              "the name of a Ceph RBD block image in a pool, not an OCI image reference",
		},
	},
	{
		// The cnpg-imagecatalog and cnpg-clusterimagecatalog kinds, which share the
		// spec and the check. Major is set so the catalog is one the API would take.
		name: "cnpg image catalog spec",
		typ:  reflect.TypeFor[cnpgv1.ImageCatalogSpec](),
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"images[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceCnpgImageCatalogPolicy(&cnpgv1.ImageCatalogSpec{Images: []cnpgv1.CatalogImage{{Image: reference, Major: 18}}}, p)
			},
			"images[].extensions[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceCnpgImageCatalogPolicy(&cnpgv1.ImageCatalogSpec{Images: []cnpgv1.CatalogImage{{
					Image: "registry.example/team/postgresql:18",
					Major: 18,
					Extensions: []cnpgv1.ExtensionConfiguration{{
						Name:              "ext",
						ImageVolumeSource: corev1.ImageVolumeSource{Reference: reference},
					}},
				}}}, p)
			},
			"componentImages[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceCnpgImageCatalogPolicy(&cnpgv1.ImageCatalogSpec{ComponentImages: []cnpgv1.CatalogComponentImage{{Key: "pgbouncer", Image: reference}}}, p)
			},
		},
		// The check is the kinds' validate step, which config runs on every
		// catalog it decodes, with or without a policy.
		tagged: map[string]imageTagCheck{
			"images[].image": {
				check: func(reference string) error {
					return validateCnpgImageCatalog(&cnpgv1.ImageCatalogSpec{Images: []cnpgv1.CatalogImage{{Image: reference, Major: 18}}})
				},
				emptyRefused: "the CRD requires the image of a catalog entry: it is what a Cluster of that major version runs",
			},
			"images[].extensions[].image": {check: func(reference string) error {
				return validateCnpgImageCatalog(&cnpgv1.ImageCatalogSpec{Images: []cnpgv1.CatalogImage{{
					Image: "registry.example/team/postgresql:18",
					Major: 18,
					Extensions: []cnpgv1.ExtensionConfiguration{{
						Name:              "ext",
						ImageVolumeSource: corev1.ImageVolumeSource{Reference: reference},
					}},
				}}})
			}},
			"componentImages[].image": {
				check: func(reference string) error {
					return validateCnpgImageCatalog(&cnpgv1.ImageCatalogSpec{ComponentImages: []cnpgv1.CatalogComponentImage{{Key: "pgbouncer", Image: reference}}})
				},
				emptyRefused: "the CRD requires the image of a component entry: it is what a Cluster resolves by the key",
			},
		},
		notHeld: map[string]string{
			"images":          "the list of the catalog's entries, not an image; the image each entry names is held under images[]",
			"componentImages": "the list of the catalog's component entries, not an image; the image each entry names is held under componentImages[]",
		},
	},
	{
		// The cnpg-cluster kind. Instances is set because the kind's policy step
		// refuses a Cluster without one before it reads an image.
		name: "cnpg-cluster spec",
		typ:  reflect.TypeFor[cnpgv1.ClusterSpec](),
		// Each check names the Cluster's own image, by imageName or a catalog
		// (the CRD admits one of the two), so that it holds its one field: a
		// Cluster naming neither is refused under a list by a rule of its own
		// (TestCnpgClusterConfig_ApplyPolicy_AllowedRegistries).
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"imageName": func(reference string, p oam.EnvironmentPolicy) error {
				spec := cnpgv1.ClusterSpec{Instances: 1, ImageName: reference}
				if reference == "" {
					spec.ImageCatalogRef = testCnpgImageCatalogRef()
				}
				return (&CnpgClusterConfig{Name: "db", Spec: spec}).ApplyPolicy(p)
			},
			"postgresql.extensions[].image": func(reference string, p oam.EnvironmentPolicy) error {
				spec := cnpgv1.ClusterSpec{Instances: 1, ImageCatalogRef: testCnpgImageCatalogRef()}
				spec.PostgresConfiguration.Extensions = []cnpgv1.ExtensionConfiguration{{
					Name:              "ext",
					ImageVolumeSource: corev1.ImageVolumeSource{Reference: reference},
				}}
				return (&CnpgClusterConfig{Name: "db", Spec: spec}).ApplyPolicy(p)
			},
		},
		tagged: map[string]imageTagCheck{
			"imageName": {check: func(reference string) error {
				return validateCnpgClusterImageRefs(&cnpgv1.ClusterSpec{ImageName: reference})
			}},
			"postgresql.extensions[].image": {check: func(reference string) error {
				spec := cnpgv1.ClusterSpec{}
				spec.PostgresConfiguration.Extensions = []cnpgv1.ExtensionConfiguration{{
					Name:              "ext",
					ImageVolumeSource: corev1.ImageVolumeSource{Reference: reference},
				}}
				return validateCnpgClusterImageRefs(&spec)
			}},
		},
		notHeld: map[string]string{
			"imageCatalogRef":  "names an image catalog object and a major version, not an image; the catalog's images are the catalog's to hold",
			"imagePullPolicy":  "says when the image is pulled, not which image",
			"imagePullSecrets": "names the Secrets holding registry credentials, not an image",
		},
	},
	{
		// The cnpg-pooler kind: its own image, and the pod template through the
		// shared check under template.spec.
		name: "cnpg-pooler spec",
		typ:  reflect.TypeFor[cnpgv1.PoolerSpec](),
		// Each check names the PgBouncer image, as the Cluster's checks name the
		// Cluster's: a Pooler naming none is refused under a list by a rule of
		// its own (TestCnpgPoolerConfig_ApplyPolicy).
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"pgbouncer.image": func(reference string, p oam.EnvironmentPolicy) error {
				pgb := &cnpgv1.PgBouncerSpec{Image: reference}
				if reference == "" {
					pgb.ImageCatalogRef = testPgBouncerImageCatalogRef()
				}
				return (&CnpgPoolerConfig{Name: "pool", Spec: cnpgv1.PoolerSpec{PgBouncer: pgb}}).ApplyPolicy(p)
			},
			"template.spec.containers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return poolerTemplatePolicy(corev1.PodSpec{Containers: []corev1.Container{{Name: "pgbouncer", Image: reference}}}, p)
			},
			"template.spec.initContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return poolerTemplatePolicy(corev1.PodSpec{InitContainers: []corev1.Container{{Name: "init", Image: reference}}}, p)
			},
			"template.spec.volumes[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return poolerTemplatePolicy(corev1.PodSpec{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}}, p)
			},
		},
		tagged: map[string]imageTagCheck{
			"pgbouncer.image": {check: func(reference string) error {
				return poolerTagRule(cnpgv1.PoolerSpec{PgBouncer: &cnpgv1.PgBouncerSpec{Image: reference}})
			}},
			"template.spec.containers[].image": {check: func(reference string) error {
				return poolerTemplateTagRule(corev1.PodSpec{Containers: []corev1.Container{{Name: "pgbouncer", Image: reference}}})
			}},
			"template.spec.initContainers[].image": {check: func(reference string) error {
				return poolerTemplateTagRule(corev1.PodSpec{InitContainers: []corev1.Container{{Name: "init", Image: reference}}})
			}},
			"template.spec.volumes[].image": {check: func(reference string) error {
				return poolerTemplateTagRule(corev1.PodSpec{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}})
			}},
		},
		notHeld: map[string]string{
			"pgbouncer.imageCatalogRef":                           "names an image catalog object and a key in it, not an image; the catalog's images are the catalog's to hold",
			"template.spec.ephemeralContainers[].image":           "the kind refuses a template that lists ephemeral containers, at parse and at generation",
			"template.spec.containers[].imagePullPolicy":          "says when the image is pulled, not which image",
			"template.spec.initContainers[].imagePullPolicy":      "says when the image is pulled, not which image",
			"template.spec.ephemeralContainers[].imagePullPolicy": "says when the image is pulled, not which image",
			"template.spec.imagePullSecrets":                      "names the Secrets holding registry credentials, not an image",
			"template.spec.volumes[].rbd.image":                   "the name of a Ceph RBD block image in a pool, not an OCI image reference",
		},
	},
	{
		// The mariadb kind: the instance image, the images of the containers it
		// lists, and the images of the sections that run a container of their own
		// (metrics, replication, galera). A section's image is left to the operator
		// when the section is enabled and names none, so each check enables its
		// section and names the image of its sibling from the allowed registry.
		name: "mariadb spec",
		typ:  reflect.TypeFor[mdbv1.MariaDBSpec](),
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(&mdbv1.MariaDBSpec{Image: reference}, p)
			},
			"initContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(&mdbv1.MariaDBSpec{Image: mdbListedImage, InitContainers: []mdbv1.Container{{Name: "init", Image: reference}}}, p)
			},
			"sidecarContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(&mdbv1.MariaDBSpec{Image: mdbListedImage, SidecarContainers: []mdbv1.Container{{Name: "side", Image: reference}}}, p)
			},
			"metrics.exporter.image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(&mdbv1.MariaDBSpec{Image: mdbListedImage, Metrics: &mdbv1.MariadbMetrics{Enabled: true, Exporter: mdbv1.Exporter{Image: reference}}}, p)
			},
			"replication.agent.image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(mdbReplicated(mdbv1.Agent{Image: reference}, mdbv1.InitContainer{Image: mdbListedImage}), p)
			},
			"replication.initContainer.image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(mdbReplicated(mdbv1.Agent{Image: mdbListedImage}, mdbv1.InitContainer{Image: reference}), p)
			},
			"galera.agent.image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(mdbGalera(mdbv1.Agent{Image: reference}, mdbv1.InitContainer{Image: mdbListedImage}), p)
			},
			"galera.initContainer.image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforceMariadb(mdbGalera(mdbv1.Agent{Image: mdbListedImage}, mdbv1.InitContainer{Image: reference}), p)
			},
		},
		tagged: map[string]imageTagCheck{
			"image": {check: func(reference string) error {
				return validateMariadbImages(&mdbv1.MariaDBSpec{Image: reference}, oam.ImageLevelTagged)
			}, emptyNotAllowed: "unset, the operator chooses the image the pods run"},
			"initContainers[].image": {check: func(reference string) error {
				return validateMariadbImages(&mdbv1.MariaDBSpec{InitContainers: []mdbv1.Container{{Name: "init", Image: reference}}}, oam.ImageLevelTagged)
			}, emptyRefused: "a listed init container runs the image it names, and the operator chooses none for it"},
			"sidecarContainers[].image": {check: func(reference string) error {
				return validateMariadbImages(&mdbv1.MariaDBSpec{SidecarContainers: []mdbv1.Container{{Name: "side", Image: reference}}}, oam.ImageLevelTagged)
			}, emptyRefused: "a listed sidecar container runs the image it names, and the operator chooses none for it"},
			"metrics.exporter.image": {check: func(reference string) error {
				return validateMariadbImages(&mdbv1.MariaDBSpec{Metrics: &mdbv1.MariadbMetrics{Enabled: true, Exporter: mdbv1.Exporter{Image: reference}}}, oam.ImageLevelTagged)
			}, emptyNotAllowed: "unset, the operator chooses the exporter image"},
			"replication.agent.image": {check: func(reference string) error {
				return validateMariadbImages(mdbReplicated(mdbv1.Agent{Image: reference}, mdbv1.InitContainer{}), oam.ImageLevelTagged)
			}, emptyNotAllowed: "unset, the operator chooses the agent image"},
			"replication.initContainer.image": {check: func(reference string) error {
				return validateMariadbImages(mdbReplicated(mdbv1.Agent{}, mdbv1.InitContainer{Image: reference}), oam.ImageLevelTagged)
			}, emptyNotAllowed: "unset, the operator chooses the init container image"},
			"galera.agent.image": {check: func(reference string) error {
				return validateMariadbImages(mdbGalera(mdbv1.Agent{Image: reference}, mdbv1.InitContainer{}), oam.ImageLevelTagged)
			}, emptyNotAllowed: "unset, the operator chooses the agent image"},
			"galera.initContainer.image": {check: func(reference string) error {
				return validateMariadbImages(mdbGalera(mdbv1.Agent{}, mdbv1.InitContainer{Image: reference}), oam.ImageLevelTagged)
			}, emptyNotAllowed: "unset, the operator chooses the init container image"},
		},
		notHeld: map[string]string{
			"imagePullPolicy":                           "says when the image is pulled, not which image",
			"imagePullSecrets":                          "names the Secrets holding registry credentials, not an image",
			"initContainers[].imagePullPolicy":          "says when the image is pulled, not which image",
			"sidecarContainers[].imagePullPolicy":       "says when the image is pulled, not which image",
			"metrics.exporter.imagePullPolicy":          "says when the image is pulled, not which image",
			"metrics.exporter.imagePullSecrets":         "names the Secrets holding registry credentials, not an image",
			"replication.agent.imagePullPolicy":         "says when the image is pulled, not which image",
			"replication.initContainer.imagePullPolicy": "says when the image is pulled, not which image",
			"galera.agent.imagePullPolicy":              "says when the image is pulled, not which image",
			"galera.initContainer.imagePullPolicy":      "says when the image is pulled, not which image",
		},
	},
	{
		// The one check behind every raw pod spec: the pod kind, the pod template
		// of the replicaset, replicationcontroller and podtemplate kinds and of
		// cnpg-pooler, and the pod spec of an object template delivery,
		// passthrough or a manifests source carries.
		name: "pod spec",
		typ:  reflect.TypeFor[corev1.PodSpec](),
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"containers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforcePodTemplatePolicy("", &corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: reference}}}, p)
			},
			"initContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforcePodTemplatePolicy("", &corev1.PodSpec{InitContainers: []corev1.Container{{Name: "init", Image: reference}}}, p)
			},
			"volumes[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return enforcePodTemplatePolicy("", &corev1.PodSpec{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}}, p)
			},
		},
		tagged: map[string]imageTagCheck{
			"containers[].image": {
				check: func(reference string) error {
					return podSpecTagRule(corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: reference}}})
				},
				emptyRefused: "a container the pod kinds build must name its image: nothing fills one in",
			},
			"initContainers[].image": {
				check: func(reference string) error {
					return podSpecTagRule(corev1.PodSpec{InitContainers: []corev1.Container{{Name: "init", Image: reference}}})
				},
				emptyRefused: "a container the pod kinds build must name its image: nothing fills one in",
			},
			"volumes[].image": {check: func(reference string) error {
				return podSpecTagRule(corev1.PodSpec{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}})
			}},
		},
		notHeld: map[string]string{
			"ephemeralContainers[].image":           "every caller of the shared check refuses a pod spec that lists ephemeral containers (podSpecRejectedKeys)",
			"containers[].imagePullPolicy":          "says when the image is pulled, not which image",
			"initContainers[].imagePullPolicy":      "says when the image is pulled, not which image",
			"ephemeralContainers[].imagePullPolicy": "says when the image is pulled, not which image",
			"imagePullSecrets":                      "names the Secrets holding registry credentials, not an image",
			"volumes[].rbd.image":                   "the name of a Ceph RBD block image in a pool, not an OCI image reference",
		},
	},
	{
		// The prometheus kind: as the alertmanager kind, with the Thanos
		// sidecar's image held as its own. The operator generates the
		// thanos-sidecar container only where thanos is set.
		name: "prometheus spec",
		typ:  reflect.TypeFor[monitoringv1.PrometheusSpec](),
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"image": func(reference string, p oam.EnvironmentPolicy) error {
				return prometheusKind.enforce(pmPatched(monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Image: &reference}}), p)
			},
			"thanos.image": func(reference string, p oam.EnvironmentPolicy) error {
				return prometheusKind.enforce(pmPatched(monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Image: pmListedImage()}, Thanos: &monitoringv1.ThanosSpec{Image: &reference}}), p)
			},
			"containers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return prometheusKind.enforce(pmPatched(monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Image: pmListedImage(), Containers: []corev1.Container{{Name: "sidecar", Image: reference}}}}), p)
			},
			"initContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return prometheusKind.enforce(pmPatched(monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Image: pmListedImage(), InitContainers: []corev1.Container{{Name: "init", Image: reference}}}}), p)
			},
			"volumes[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return prometheusKind.enforce(pmPatched(monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Image: pmListedImage(), Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}}}), p)
			},
		},
		tagged: map[string]imageTagCheck{
			"image": {check: func(reference string) error {
				return prometheusKind.validate(&monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Image: &reference}})
			}, emptyNotAllowed: "unset, the operator chooses the image the pods run"},
			"thanos.image": {check: func(reference string) error {
				return prometheusKind.validate(&monitoringv1.PrometheusSpec{Thanos: &monitoringv1.ThanosSpec{Image: &reference}})
			}, emptyNotAllowed: "unset, the operator chooses the image the thanos-sidecar container runs"},
			"containers[].image": {check: func(reference string) error {
				return prometheusKind.validate(&monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Containers: []corev1.Container{{Name: "sidecar", Image: reference}}}})
			}, emptyRefused: "a listed container the operator generates none of is added as written, and no pod runs one without an image"},
			"initContainers[].image": {check: func(reference string) error {
				return prometheusKind.validate(&monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{InitContainers: []corev1.Container{{Name: "init", Image: reference}}}})
			}, emptyRefused: "a listed init container the operator generates none of is added as written, and no pod runs one without an image"},
			"volumes[].image": {check: func(reference string) error {
				return prometheusKind.validate(&monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}}})
			}},
		},
		notHeld: map[string]string{
			"baseImage":                        "refused when not empty, with or without a policy (validatePrometheus): the operator composes the image it yields outside what the object states",
			"thanos.baseImage":                 "refused whenever set, the empty string included, with or without a policy (validatePrometheus): the operator composes the image it yields outside what the object states",
			"imagePullPolicy":                  "says when the image is pulled, not which image",
			"containers[].imagePullPolicy":     "says when the image is pulled, not which image",
			"initContainers[].imagePullPolicy": "says when the image is pulled, not which image",
			"imagePullSecrets":                 "names the Secrets holding registry credentials, not an image",
			"volumes[].rbd.image":              "the name of a Ceph RBD block image in a pool, not an OCI image reference",
		},
	},
	{
		// The thanosruler kind: as the alertmanager kind, with an image that is
		// a plain string, unset when empty, one config-reloader and no init
		// container of the operator's own.
		name: "thanosruler spec",
		typ:  reflect.TypeFor[monitoringv1.ThanosRulerSpec](),
		held: map[string]func(string, oam.EnvironmentPolicy) error{
			"image": func(reference string, p oam.EnvironmentPolicy) error {
				return thanosRulerKind.enforce(trPatched(monitoringv1.ThanosRulerSpec{Image: reference}), p)
			},
			"containers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return thanosRulerKind.enforce(trPatched(monitoringv1.ThanosRulerSpec{Image: trListedImage, Containers: []corev1.Container{{Name: "sidecar", Image: reference}}}), p)
			},
			"initContainers[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return thanosRulerKind.enforce(trPatched(monitoringv1.ThanosRulerSpec{Image: trListedImage, InitContainers: []corev1.Container{{Name: "init", Image: reference}}}), p)
			},
			"volumes[].image": func(reference string, p oam.EnvironmentPolicy) error {
				return thanosRulerKind.enforce(trPatched(monitoringv1.ThanosRulerSpec{Image: trListedImage, Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}}), p)
			},
		},
		tagged: map[string]imageTagCheck{
			"image": {check: func(reference string) error {
				return thanosRulerKind.validate(&monitoringv1.ThanosRulerSpec{Image: reference})
			}, emptyNotAllowed: "unset, the operator chooses the image the pods run"},
			"containers[].image": {check: func(reference string) error {
				return thanosRulerKind.validate(&monitoringv1.ThanosRulerSpec{Containers: []corev1.Container{{Name: "sidecar", Image: reference}}})
			}, emptyRefused: "a listed container the operator generates none of is added as written, and no pod runs one without an image"},
			"initContainers[].image": {check: func(reference string) error {
				return thanosRulerKind.validate(&monitoringv1.ThanosRulerSpec{InitContainers: []corev1.Container{{Name: "init", Image: reference}}})
			}, emptyRefused: "the operator generates no init container, so a listed one is added as written, and no pod runs one without an image"},
			"volumes[].image": {check: func(reference string) error {
				return thanosRulerKind.validate(&monitoringv1.ThanosRulerSpec{Volumes: []corev1.Volume{{
					Name:         "ext",
					VolumeSource: corev1.VolumeSource{Image: &corev1.ImageVolumeSource{Reference: reference}},
				}}})
			}},
		},
		notHeld: map[string]string{
			"imagePullPolicy":                  "says when the image is pulled, not which image",
			"containers[].imagePullPolicy":     "says when the image is pulled, not which image",
			"initContainers[].imagePullPolicy": "says when the image is pulled, not which image",
			"imagePullSecrets":                 "names the Secrets holding registry credentials, not an image",
			"volumes[].rbd.image":              "the name of a Ceph RBD block image in a pool, not an OCI image reference",
		},
	},
}

// poolerTemplatePolicy is the cnpg-pooler kind's policy step on a Pooler whose
// pod template has the given spec and whose PgBouncer image comes from a
// catalog.
func poolerTemplatePolicy(ps corev1.PodSpec, p oam.EnvironmentPolicy) error {
	return (&CnpgPoolerConfig{Name: "pool", Spec: cnpgv1.PoolerSpec{
		PgBouncer: &cnpgv1.PgBouncerSpec{ImageCatalogRef: testPgBouncerImageCatalogRef()},
		Template:  &cnpgv1.PodTemplateSpec{Spec: ps},
	}}).ApplyPolicy(p)
}

// testCnpgImageCatalogRef is a Cluster imageCatalogRef the CRD admits.
func testCnpgImageCatalogRef() *cnpgv1.ImageCatalogRef {
	group := "postgresql.cnpg.io"
	return &cnpgv1.ImageCatalogRef{
		TypedLocalObjectReference: corev1.TypedLocalObjectReference{APIGroup: &group, Kind: "ClusterImageCatalog", Name: "postgresql"},
		Major:                     16,
	}
}

// testPgBouncerImageCatalogRef is a Pooler pgbouncer.imageCatalogRef the CRD
// admits.
func testPgBouncerImageCatalogRef() *cnpgv1.ImageCatalogComponentRef {
	group := "postgresql.cnpg.io"
	return &cnpgv1.ImageCatalogComponentRef{
		TypedLocalObjectReference: corev1.TypedLocalObjectReference{APIGroup: &group, Kind: "ClusterImageCatalog", Name: "pgbouncer"},
		Key:                       "pgbouncer",
	}
}

// isImageField says whether f could name an image: its json name holds
// "image", or it is an image volume source under any name, behind any pointer,
// slice, array or map. That is the whole of what is recognised: a field that
// names an image under another name and another type is not.
func isImageField(f kindField) bool {
	name, _, _ := strings.Cut(f.field.Tag.Get("json"), ",")
	if name == "" {
		name = f.field.Name
	}
	typ := f.field.Type
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array || typ.Kind() == reflect.Map {
		typ = typ.Elem()
	}
	return strings.Contains(strings.ToLower(name), "image") || typ == reflect.TypeFor[corev1.ImageVolumeSource]()
}

// TestImageFields_WhatIsRecognised pins isImageField: a field is a candidate by
// its json name or by the image volume source type, whatever wraps the type,
// and by nothing else.
func TestImageFields_WhatIsRecognised(t *testing.T) {
	type sample struct {
		ByName      string                              `json:"sidecarImage"`
		Leading     string                              `json:"imageName"`
		Inside      string                              `json:"sidecarImageReference"`
		PlainImage  string                              // untagged: the Go name is the json name
		Image       int                                 `json:"renamed"`
		Direct      corev1.ImageVolumeSource            `json:"a"`
		Pointer     *corev1.ImageVolumeSource           `json:"b"`
		Slice       []corev1.ImageVolumeSource          `json:"c"`
		Array       [1]corev1.ImageVolumeSource         `json:"d"`
		Map         map[string]corev1.ImageVolumeSource `json:"e"`
		Nested      []*[2]corev1.ImageVolumeSource      `json:"f"`
		OtherSource corev1.SecretVolumeSource           `json:"g"`
		Reference   string                              `json:"artifactReference"`
	}
	want := map[string]bool{
		"ByName": true, "Leading": true, "Inside": true, "PlainImage": true, "Image": false,
		"Direct": true, "Pointer": true, "Slice": true, "Array": true, "Map": true, "Nested": true,
		"OtherSource": false, "Reference": false,
	}
	typ := reflect.TypeFor[sample]()
	if typ.NumField() != len(want) {
		t.Fatalf("the sample has %d fields and %d are expected", typ.NumField(), len(want))
	}
	for i := range typ.NumField() {
		field := typ.Field(i)
		if got := isImageField(kindField{field: field}); got != want[field.Name] {
			t.Errorf("%s: recognised = %v, want %v", field.Name, got, want[field.Name])
		}
	}
}

// TestImageFields_HeldOrListed derives, from each type, every field that could
// name an image (isImageField), and fails on one that is neither held to the
// allowed registries nor listed with the reason it is not. A dependency bump
// that adds a field named for an image, or of the image volume source type,
// fails here, naming it, until the field is held or listed. A
// held field is proven held: the check refuses a reference outside the list
// with the registry class, and passes one inside it.
func TestImageFields_HeldOrListed(t *testing.T) {
	const listed, other = "registry.example/team/thing:1.0.0", "other.example/team/thing:1.0.0"
	const digest = "sha256:abc123def456abc123def456abc123def456abc123def456abc123def456abc1"
	policy := &imageFieldPolicy{allowed: []string{"registry.example"}}
	for _, typ := range imageFieldTypes {
		t.Run(typ.name, func(t *testing.T) {
			var candidates []string
			for path, f := range ciliumBGPTypeFields(typ.typ) {
				if isImageField(f) {
					candidates = append(candidates, path)
				}
			}
			slices.Sort(candidates)
			if len(candidates) == 0 {
				t.Fatal("the type has no field that could name an image; the walk is broken")
			}
			for _, path := range candidates {
				check, held := typ.held[path]
				reason, isListed := typ.notHeld[path]
				switch {
				case held && isListed:
					t.Errorf("%s is both held and listed as not held", path)
				case held:
					err := check(other, policy)
					var refusal *oam.PolicyRefusal
					if !errors.As(err, &refusal) || refusal.Class != oam.RefusalRegistry || !strings.Contains(err.Error(), other) {
						t.Errorf("%s: a reference outside the allowed registries gave %v, want a refusal of class %q naming it", path, err, oam.RefusalRegistry)
					}
					if err := check(listed, policy); err != nil {
						t.Errorf("%s: a reference inside the allowed registries is refused: %v", path, err)
					}
				case isListed:
					if reason == "" {
						t.Errorf("%s is listed as not held without a reason", path)
					}
				default:
					t.Errorf("%s could name an image and is neither held to the allowed registries nor listed with the reason it is not", path)
				}
			}
			for path := range typ.held {
				if !slices.Contains(candidates, path) {
					t.Errorf("%s is held and is not a field of the type that could name an image", path)
				}
			}
			for path := range typ.notHeld {
				if !slices.Contains(candidates, path) {
					t.Errorf("%s is listed as not held and is not a field of the type that could name an image", path)
				}
			}
			// The tag rule is derived over the same list: every field held to the
			// allowed registries is held to it too, with or without a policy.
			for path := range typ.tagged {
				if _, held := typ.held[path]; !held {
					t.Errorf("%s has a tag rule check and is not held to the allowed registries", path)
				}
			}
			for path, registry := range typ.held {
				tag, ok := typ.tagged[path]
				if !ok {
					t.Errorf("%s is held to the allowed registries and has no tag rule check", path)
					continue
				}
				for _, reference := range []string{
					"registry.example/team/thing",
					"registry.example/team/thing:latest",
					"registry.example/team/thing:latest@" + digest,
				} {
					err := tag.check(reference)
					var refusal *oam.PolicyRefusal
					if err == nil || errors.As(err, &refusal) || !strings.Contains(err.Error(), `image "`+reference+`" rejected`) {
						t.Errorf("%s: the reference %q gave %v, want the tag rule's refusal naming it, which is no policy refusal", path, reference, err)
					}
				}
				for _, reference := range []string{
					listed,
					"registry.example/team/thing@" + digest,
					"registry.example/team/thing:1.0.0@" + digest,
				} {
					if err := tag.check(reference); err != nil {
						t.Errorf("%s: the reference %q is refused: %v", path, reference, err)
					}
				}
				// An empty reference names no image where the document may leave
				// the field out. The tag rule skips it there, and so does the
				// registry rule, except on a field listed with emptyNotAllowed.
				err := tag.check("")
				switch {
				case tag.emptyRefused != "" && err == nil:
					t.Errorf("%s: an empty reference passes, and the field is listed as one that must name an image (%s)", path, tag.emptyRefused)
				case tag.emptyRefused == "" && err != nil:
					t.Errorf("%s: an empty reference is refused, and the field is not listed as one that must name an image: %v", path, err)
				case tag.emptyRefused == "" && tag.emptyNotAllowed != "":
					err := registry("", policy)
					var refusal *oam.PolicyRefusal
					if !errors.As(err, &refusal) || refusal.Class != oam.RefusalRegistry {
						t.Errorf("%s: an empty reference gave %v under allowed registries, want a refusal of class %q (%s)", path, err, oam.RefusalRegistry, tag.emptyNotAllowed)
					}
					if err := registry("", &imageFieldPolicy{}); err != nil {
						t.Errorf("%s: an empty reference is refused without allowed registries: %v", path, err)
					}
				case tag.emptyRefused == "":
					if err := registry("", policy); err != nil {
						t.Errorf("%s: the tag rule skips an empty reference and the registry rule refuses it: %v", path, err)
					}
				}
			}
		})
	}
}

// TestImageFields_WorkloadKindsTakeImageVolumeNested: the components with a
// volume schema of their own (webservice, worker, statefulset)
// take their volumes through one parser. It reads an image volume only in its
// nested form (go-kure/launcher#1177), where the reference is held to
// ValidateImageRef as the pod kind holds it (validateImageVolumeRefsAt); the policy
// gates run in ApplyPolicy (enforceVolumeSourcePolicy). The raw deployment and
// daemonset decode the upstream volume instead, and their template is held to
// the pod kind's rules (validateControllerPodTemplateAt).
func TestImageFields_WorkloadKindsTakeImageVolumeNested(t *testing.T) {
	volume := func(source map[string]any) map[string]any {
		return map[string]any{"volumes": []any{map[string]any{"name": "ext", "type": "image", "mountPath": "/ext", "image": source}}}
	}
	res, err := parseVolumes(volume(map[string]any{"reference": "registry.example/team/ext:1.0.0"}))
	if err != nil || len(res.Volumes) != 1 || res.Volumes[0].Image == nil || res.Volumes[0].Image.Reference != "registry.example/team/ext:1.0.0" {
		t.Errorf("nested image volume: volumes = %+v, err = %v", res.Volumes, err)
	}
	if _, err := parseVolumes(volume(map[string]any{"reference": "NOT A REF!"})); err == nil || !strings.Contains(err.Error(), `volume "ext": image: image.reference`) {
		t.Errorf("invalid reference: err = %v, want a refusal naming image.reference", err)
	}
	_, err = parseVolumes(map[string]any{"volumes": []any{map[string]any{
		"name": "ext", "type": "image", "mountPath": "/ext", "reference": "registry.example/team/ext:1.0.0",
	}}})
	if err == nil || !strings.Contains(err.Error(), `volume "ext": image`) {
		t.Errorf("flat spelling: err = %v, want a refusal", err)
	}
}
