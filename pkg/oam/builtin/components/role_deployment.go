package components

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// RoleDeploymentHandler handles the member `webservice` and `worker` lower
// into, the type "role-deployment" (go-kure/launcher#1629). It is the reshaped
// projection of appsv1.Deployment those two roles build on, and no author
// writes it, so the kind-named `deployment` is free to take the upstream spec.
// Until that lands, the kind-named DeploymentHandler (deployment.go) wraps this
// handler and answers for "deployment" with the same reshaped form.
//
// The rest of this comment is what the handler was written as: the kind-named
// projection of appsv1.Deployment, alongside the role-named webservice
// (Deployment + Service) and worker (Deployment, no Service). The rest of DeploymentSpec — strategy, minReadySeconds,
// revisionHistoryLimit, paused and progressDeadlineSeconds — arrived with this
// kind (go-kure/launcher#343) but is not what distinguishes it: all three
// kinds compose the same schemaDeploymentSpec fragment since
// go-kure/launcher#341, because those are properties of the API kind rather
// than of the role a component plays. What this kind deliberately leaves out
// is launcher's own opinions: there is no `port` (and so no Service), no
// default topology-spread constraint and no four-key `affinity` shorthand,
// none of which are DeploymentSpec fields. A workload wanting launcher to
// create its Service uses webservice. The main container's `ports` list is
// published (go-kure/launcher#280): container ports are a PodSpec field, and
// declaring them emits no Service.
//
// The routing traits (expose, ingress, httproute) are accepted on this kind but
// are not self-sufficient here, because no Service is emitted. `expose` lowers
// into `ingress` or `httproute`, and both resolve an implicit backend through
// the component's own service port — which this kind does not have, so an
// implicitly-backed route is rejected at build time with a "has no service
// port" error. On a deployment component they must name the target Service
// explicitly, with the trait's `serviceName` and `servicePort`, and that
// Service has to exist independently: authored as a `manifests` component, or
// belonging to some other component in the package. Nothing in this kind
// creates it.
type RoleDeploymentHandler struct{}

// CanHandle returns true for the role member type, never for the kind-named
// deployment.
func (h *RoleDeploymentHandler) CanHandle(componentType string) bool {
	return componentType == roleDeploymentMember
}

// PropertySchema declares the deployment component's user-facing properties:
// the shared container and pod-level surface, plus every DeploymentSpec-level
// field that is not builder-managed.
func (h *RoleDeploymentHandler) PropertySchema() map[string]oam.PropertySchema {
	m := map[string]oam.PropertySchema{
		"image":           {Type: oam.PropertyTypeString, Required: true, Description: "Container image reference for the main container."},
		"replicas":        {Type: oam.PropertyTypeInteger, Default: 1, Description: "Number of Deployment pod replicas."},
		"env":             schemaEnv(false),
		"envFrom":         schemaEnvFrom(false),
		"resources":       schemaResources(false),
		"command":         schemaStringArray(),
		"args":            schemaStringArray(),
		"ports":           schemaMainContainerPorts(),
		"probes":          schemaProbes(false),
		"lifecycle":       schemaLifecycle(false),
		"securityContext": schemaSecurityContext(false),
		"workingDir":      schemaWorkingDir(false),
		"volumes":         schemaVolumes(),
		"initContainers":  schemaInitContainers(),
		"sidecars":        schemaSidecars(),
		// The three raw pod-level scheduling shapes (go-kure/launcher#412).
		// They MUST stay above the maps.Copy calls below and they must not move
		// into schemaPodSpec: maps.Copy overwrites the destination's keys, and
		// worker (worker.go) and webservice (webservice.go) each set the
		// four-key `affinity` shorthand in their own literal map and then copy
		// schemaPodSpec over it — so a raw `affinity` in the shared fragment
		// would silently replace the shorthand on both, with no fixture moving
		// to show it.
		// TestSchedulingKeysAbsentFromSharedFragments and
		// TestSchedulingKeysSurviveFragmentCopies pin this ordering.
		"affinity":                  schemaRawAffinity(),
		"tolerations":               schemaTolerations(),
		"topologySpreadConstraints": schemaTopologySpreadConstraints(),
		// The pod template's labels and annotations (go-kure/launcher#1178).
		// Declared here and on the four other controller kinds, not in a
		// shared fragment. webservice and worker declare it themselves, with
		// this same entry, and forward it to their role-deployment member
		// (go-kure/launcher#1216).
		podMetadataProperty: schemaPodMetadata("Deployment"),
	}
	maps.Copy(m, schemaContainerFields())
	maps.Copy(m, schemaPodSpec(false))
	maps.Copy(m, schemaDeploymentSpec())
	return oam.DeclareBounds(m, workloadBounds(true, true))
}

// Endpoints implements oam.EndpointProvider: one endpoint per port the main
// container declares (containerPortEndpoints). Endpoints are collected apart
// from the build, so the handler's own parse runs here too: a component it
// refuses has no endpoint, in the parse's words, whether or not it declares
// ports.
//
// Endpoints checks image syntax only (oam.ImageLevelAny): it reads ports and
// never emits the image, and the policy's level is enforced where the image is
// emitted (go-kure/launcher#1644).
func (h *RoleDeploymentHandler) Endpoints(component *oam.Component) ([]netpol.Endpoint, error) {
	query := component.WithImageLevel(oam.ImageLevelAny)
	cfg, err := h.ToApplicationConfig(&query, "")
	if err != nil {
		return nil, err
	}
	return containerPortEndpoints(component.Name, cfg.(*RoleDeploymentConfig).Ports), nil
}

// ToApplicationConfig converts an OAM deployment component to a RoleDeploymentConfig.
// Every image reference the component authors (the main image, the init
// containers', the sidecars' and an image volume's) is held to the component's
// image level (oam.Component.ImageLevel, go-kure/launcher#1644).
func (h *RoleDeploymentHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	level := component.ImageLevel()
	config := &RoleDeploymentConfig{
		Name:       component.Name,
		ObjectName: componentObjectName(component),
		Metadata:   component.ObjectMetadata(),
		Namespace:  namespace,
	}

	// Null as omission, applied to this kind's whole top-level surface rather
	// than to the one field a review named: pkg/oam's property validator reads
	// an explicit null under an optional property as absent
	// (property_validate.go), while the typed helpers, when this was written,
	// answered "present?" with a bare map lookup, so the nil reached its type
	// check and came back as a type error. The helpers have since moved onto
	// authoredValue (go-kure/launcher#394); withoutExplicitNulls records why
	// this strip is kept anyway.
	//
	// parseDeploymentSpec is deliberately given the AUTHORED map below, not
	// this copy: it refuses the keys that must not appear at all (`selector`,
	// `template`) before applying the same stripping itself, and that order is
	// what makes `selector: null` earn its explanatory refusal instead of
	// silently vanishing.
	props := withoutExplicitNulls(component.Properties)

	image, ok := props["image"].(string)
	if !ok {
		return nil, errors.New("required property 'image' missing or not a string")
	}
	if err := ValidateImageRefAt(image, level); err != nil {
		return nil, err
	}
	config.Image = image

	replicas, replicasAuthored, err := parseReplicas(props, 1)
	if err != nil {
		return nil, err
	}
	config.Replicas = replicas
	config.explicitReplicas = replicasAuthored
	if !replicasAuthored {
		config.parseFills = append(config.parseFills, "replicas")
	}
	config.scaled = slices.ContainsFunc(component.Traits, func(t oam.Trait) bool { return t.Type == "scaler" })

	env, err := parseEnv(props)
	if err != nil {
		return nil, err
	}
	config.Env = env
	envFrom, err := parseEnvFrom(props)
	if err != nil {
		return nil, err
	}
	config.EnvFrom = envFrom
	if resources, present, err := parseObjectField(props, "resources", "resources"); err != nil {
		return nil, err
	} else if present {
		r, err := parseResources(resources)
		if err != nil {
			return nil, errors.Wrap(err, "invalid resources configuration")
		}
		config.Resources = r
	}
	command, err := parseCommand(props)
	if err != nil {
		return nil, err
	}
	config.Command = command
	args, err := parseArgs(props)
	if err != nil {
		return nil, err
	}
	config.Args = args
	ports, portFills, err := parseContainerPorts(props)
	if err != nil {
		return nil, err
	}
	config.Ports = ports
	config.parseFills = append(config.parseFills, portFills...)
	// A named probe/lifecycle port resolves only against a name the main
	// container itself declares. With no `ports`, namedPortsAllowed=false keeps
	// the outright refusal every portless kind gives. With `ports`, any
	// syntactically valid name is admitted here and then checked against the
	// declared names, as parseSidecars does for a sidecar's own list.
	namedPorts := len(ports) > 0
	probes, err := parseProbes(props, namedPorts, "")
	if err != nil {
		return nil, errors.Wrap(err, "invalid probe configuration")
	}
	config.Probes = probes
	lifecycle, err := parseLifecycle(props, namedPorts, "")
	if err != nil {
		return nil, errors.Wrap(err, "invalid lifecycle configuration")
	}
	config.Lifecycle = lifecycle
	if namedPorts {
		if err := checkNamedPortsDeclared(probes, lifecycle, ports, "the main container"); err != nil {
			return nil, err
		}
	}
	securityContext, err := parseSecurityContext(props)
	if err != nil {
		return nil, errors.Wrap(err, "invalid securityContext configuration")
	}
	config.SecurityContext = securityContext
	if workingDir, present, err := parseStringField(props, "workingDir", "workingDir"); err != nil {
		return nil, err
	} else if present {
		config.WorkingDir = workingDir
	}
	if config.ContainerFields, err = parseMainContainerFields(props); err != nil {
		return nil, err
	}

	parsed, err := parsePodVolumesAt(props, level)
	if err != nil {
		return nil, err
	}
	config.Volumes = parsed.Volumes
	config.VolumeMounts = parsed.Mounts
	if err := checkMainContainerMountPropagation(parsed.Mounts, securityContext); err != nil {
		return nil, err
	}
	config.VolumeDevices = parsed.Devices
	config.PVCs = parsed.PVCs

	initContainers, err := parseInitContainersAt(props, level)
	if err != nil {
		return nil, err
	}
	config.InitContainers = initContainers

	sidecars, err := parseSidecarsAt(props, level)
	if err != nil {
		return nil, err
	}
	config.Sidecars = sidecars
	if err := checkExtraContainerVolumeModes(declaredVolumeModes(parsed), initContainers, sidecars); err != nil {
		return nil, err
	}
	if err := checkPodContainerNames(component.Name, initContainers, sidecars); err != nil {
		return nil, err
	}
	if err := checkPodPortNames(ports, initContainers, sidecars); err != nil {
		return nil, err
	}
	if err := checkFileKeyRefVolumes(parsed.Volumes, env, initContainers, sidecars); err != nil {
		return nil, err
	}

	podSpec, err := parsePodSpec(props)
	if err != nil {
		return nil, err
	}
	config.PodSpec = podSpec

	podMetadata, err := parsePodMetadata(props)
	if err != nil {
		return nil, err
	}
	config.PodMetadata = podMetadata

	// The raw corev1 scheduling shapes, which this kind publishes and the
	// opinionated kinds do not — see scheduling.go's header for why the raw
	// shapes and the four-key shorthand are not alternatives.
	affinity, err := parseRawAffinity(props)
	if err != nil {
		return nil, err
	}
	config.Affinity = affinity
	tolerations, err := parseTolerations(props)
	if err != nil {
		return nil, err
	}
	config.Tolerations = tolerations
	tscs, err := parseTopologySpreadConstraints(props)
	if err != nil {
		return nil, err
	}
	config.TopologySpreadConstraints = tscs

	// The authored map, not the null-stripped copy — see the comment on props.
	depSpec, err := parseDeploymentSpec(component.Properties)
	if err != nil {
		return nil, err
	}
	config.DeploymentSpec = depSpec

	return config, nil
}

// RoleDeploymentConfig implements stack.ApplicationConfig for deployment components.
type RoleDeploymentConfig struct {
	Name string
	// PolicyDefaultLog holds the defaults ApplyPolicy applied (oam.PolicyDefaultReporter).
	oam.PolicyDefaultLog
	// parseFills are the property paths the parser filled because the author wrote
	// no value (BuiltinDefaults reads them).
	parseFills []string
	// ObjectName names the Deployment (oam.Component.ObjectName); its labels,
	// selector and main container keep Name. Empty for the application's name.
	ObjectName string
	// Metadata is the labels and annotations authored for the Deployment
	// (oam.Component.ObjectMetadata). They go on the Deployment's own
	// metadata: its pod template keeps the labels of the kind, with the ones
	// PodMetadata adds.
	Metadata oam.ObjectMetadata
	// PodMetadata is the labels and annotations authored for the pod template
	// (`podMetadata`). They never reach the selector.
	PodMetadata PodMetadata
	Namespace   string
	Image       string
	Replicas    int32
	Env         []corev1.EnvVar
	EnvFrom     []corev1.EnvFromSource
	Resources   ResourceRequirements
	Command     []string
	Args        []string
	// Ports are the main container's declared ports (parseContainerPorts).
	Ports           []corev1.ContainerPort
	Probes          ProbeConfig
	Lifecycle       *corev1.Lifecycle
	SecurityContext *corev1.SecurityContext
	WorkingDir      string
	// ContainerFields are the main container's fields every container of the
	// pod accepts (see parseContainerFields).
	ContainerFields ContainerFields
	Volumes         []corev1.Volume
	VolumeMounts    []corev1.VolumeMount
	VolumeDevices   []corev1.VolumeDevice
	PVCs            []PVCConfig
	InitContainers  []InitContainerConfig
	Sidecars        []SidecarContainerConfig
	// PodSpec holds the shared pod-level properties (see parsePodSpec).
	PodSpec PodSpecConfig
	// Affinity, Tolerations and TopologySpreadConstraints are the raw corev1
	// scheduling shapes this kind publishes (see scheduling.go). They are
	// carried as the API types rather than as a launcher config struct
	// precisely because nothing is inferred from them.
	Affinity                  *corev1.Affinity
	Tolerations               []corev1.Toleration
	TopologySpreadConstraints []corev1.TopologySpreadConstraint
	// DeploymentSpec holds the DeploymentSpec-level properties
	// (see parseDeploymentSpec).
	DeploymentSpec   DeploymentSpecConfig
	explicitReplicas bool
	// scaled is true when the settled component carries a scaler trait. The
	// HorizontalPodAutoscaler then owns the replica count and the scaler builds
	// this Deployment without spec.replicas (go-kure/launcher#1179), so the count
	// held here is not what runs and the non-RWX replica check does not apply
	// to it; the scaler's own maxReplicas check is the guard.
	scaled bool
}

// ServiceAccountName implements oam.ServiceAccountNamer: the authored
// serviceAccountName, or "" when the pods run as no named account.
func (c *RoleDeploymentConfig) ServiceAccountName() (string, bool) {
	return c.PodSpec.ServiceAccountName, true
}

// PodTemplateLabels returns the labels createDeployment puts on the pod template,
// the authored ones (PodMetadata) included. A sibling group reads it (pkg/oam
// podTemplateLabeler) to tell a `service` member selecting this Deployment's
// pods, which the group's component-label policy already covers.
func (c *RoleDeploymentConfig) PodTemplateLabels() map[string]string {
	return c.PodMetadata.labelsWith(deploymentComponentLabels(c.Name))
}

// NonRWXClaim names the first claim that limits this Deployment to one pod
// (the one applyNonRWXConstraint refuses more replicas on), or "" when none
// does. The scaler trait reads it: its HPA scales this Deployment past the
// authored replicas, so the same limit has to hold for maxReplicas.
func (c *RoleDeploymentConfig) NonRWXClaim() string { return firstNonRWXPVC(c.PVCs) }

// ApplyPolicy applies defaults then enforces limits from the policy.
// Defaults are applied first so that enforced checks run on effective post-default values.
func (c *RoleDeploymentConfig) ApplyPolicy(p oam.Policy) error {
	if p == nil {
		return nil
	}

	// Under a scaler the HorizontalPodAutoscaler owns the count and this
	// Deployment is built without spec.replicas (go-kure/launcher#1179), so the
	// policy's default and ceiling have no count to act on. The scaler enforces
	// the same ceiling on its own maxReplicas.
	if !c.scaled {
		c.Replicas = applyReportedReplicas(&c.PolicyDefaultLog, "replicas", c.Replicas, c.explicitReplicas, p.DefaultReplicas())
	}
	if err := applyContainerPolicyDefaults(p, &c.PolicyDefaultLog, &c.Resources, c.InitContainers, c.Sidecars); err != nil {
		return err
	}

	if !c.scaled {
		if err := enforceMaxReplicas(c.Replicas, p.MaxReplicas()); err != nil {
			return err
		}
	}
	if err := enforceMaxResources(c.Resources, p.MaxCPU(), p.MaxMemory()); err != nil {
		return err
	}
	if err := enforceAllowedRegistries(c.Image, p.AllowedRegistries()); err != nil {
		return err
	}
	if err := enforcePrivileged(c.SecurityContext, p.AllowPrivileged()); err != nil {
		return err
	}
	if err := enforceVolumeSourcePolicy("", c.Volumes, p); err != nil {
		return err
	}
	if err := enforceHostNamespaces(c.PodSpec, p); err != nil {
		return err
	}
	if err := enforcePodResources(c.PodSpec, p.MaxCPU(), p.MaxMemory()); err != nil {
		return err
	}
	if err := enforcePodHostProcess(c.PodSpec, p.AllowPrivileged()); err != nil {
		return err
	}
	if err := enforceContainerCapabilities(c.SecurityContext, p.AllowedContainerCapabilities(), p.ForbiddenContainerCapabilities()); err != nil {
		return err
	}
	for i, ic := range c.InitContainers {
		if err := enforceExtraContainer("initContainers", i, ic.Name, ic.Image,
			ic.Resources, ic.SecurityContext, p); err != nil {
			return err
		}
	}
	for i, sc := range c.Sidecars {
		if err := enforceExtraContainer("sidecars", i, sc.Name, sc.Image,
			sc.Resources, sc.SecurityContext, p); err != nil {
			return err
		}
	}
	return c.enforceHeaderCredentials(p)
}

// enforceHeaderCredentials holds the probes and lifecycle hooks of the main
// container, each init container and each sidecar to enforceHeaderCredentials
// (go-kure/launcher#1860), at the paths the author wrote them.
func (c *RoleDeploymentConfig) enforceHeaderCredentials(p oam.Policy) error {
	if err := enforceHeaderCredentials(p, roleHandlers("", c.Probes, c.Lifecycle)...); err != nil {
		return err
	}
	for i, ic := range c.InitContainers {
		if err := enforceHeaderCredentials(p, roleHandlers("", ic.Probes, ic.Lifecycle)...); err != nil {
			return errors.Wrapf(err, "initContainers[%d] %q", i, ic.Name)
		}
	}
	for i, sc := range c.Sidecars {
		if err := enforceHeaderCredentials(p, roleHandlers("", sc.Probes, sc.Lifecycle)...); err != nil {
			return errors.Wrapf(err, "sidecars[%d] %q", i, sc.Name)
		}
	}
	return nil
}

// deploymentComponentLabels returns a FRESH label map on every call.
//
// It exists so that no two consumers share one map. The object's own metadata
// labels, the pod template's labels and any selector built from them are
// distinct maps here on purpose: a downstream merge into one of them — a trait
// adding a label to object metadata, say — must not silently rewrite a
// selector, which is immutable once the object exists and would change which
// pods the Deployment owns. The value is oam.ComponentLabelValue(name), as in
// appLabels (go-kure/launcher#572).
func deploymentComponentLabels(name string) map[string]string {
	return map[string]string{"app": oam.ComponentLabelValue(name)}
}

// Generate creates a Kubernetes Deployment, and nothing beside it: no Service,
// no ServiceAccount, no claim (go-kure/launcher#702).
func (c *RoleDeploymentConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	deployment, err := c.createDeployment(app)
	if err != nil {
		return nil, err
	}
	return kindObject(deployment, c.Metadata)
}

func (c *RoleDeploymentConfig) createDeployment(app *stack.Application) (*appsv1.Deployment, error) {
	container, err := buildMainContainer(app.Name, mainContainerInput{
		Image:           c.Image,
		Command:         c.Command,
		Args:            c.Args,
		Resources:       c.Resources,
		Ports:           c.Ports,
		Env:             c.Env,
		EnvFrom:         c.EnvFrom,
		Probes:          c.Probes,
		WorkingDir:      c.WorkingDir,
		Lifecycle:       c.Lifecycle,
		SecurityContext: c.SecurityContext,
		VolumeMounts:    c.VolumeMounts,
		VolumeDevices:   c.VolumeDevices,
		Fields:          c.ContainerFields,
	})
	if err != nil {
		return nil, err
	}

	dep := kubernetes.CreateDeployment(kindObjectName(c.ObjectName, app.Name), app.Namespace)
	dep.Labels = deploymentComponentLabels(app.Name)
	dep.Annotations = nil
	// kure's constructor no longer injects spec.selector (removed default,
	// go-kure/kure builder-contract-release-1.md) — required by the API
	// server with no server-side default, so it must match the template
	// labels explicitly.
	dep.Spec.Selector = &metav1.LabelSelector{MatchLabels: deploymentComponentLabels(app.Name)}
	dep.Spec.Template.Labels = deploymentComponentLabels(app.Name)
	if err := c.PodMetadata.applyTo(&dep.Spec.Template); err != nil {
		return nil, err
	}
	kubernetes.SetDeploymentReplicas(dep, c.Replicas)

	// Under a scaler the HorizontalPodAutoscaler owns the count: the Deployment
	// is built without spec.replicas, whichever order the traits are declared
	// in (go-kure/launcher#1179). The held count is unused, so the replica half
	// of the non-RWX constraint reads one pod; the strategy half still applies.
	constraintReplicas := c.Replicas
	if c.scaled {
		dep.Spec.Replicas = nil
		constraintReplicas = 1
	}
	if err := applyNonRWXConstraint(dep, app.Name, c.PVCs, constraintReplicas, c.DeploymentSpec.Strategy); err != nil {
		return nil, err
	}
	// The authored strategy is applied after the non-RWX constraint, but the
	// order is defensive rather than load-bearing: the constraint reads the
	// config, not the object built so far, and rejects every authored strategy
	// that is not Recreate — so the only strategy that can still reach this
	// apply after a non-RWX claim is the Recreate the constraint just wrote.
	// Keeping the authored value last means a future non-strategy field the
	// constraint learns to force cannot be silently reverted here.
	c.DeploymentSpec.apply(dep)

	podSpec, err := buildPodSpec(podSpecInput{
		Config:                    c.PodSpec,
		MainContainer:             container,
		InitContainers:            c.InitContainers,
		Sidecars:                  c.Sidecars,
		Volumes:                   c.Volumes,
		Tolerations:               c.Tolerations,
		TopologySpreadConstraints: c.TopologySpreadConstraints,
		Affinity:                  c.Affinity,
	})
	if err != nil {
		return nil, err
	}
	dep.Spec.Template.Spec = podSpec

	return dep, nil
}

// containerPortProtocols is the set of container port protocols the API accepts.
var containerPortProtocols = []corev1.Protocol{corev1.ProtocolTCP, corev1.ProtocolUDP, corev1.ProtocolSCTP}

// schemaMainContainerPorts describes deployment's `ports` property: the main
// container's corev1.ContainerPort list, without the node-binding hostPort and
// hostIP.
func schemaMainContainerPorts() oam.PropertySchema {
	return schemaContainerPorts("Ports the main container declares. A named port is what the main container's probes and lifecycle hooks may address by name. Names and containerPort/protocol pairs must be unique; a name must also be unique across the pod's containers.")
}

// schemaContainerPorts describes one container's `ports` list, the main
// container's or a sidecar's (schemaSidecars): the entries parseContainerPorts
// reads, under description.
func schemaContainerPorts(description string) oam.PropertySchema {
	protoEnum := make([]any, 0, len(containerPortProtocols))
	for _, p := range containerPortProtocols {
		protoEnum = append(protoEnum, string(p))
	}
	return oam.PropertySchema{
		Type:        oam.PropertyTypeArray,
		Description: description,
		Items: &oam.PropertySchema{
			Type:        oam.PropertyTypeObject,
			Description: "One container port.",
			Properties: map[string]oam.PropertySchema{
				"containerPort": {Type: oam.PropertyTypeInteger, Required: true, Description: "Port number the container listens on, 1-65535."},
				"name":          {Type: oam.PropertyTypeString, Description: "Port name (an IANA service name: at most 15 lowercase alphanumerics and '-', with at least one letter)."},
				"protocol":      {Type: oam.PropertyTypeString, Default: string(corev1.ProtocolTCP), Enum: protoEnum, Description: "TCP, UDP or SCTP. Defaults to TCP."},
			},
		},
	}
}

// parseContainerPorts reads one container's `ports` from raw: deployment's main
// container or a sidecar (parseSidecars). Each entry's keys, containerPort
// range, name syntax and protocol are checked as the API server checks a
// container port, and a repeated name is refused as it refuses one. A repeated
// containerPort/protocol pair is refused too, which the API server only warns
// about: the second entry declares nothing the first did not. An absent or
// empty list declares no ports. A name repeated in another container of the
// pod is checkPodPortNames' to refuse.
//
// The second result lists the `ports[i].protocol` paths the author left out and
// this function filled with TCP (go-kure/launcher#1580), for the config's
// BuiltinDefaults.
func parseContainerPorts(props map[string]any) ([]corev1.ContainerPort, []string, error) {
	entries, _, err := parseObjectList(props, "ports")
	if err != nil {
		return nil, nil, err
	}
	var out []corev1.ContainerPort
	var filled []string
	names := map[string]bool{}
	pairs := map[string]bool{}
	for i, m := range entries {
		label := indexedLabel("ports", i)
		if err := rejectUnknownKeys(m, []string{"containerPort", "name", "protocol"}, label); err != nil {
			return nil, nil, err
		}
		port, present, err := parsePortField(m, "containerPort", label+".containerPort", 1)
		if err != nil {
			return nil, nil, err
		}
		if !present {
			return nil, nil, errors.Errorf("%s.containerPort: required", label)
		}
		cp := corev1.ContainerPort{ContainerPort: port, Protocol: corev1.ProtocolTCP}
		if name, present, err := parseStringField(m, "name", label+".name"); err != nil {
			return nil, nil, err
		} else if present {
			if errs := validation.IsValidPortName(name); len(errs) > 0 {
				return nil, nil, errors.Errorf("%s.name: invalid port name %q: %s", label, name, strings.Join(errs, "; "))
			}
			if names[name] {
				return nil, nil, errors.Errorf("%s.name: duplicate port name %q", label, name)
			}
			names[name] = true
			cp.Name = name
		}
		// Raw, so an explicit "" reaches the enum check and is refused, as the
		// published schema's enum refuses it, rather than reading as TCP.
		if proto, present, err := parseRawStringField(m, "protocol", label+".protocol"); err != nil {
			return nil, nil, err
		} else if present {
			if !containsValue(containerPortProtocols, corev1.Protocol(proto)) {
				return nil, nil, errors.Errorf("%s.protocol: must be one of %s, got %q", label, joinValues(containerPortProtocols), proto)
			}
			cp.Protocol = corev1.Protocol(proto)
		} else {
			filled = append(filled, label+".protocol")
		}
		pair := fmt.Sprintf("%d/%s", cp.ContainerPort, cp.Protocol)
		if pairs[pair] {
			return nil, nil, errors.Errorf("%s: duplicate port %s", label, pair)
		}
		pairs[pair] = true
		out = append(out, cp)
	}
	return out, filled, nil
}

// (applyNonRWXConstraint is shared by every kind that projects a Deployment;
// it lives in deployment_spec.go alongside the rest of the DeploymentSpec
// projection.)
