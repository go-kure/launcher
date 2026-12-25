package components

import (
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file publishes the nested fields a kind refuses unauthored in the
// kind's property schema (go-kure/launcher#1831). A kind's schema declares its
// top-level properties and leaves a structured one open, so `cluster` was
// published required and `cluster.name`, which the build refuses too, was not:
// a request that passed schema validation failed later in the build, in words
// the schema never announced.
//
// Two sources say what a kind refuses whatever else is authored: its generated
// required list (kind_required.go) and handRefusedRequired, the fields a
// kind's own check refuses that the list does not hold. A kind published to
// full depth (apiDepthKinds) has the whole list published, since its parent
// tree is declared (withAPIDepth). Another kind has only the paths required
// whenever it is built: one under an optional parent stays with the build, as
// publishing it would declare the whole parent tree.

// handRefusedRequired lists, by kind component, the nested fields the kind's
// own check refuses unauthored and the generated list does not hold, each with
// what the schema says of it. TestHandRefusedRequired_RefusedByBuild holds each
// to the kind's refusal of the document without it.
var handRefusedRequired = map[string]map[string]string{
	// The CRD requires both, and the Go type leaves an unauthored one out, so
	// the generated list does not hold them.
	"certificate": {
		"renewal.windows[].cron":           "the cron expression of the moments the window opens",
		"renewal.windows[].windowDuration": "how long the window stays open from each moment the cron expression names",
	},
	// The CRD requires both, and the Go type leaves an unauthored one out.
	"cilium-bgpadvertisement": {
		"advertisements[].interface.name":    "the local interface whose addresses are advertised",
		"advertisements[].service.addresses": "at least one of the Service address types to advertise: ClusterIP, ExternalIP or LoadBalancerIP",
	},
	// A policy kind's list is kept by hand (ciliumNetworkPolicyRequired).
	"cilium-clusterwidenetworkpolicy": ciliumPolicyMarks(ciliumClusterwideNetworkPolicyRequired),
	"cilium-networkpolicy":            namespacedCiliumPolicyMarks(),
	// The CRD requires it, and the type leaves an unauthored one out too.
	"helmrelease":       {"chart.spec.sourceRef.kind": "the kind of the source: HelmRepository, GitRepository or Bucket"},
	"cnpg-database":     {"cluster.name": cnpgClusterRefText},
	"cnpg-databaserole": {"cluster.name": cnpgClusterRefText},
	"cnpg-publication":  {"cluster.name": cnpgClusterRefText},
	"cnpg-subscription": {"cluster.name": cnpgClusterRefText},
	"cnpg-pooler":       poolerPodMarks(),
	// The generated list of neither kind holds these.
	"gateway": {"listeners[].filters.requests[].externalAuth.protocol": gatewayExternalAuthProtocolText},
	"listenerset": {
		"listeners[].name":     "the name of the listener, unique in the set",
		"listeners[].port":     "the port the listener takes traffic on",
		"listeners[].protocol": "the protocol the listener takes",
		"listeners[].filters.requests[].externalAuth.protocol": gatewayExternalAuthProtocolText,
	},
	"prometheus-probe": {"prober.url": proberURLRequired, "params[].name": probeParamNameRequired},
	// The operator refuses it, and its CRD does not require it.
	"garage-key": {"importKey.secretRef.name": "the name of the Secret that holds the imported access key"},
	"tcproute":   {"rules[].backendRefs": gatewayRouteBackendRefsText},
	"tlsroute":   {"rules[].backendRefs": gatewayRouteBackendRefsText},
	"udproute":   {"rules[].backendRefs": gatewayRouteBackendRefsText},
	// These kinds refuse these through their own required list.
	"vl-single":              labelSelectorRequired(vlSingleOpenSelectors...),
	"vl-agent":               labelSelectorRequired(vlAgentOpenSelectors...),
	"vt-single":              labelSelectorRequired(vtSingleOpenSelectors...),
	"vt-agent":               labelSelectorRequired(vtAgentOpenSelectors...),
	"vm-anomaly":             labelSelectorRequired(vmAnomalyOpenSelectors...),
	"vm-cluster":             labelSelectorRequired(vmClusterOpenSelectors...),
	"vl-cluster":             labelSelectorRequired(vlClusterOpenSelectors...),
	"vt-cluster":             labelSelectorRequired(vtClusterOpenSelectors...),
	"vm-estimator":           labelSelectorRequired(vmEstimatorOpenSelectors...),
	"vm-agent":               labelSelectorRequired(vmAgentOpenSelectors...),
	"vm-alert":               labelSelectorRequired(vmAlertOpenSelectors...),
	"vm-alertmanager":        labelSelectorRequired(vmAlertmanagerOpenSelectors...),
	"vm-alertmanager-config": vmAlertmanagerConfigRequired,
	"vm-auth":                labelSelectorRequired(vmAuthOpenSelectors...),
	"vm-single":              labelSelectorRequired(vmSingleOpenSelectors...),
}

const gatewayExternalAuthProtocolText = "the protocol of the external authorization service: HTTP or GRPC"

// poolerPodMarks are the fields of the pooler's pod template that the upstream
// source marks required and the Go types leave out when unauthored.
func poolerPodMarks() map[string]string {
	out := map[string]string{
		"template.spec.volumes[].projected.sources[].podCertificate.keyType":    "the type of the key of the certificate",
		"template.spec.volumes[].projected.sources[].podCertificate.signerName": "the signer the certificate is requested of",
	}
	for _, list := range []string{"containers", "initContainers"} {
		rule := "template.spec." + list + "[].restartPolicyRules[]."
		out[rule+"action"] = "what the rule does when it matches"
		out[rule+"exitCodes.operator"] = "how the exit code is compared with the values"
	}
	return out
}

// ciliumPolicyMarks is a policy kind's required list as the schema publishes
// it: without a label's key, since no label is published, and without what is
// below the fields the kind refuses.
func ciliumPolicyMarks(required map[string]string, refused ...string) map[string]string {
	out := maps.Clone(required)
	maps.DeleteFunc(out, func(path, _ string) bool {
		return strings.HasSuffix(path, ".labels[].key") ||
			slices.ContainsFunc(refused, func(field string) bool { return strings.HasPrefix(path, field+".") })
	})
	return out
}

// namespacedCiliumPolicyMarks is the cilium-networkpolicy kind's: nothing below
// the nodeSelector it refuses, and the endpointSelector, which validateCiliumRule
// refuses a rule without (the CRD takes either selector).
func namespacedCiliumPolicyMarks() map[string]string {
	out := ciliumPolicyMarks(ciliumNetworkPolicyRequired, "spec.nodeSelector", "specs[].nodeSelector")
	for _, rule := range []string{"spec", "specs[]"} {
		out[rule+".endpointSelector"] = "the endpoints of the namespace the rule selects; {} selects every one"
	}
	return out
}

// gatewayRouteBackendRefsText is what a route kind says of the backends of a
// rule, which gatewayRouteBackendRefs refuses without.
const gatewayRouteBackendRefsText = "at least one backend the rule sends traffic to"

// nestedRequiredTypes holds the type of each field publishNestedRequired
// declares, by kind component and path, where the handler's schema does not
// declare it: every published node states its type
// (TestBuiltinHandlerSchemaEveryNodeDeclaresItsType), and the paths hold none.
// TestNestedRequiredTypes_MatchTheAPI holds each to the type the kind's API
// gives the field, and to a path the kind publishes.
var nestedRequiredTypes = map[string]oam.PropertyType{
	"artifactgenerator artifacts[].copy":                               oam.PropertyTypeArray,
	"artifactgenerator artifacts[].copy[].from":                        oam.PropertyTypeString,
	"artifactgenerator artifacts[].copy[].to":                          oam.PropertyTypeString,
	"artifactgenerator artifacts[].name":                               oam.PropertyTypeString,
	"artifactgenerator sources[].alias":                                oam.PropertyTypeString,
	"artifactgenerator sources[].kind":                                 oam.PropertyTypeString,
	"artifactgenerator sources[].name":                                 oam.PropertyTypeString,
	"backendtlspolicy validation.hostname":                             oam.PropertyTypeString,
	"certificate issuerRef.name":                                       oam.PropertyTypeString,
	"cilium-bgpadvertisement advertisements[].advertisementType":       oam.PropertyTypeString,
	"cilium-bgpclusterconfig bgpInstances[].name":                      oam.PropertyTypeString,
	"cilium-bgpnodeconfigoverride bgpInstances[].name":                 oam.PropertyTypeString,
	"cilium-egressgatewaypolicy egressGateway.nodeSelector":            oam.PropertyTypeObject,
	"cilium-localredirectpolicy redirectBackend.localEndpointSelector": oam.PropertyTypeObject,
	"cilium-localredirectpolicy redirectBackend.toPorts":               oam.PropertyTypeArray,
	"cilium-localredirectpolicy redirectBackend.toPorts[].port":        oam.PropertyTypeString,
	"cilium-localredirectpolicy redirectBackend.toPorts[].protocol":    oam.PropertyTypeString,
	"cnpg-backup cluster.name":                                         oam.PropertyTypeString,
	"cnpg-clusterimagecatalog images[].image":                          oam.PropertyTypeString,
	"cnpg-clusterimagecatalog images[].major":                          oam.PropertyTypeInteger,
	"cnpg-imagecatalog images[].image":                                 oam.PropertyTypeString,
	"cnpg-imagecatalog images[].major":                                 oam.PropertyTypeInteger,
	"cnpg-objectstore configuration.destinationPath":                   oam.PropertyTypeString,
	"cnpg-pooler cluster.name":                                         oam.PropertyTypeString,
	"cnpg-scheduledbackup cluster.name":                                oam.PropertyTypeString,
	"fluxcd-alert eventSources[].kind":                                 oam.PropertyTypeString,
	"fluxcd-alert eventSources[].name":                                 oam.PropertyTypeString,
	"fluxcd-alert providerRef.name":                                    oam.PropertyTypeString,
	"fluxcd-kustomization sourceRef.kind":                              oam.PropertyTypeString,
	"fluxcd-kustomization sourceRef.name":                              oam.PropertyTypeString,
	"fluxcd-receiver resources[].kind":                                 oam.PropertyTypeString,
	"fluxcd-receiver resources[].name":                                 oam.PropertyTypeString,
	"garage-bucket clusterRef.name":                                    oam.PropertyTypeString,
	"garage-key clusterRef.name":                                       oam.PropertyTypeString,
	"gateway listeners[].name":                                         oam.PropertyTypeString,
	"gateway listeners[].port":                                         oam.PropertyTypeInteger,
	"gateway listeners[].protocol":                                     oam.PropertyTypeString,
	"helmchart sourceRef.kind":                                         oam.PropertyTypeString,
	"helmchart sourceRef.name":                                         oam.PropertyTypeString,
	"imagepolicy imageRepositoryRef.name":                              oam.PropertyTypeString,
	"imageupdateautomation sourceRef.kind":                             oam.PropertyTypeString,
	"imageupdateautomation sourceRef.name":                             oam.PropertyTypeString,
	"listenerset parentRef.name":                                       oam.PropertyTypeString,
	"mariadb-sqljob passwordSecretKeyRef.key":                          oam.PropertyTypeString,
	"referencegrant from[].group":                                      oam.PropertyTypeString,
	"referencegrant from[].kind":                                       oam.PropertyTypeString,
	"referencegrant from[].namespace":                                  oam.PropertyTypeString,
	"referencegrant to[].group":                                        oam.PropertyTypeString,
	"referencegrant to[].kind":                                         oam.PropertyTypeString,
	"cnpg-database cluster.name":                                       oam.PropertyTypeString,
	"cnpg-databaserole cluster.name":                                   oam.PropertyTypeString,
	"cnpg-publication cluster.name":                                    oam.PropertyTypeString,
	"cnpg-subscription cluster.name":                                   oam.PropertyTypeString,
	"prometheus-probe prober.url":                                      oam.PropertyTypeString,
	"tcproute rules[].backendRefs":                                     oam.PropertyTypeArray,
	"tlsroute rules[].backendRefs":                                     oam.PropertyTypeArray,
	"udproute rules[].backendRefs":                                     oam.PropertyTypeArray,
	"vl-agent remoteWrite[].url":                                       oam.PropertyTypeString,
	"vm-agent remoteWrite[].url":                                       oam.PropertyTypeString,
	"vm-alert datasource.url":                                          oam.PropertyTypeString,
	"vm-anomaly reader.datasourceURL":                                  oam.PropertyTypeString,
	"vm-anomaly reader.samplingPeriod":                                 oam.PropertyTypeString,
	"vm-anomaly writer.datasourceURL":                                  oam.PropertyTypeString,
	"vt-agent remoteWrite[].url":                                       oam.PropertyTypeString,
}

// unconditionalPaths returns, sorted, the paths of a required list that are
// required whenever the kind is built: those whose every ancestor is itself in
// the list. An array mark is not part of the lookup (`a[].b` has the ancestor
// `a`). A path under a parent the list leaves out is conditional on that
// parent being authored.
func unconditionalPaths(paths []string) []string {
	listed := make(map[string]bool, len(paths))
	for _, path := range paths {
		listed[path] = true
	}
	var out []string
	for _, path := range paths {
		segments := strings.Split(path, ".")
		unconditional := true
		for i := 1; i < len(segments) && unconditional; i++ {
			unconditional = listed[strings.TrimSuffix(strings.Join(segments[:i], "."), "[]")]
		}
		if unconditional {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

// inClaimStatus reports whether path lies in the status of a claim template.
func inClaimStatus(path string) bool {
	return strings.Contains(path, "laimTemplate.status.") || strings.Contains(path, "laimTemplates[].status.")
}

// nestedRequiredPaths returns, by path, what the schema of a kind component
// says of each field it publishes required below the top level: the kind's
// generated paths, those under an optional parent only for a kind of
// apiDepthKinds, the kindRequiredParents of such a kind, and its
// handRefusedRequired ones. None lies in a claim's status: the cluster writes
// it, and no kind publishes a field of it (apiFields).
func nestedRequiredPaths(component string) map[string]string {
	out := map[string]string{}
	says := generatedKindRequired(component)
	paths := kindRequiredPaths[component]
	if _, deep := apiDepthKinds[component]; !deep {
		paths = unconditionalPaths(paths)
	} else {
		paths = slices.AppendSeq(slices.Clone(paths), maps.Keys(kindRequiredParents[component]))
	}
	for _, path := range paths {
		if !inClaimStatus(path) {
			out[path] = says[path]
		}
	}
	maps.Copy(out, handRefusedRequired[component])
	return out
}

// publishNestedRequired returns schema with the nested required fields of the
// kind component published: each path of nestedRequiredPaths is Required in
// the node it names. A field the schema does not declare is declared, with the
// type nestedRequiredTypes holds for it. Every ancestor of such a path is a path
// itself (that is what unconditional means), and the paths are taken parents
// first, so an ancestor is declared before the field below it. A declared node
// keeps everything it says. The schema is not modified: nodes on a path are
// copied. A path that cannot be reached, or a field with no recorded type, is
// left out and fails TestKindSchemas_PublishNestedRequired by name. The fixed
// sets below an open object are declared last (withNestedEnums), so a required
// field gets its `enum` too.
func publishNestedRequired(component string, schema map[string]oam.PropertySchema) map[string]oam.PropertySchema {
	paths := nestedRequiredPaths(component)
	out := maps.Clone(schema)
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		out = requireAt(out, strings.Split(path, "."), requiredLeaf(nestedRequiredTypes[component+" "+path], paths[path]))
	}
	return withNestedEnums(component, out)
}

// requiredLeaf is the node declared for a field the schema lacks: of the type,
// saying why it is required. An object is open, and an array holds open
// objects, which is all a path below it needs. It is nil for no type.
func requiredLeaf(typ oam.PropertyType, says string) *oam.PropertySchema {
	leaf := oam.PropertySchema{Type: typ, Required: true, Description: "Required: " + says}
	switch typ {
	case "":
		return nil
	case oam.PropertyTypeObject:
		leaf.AdditionalProperties = true
	case oam.PropertyTypeArray:
		leaf.Items = &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "One element of the list, an object."}
	case oam.PropertyTypeString, oam.PropertyTypeInteger, oam.PropertyTypeBoolean, oam.PropertyTypeNumber, oam.PropertyTypeClass:
		// A scalar needs nothing beyond its type.
	}
	return &leaf
}

// requireAt marks the field named by segments Required below properties,
// declaring it as leaf where it is missing, and returns the properties it
// changed. It changes nothing where a node on the way is not declared.
func requireAt(properties map[string]oam.PropertySchema, segments []string, leaf *oam.PropertySchema) map[string]oam.PropertySchema {
	key, isArray := strings.CutSuffix(segments[0], "[]")
	key, isMap := strings.CutSuffix(key, "{}")
	node, declared := properties[key]
	if len(segments) == 1 {
		switch {
		case isArray, isMap:
			return properties
		case declared:
			node.Required = true
		case leaf == nil:
			return properties
		default:
			node = *leaf
		}
	} else {
		if !declared {
			return properties
		}
		if isMap {
			if node.AdditionalPropertiesSchema == nil {
				return properties
			}
			value, ok := requireBelow(*node.AdditionalPropertiesSchema, isArray, segments[1:], leaf)
			if !ok {
				return properties
			}
			node.AdditionalPropertiesSchema = &value
		} else {
			below, ok := requireBelow(node, isArray, segments[1:], leaf)
			if !ok {
				return properties
			}
			node = below
		}
	}
	if properties == nil {
		properties = map[string]oam.PropertySchema{}
	}
	properties[key] = node
	return properties
}

// requireBelow applies requireAt below node: in its elements where list is set,
// in its own fields otherwise. It reports false for a list that declares no
// element.
func requireBelow(node oam.PropertySchema, list bool, segments []string, leaf *oam.PropertySchema) (oam.PropertySchema, bool) {
	if !list {
		node.Properties = requireAt(maps.Clone(node.Properties), segments, leaf)
		return node, true
	}
	if node.Items == nil {
		return node, false
	}
	item := *node.Items
	item.Properties = requireAt(maps.Clone(item.Properties), segments, leaf)
	node.Items = &item
	return node, true
}
