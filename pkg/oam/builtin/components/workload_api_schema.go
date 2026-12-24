package components

import (
	"reflect"
	"slices"

	corev1 "k8s.io/api/core/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

// This file derives the parts of the workload fragments that have the shape of a
// Kubernetes type: probes, lifecycle hooks, volume sources and string maps
// (go-kure/launcher#2069). Names, types and descriptions are the type's; what is
// published is what the parser takes.

// The keys parseProbe, parseLifecycleHandler and parseHTTPHeaders take.
var (
	probeHandlerKeys     = []string{"httpGet", "tcpSocket", "exec", "grpc"}
	probeNumberKeys      = []string{"initialDelaySeconds", "periodSeconds", "timeoutSeconds", "successThreshold", "failureThreshold", "terminationGracePeriodSeconds"}
	lifecycleHandlerKeys = []string{"httpGet", "exec", "sleep"}
	httpGetKeys          = []string{"port", "path", "host", "scheme", "httpHeaders"}
	httpHeaderKeys       = []string{"name", "value"}
	tcpSocketKeys        = []string{"port", "host"}
	execKeys             = []string{"command"}
	grpcKeys             = []string{"port", "service"}
	sleepKeys            = []string{"seconds"}
)

var handlerKeys = map[string][]string{
	"httpGet":   httpGetKeys,
	"tcpSocket": tcpSocketKeys,
	"exec":      execKeys,
	"grpc":      grpcKeys,
	"sleep":     sleepKeys,
}

// derivedFragment is a copy of the schema build gives, built once per process.
// name tells it apart in the cache of the kinds' schemas.
func derivedFragment(name string, build func() oam.PropertySchema) oam.PropertySchema {
	return derivedSchema("fragment "+name, func() map[string]oam.PropertySchema {
		return map[string]oam.PropertySchema{name: build()}
	})[name]
}

// exactObject is node, an object derived from an API type, cut to the fields keys
// and matched by their exact names, as a parser written by hand reads them.
func exactObject(node oam.PropertySchema, keys []string) oam.PropertySchema {
	fields := make(map[string]oam.PropertySchema, len(keys))
	for _, key := range keys {
		fields[key] = node.Properties[key]
	}
	node.Properties, node.GoValue = fields, false
	return node
}

// handlerNode is the schema of a probe or a lifecycle hook: the API type typ cut
// to the handlers and the other keys its parser takes, one handler at most.
func handlerNode(typ reflect.Type, description string, handlers []string, others ...string) oam.PropertySchema {
	derived := withAPIRequired(typ, apiSchema(typ, description))
	node := exactObject(derived, slices.Concat(handlers, others))
	for _, name := range handlers {
		handler := exactObject(node.Properties[name], handlerKeys[name])
		switch name {
		case "httpGet":
			// No fixed set: the parser takes the scheme in any letter case.
			scheme := handler.Properties["scheme"]
			scheme.Enum = nil
			scheme.Description = "Scheme to use for connecting to the host: HTTP or HTTPS, in any letter case. HTTP when left out."
			handler.Properties["scheme"] = scheme
			headers := handler.Properties["httpHeaders"]
			item := exactObject(*headers.Items, httpHeaderKeys)
			headers.Items, headers.GoValue = &item, false
			handler.Properties["httpHeaders"] = headers
		case "exec":
			markRequired(handler, "command")
		case "sleep":
			markRequired(handler, "seconds")
		}
		node.Properties[name] = handler
	}
	node.Exclusive = []oam.ExclusiveGroup{{Keys: slices.Clone(handlers)}}
	return node
}

// markRequired marks the field name of node, which node holds, as required.
func markRequired(node oam.PropertySchema, name string) {
	field := node.Properties[name]
	field.Required = true
	node.Properties[name] = field
}

// probeSchema is the schema of one probe of the kind kind.
func probeSchema(kind, description string) oam.PropertySchema {
	return derivedFragment(kind+" probe", func() oam.PropertySchema {
		numbers := slices.Clone(probeNumberKeys)
		// parseProbe refuses it on a readiness probe.
		if kind == "readiness" {
			numbers = slices.DeleteFunc(numbers, func(key string) bool { return key == "terminationGracePeriodSeconds" })
		}
		return handlerNode(reflect.TypeFor[corev1.Probe](), description+" Set exactly one of httpGet, tcpSocket, exec or grpc.", probeHandlerKeys, numbers...)
	})
}

// lifecycleHookSchema is the schema of one lifecycle hook.
func lifecycleHookSchema(hook, description string) oam.PropertySchema {
	return derivedFragment(hook+" hook", func() oam.PropertySchema {
		return handlerNode(reflect.TypeFor[corev1.LifecycleHandler](), description+" Set exactly one of httpGet, exec or sleep.", lifecycleHandlerKeys)
	})
}

// volumeSourceKeysRead are the keys of a volume entry that hold a source object.
var volumeSourceKeysRead = []string{"configMap", "csi", "downwardAPI", "emptyDir", "ephemeral", "image", "projected", "secret"}

// volumeSourceFields are the schemas of the source objects of a volume entry, by
// key: the fields of the corev1.VolumeSource field of that name, with what the
// API requires and what parseNestedVolume requires beside it.
func volumeSourceFields() map[string]oam.PropertySchema {
	return derivedFragment("volume sources", func() oam.PropertySchema {
		typ := reflect.TypeFor[corev1.VolumeSource]()
		all := apiSchema(typ, "")
		node := exactObject(all, volumeSourceKeysRead)
		node.GoValue = true
		node = withAPIRequired(typ, withFixedSets(typ, "", typ, node))

		markRequired(node.Properties["configMap"], "name")
		markRequired(node.Properties["secret"], "secretName")
		sources := node.Properties["projected"].Properties["sources"]
		markRequired(sources.Items.Properties["configMap"], "name")
		markRequired(sources.Items.Properties["secret"], "name")

		// The set stays the API's: the parser refuses Block with its own text.
		spec := node.Properties["ephemeral"].Properties["volumeClaimTemplate"].Properties["spec"]
		mode := spec.Properties["volumeMode"]
		mode.Description = "Filesystem (when left out). Block is not supported on this volume, which is mounted at mountPath."
		spec.Properties["volumeMode"] = mode
		return node
	}).Properties
}

// flatVolumeKeys are the keys a volume entry holds beside name, type and the
// mount keys: the flat form of a source (parseVolumesAt). Each call returns a new
// value.
func flatVolumeKeys() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"path":          {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "type", Equals: "hostPath"}, Description: "hostPath only: the absolute path on the node. The environment policy decides whether a hostPath volume is allowed."},
		"sizeLimit":     {Type: oam.PropertyTypeString, Description: "emptyDir only: the size limit, as a quantity. Not with the emptyDir object."},
		"configMapName": {Type: oam.PropertyTypeString, Description: "configMap only: the name of the ConfigMap. Not with the configMap object."},
		"secretName":    {Type: oam.PropertyTypeString, Description: "secret only: the name of the Secret. Not with the secret object."},
		"size":          {Type: oam.PropertyTypeString, Description: "pvc only: the storage the generated claim requests, as a quantity. Required without claimName, refused with it."},
		"storageClass":  {Type: oam.PropertyTypeString, Description: "pvc only: the StorageClass of the generated claim; an empty string asks for none. Refused with claimName."},
		"accessModes": {
			Type:        oam.PropertyTypeArray,
			Description: "pvc only: the claim's access modes, ReadWriteOnce when left out. With claimName, the modes of that claim.",
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeString, Enum: enumValues(accessModeSet), Description: "One access mode."},
		},
		"claimName":             {Type: oam.PropertyTypeString, Description: "pvc only: the name of an existing claim to mount. The component then generates no claim."},
		claimObjectNameProperty: {Type: oam.PropertyTypeString, Description: "pvc only: the name of the claim this volume generates, used as written. Refused with claimName."},
	}
}

// withStringValues declares on node, an open object whose values are strings,
// the type of its values.
func withStringValues(node oam.PropertySchema) oam.PropertySchema {
	return withAPIFields(node, apiSchema(reflect.TypeFor[map[string]string](), ""))
}
