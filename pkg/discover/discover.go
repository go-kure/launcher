package discover

import (
	"cmp"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// Resource is one kind of object a draft reads.
type Resource struct {
	Group, Version, Resource, Kind string
	Namespaced                     bool
	// Fields are the dotted paths of the fields that are read; a step through
	// a list applies to each entry. Nothing else of an object is read.
	Fields []string
}

// The kinds a draft reads.
const (
	storageClass        = "StorageClass"
	gateway             = "Gateway"
	ingressClass        = "IngressClass"
	clusterIssuer       = "ClusterIssuer"
	clusterSecretStore  = "ClusterSecretStore"
	volumeSnapshotClass = "VolumeSnapshotClass"
	deployment          = "Deployment"
	node                = "Node"
	ingress             = "Ingress"
)

// Resources returns what has to be fetched. The caller owns the result. The
// server's version and API discovery are no objects, see [Cluster].
func Resources() []Resource {
	// The order of the class types is the order of the classes in a draft.
	return []Resource{
		{
			Group: "storage.k8s.io", Version: "v1", Resource: "storageclasses", Kind: storageClass,
			Fields: []string{"metadata.name", "metadata.annotations"},
		},
		{
			Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways", Kind: gateway, Namespaced: true,
			Fields: []string{
				"metadata.name", "metadata.namespace", "spec.listeners.protocol", "spec.listeners.hostname",
				"spec.allowedListeners.namespaces.from",
			},
		},
		{
			Group: "networking.k8s.io", Version: "v1", Resource: "ingressclasses", Kind: ingressClass,
			Fields: []string{"metadata.name", "metadata.annotations", "spec.controller"},
		},
		{
			Group: "cert-manager.io", Version: "v1", Resource: "clusterissuers", Kind: clusterIssuer,
			Fields: []string{
				"metadata.name", "spec.acme.solvers.selector.dnsZones", "spec.acme.solvers.selector.dnsNames", "spec.acme.solvers.selector.matchLabels",
				// Who trusts what the issuer signs; of selfSigned and ca only
				// that they are there is used.
				"spec.acme.server", "spec.selfSigned", "spec.ca",
			},
		},
		{
			Group: "external-secrets.io", Version: "v1", Resource: "clustersecretstores", Kind: clusterSecretStore,
			Fields: []string{"metadata.name"},
		},
		{
			Group: "snapshot.storage.k8s.io", Version: "v1", Resource: "volumesnapshotclasses", Kind: volumeSnapshotClass,
			Fields: []string{"metadata.name", "metadata.annotations"},
		},
		{
			Group: "apps", Version: "v1", Resource: "deployments", Kind: deployment, Namespaced: true,
			Fields: []string{"metadata.name", "metadata.namespace", "spec.template.spec.containers.image"},
		},
		{
			Version: "v1", Resource: "nodes", Kind: node,
			Fields: []string{"metadata.name", "metadata.labels"},
		},
		{
			Group: "networking.k8s.io", Version: "v1", Resource: "ingresses", Kind: ingress, Namespaced: true,
			Fields: []string{
				"metadata.name", "metadata.namespace", "metadata.annotations",
				"spec.ingressClassName", "spec.rules.host",
			},
		},
	}
}

// Cluster is what was read from a cluster.
type Cluster struct {
	// Name is the draft's metadata.name, "discovered" where empty.
	Name string
	// ServerVersion is the server's version, such as "v1.35.2".
	ServerVersion string
	// APIs is the result of API discovery, one entry for each group and version.
	APIs []metav1.APIResourceList
	// Objects are the objects of the kinds of Resources. A `kind: List` stands
	// for its items.
	Objects []unstructured.Unstructured
	// Unread names what could not be read.
	Unread []Unread
}

// Unread is one resource that could not be read, and why.
type Unread struct {
	Group, Resource, Reason string
}

// NoteKind says what a Note is about.
type NoteKind string

const (
	// NoteGuess is something the draft states and a person has to check, or
	// could not decide and a person has to state.
	NoteGuess NoteKind = "guess"
	// NoteUnread is a resource that could not be read.
	NoteUnread NoteKind = "unread"
	// NoteSkipped is something that was read and is not in the draft.
	NoteSkipped NoteKind = "skipped"
)

// Note is one thing about a draft that a person has to check.
type Note struct {
	Kind NoteKind
	// Field is the place in the draft, such as "spec.classes[1].zones", or ""
	// for the draft as a whole.
	Field string
	// Object is the object the note is about, or "".
	Object string
	Text   string
}

// Draft is a platform file that a person finishes by hand. Profile is what the
// draft states. What it only suggests stands in the YAML, as a line with a "#"
// that is not part of Profile until it is removed.
type Draft struct {
	Profile oam.ClusterProfile
	Notes   []Note

	// What the YAML suggests and Profile does not state.
	proposals   map[classID]*proposal
	region      string
	baseDomain  string
	noIngresses bool // the Ingresses could not be read
}

func (d *Draft) note(kind NoteKind, field, object, text string) {
	d.Notes = append(d.Notes, Note{Kind: kind, Field: field, Object: object, Text: text})
}

// FromCluster writes a draft platform file from what was read. The draft is a
// valid platform file, and the same input in any order gives the same draft. An
// input that holds a Secret is refused.
func FromCluster(in Cluster) (*Draft, error) {
	name := cmp.Or(in.Name, "discovered")
	if len(validation.IsDNS1123Subdomain(name)) > 0 {
		return nil, errors.Errorf("%q cannot be the draft's metadata.name: give a DNS-1123 subdomain", name)
	}
	objects, err := readObjects(in.Objects)
	if err != nil {
		return nil, err
	}
	d := &Draft{Profile: oam.ClusterProfile{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "ClusterProfile",
		Metadata:   oam.ClusterProfileMetadata{Name: name},
	}}
	// First in the text: it is the first thing a build with this file meets.
	d.note(NoteGuess, "spec.networkPolicies", "", "No NetworkPolicy statement is written: a build that writes a NetworkPolicy "+
		"(a route on a class with trafficFrom, for one) fails until you state one of two:\n"+
		"spec.networkPolicies: unenforced, where the cluster does not enforce NetworkPolicies, or\n"+
		networkPolicyAPI+" in spec.apis, where it does. Switch on one of the two lines.")
	d.note(NoteGuess, "spec.policy", "", "No spec.policy is written, so host access is off: where a build reads that a "+
		"pod asks for the host network or a host path, it refuses, until you allow it (spec.policy.allowHostNetwork: true, for one).\n"+
		"The other switches: allowPrivileged, allowHostPID, allowHostIPC, allowHostPathVolumes.")
	if err := d.unread(in.Unread); err != nil {
		return nil, err
	}
	d.version(in.ServerVersion)
	if err := d.classes(objects); err != nil {
		return nil, err
	}
	if err := d.apis(in.APIs); err != nil {
		return nil, err
	}

	text, err := d.YAML()
	if err != nil {
		return nil, err
	}
	// Nothing read from a cluster should end here: this guards a mistake of
	// launcher's own.
	if _, err := oam.ParseClusterProfile(text); err != nil {
		return nil, errors.Wrap(err, "launcher wrote a draft that is not a valid platform file, which is a bug in launcher")
	}
	return d, nil
}
