package components

import (
	"fmt"
	"strconv"
	"strings"

	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	"github.com/go-kure/kure/pkg/kubernetes/fluxcd"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/internal/fluxduration"
)

// BucketHandler handles the kind-named `bucket` component: a 1:1 projection of
// Flux's BucketSpec. It emits one Bucket named after the component. See
// fluxsource.go for what the source components share.
type BucketHandler struct{}

// bucketDurations are BucketSpec's duration fields. timeout takes no h unit.
var bucketDurations = []fluxDurationField[sourcev1.BucketSpec]{
	{path: []string{"interval"}, form: fluxduration.Interval, get: func(s *sourcev1.BucketSpec) *metav1.Duration { return &s.Interval }},
	{path: []string{"timeout"}, form: fluxduration.SourceTimeout, get: func(s *sourcev1.BucketSpec) *metav1.Duration { return s.Timeout }},
}

// CanHandle returns true for the bucket component type.
func (h *BucketHandler) CanHandle(componentType string) bool {
	return componentType == "bucket"
}

// PropertySchema declares every top-level key of sourcev1.BucketSpec. A test
// ties this key set to the struct.
func (h *BucketHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("bucket", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *BucketHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("bucket", oam.DeclareBounds(withNestedEnums("bucket", map[string]oam.PropertySchema{
		"provider":           withEnum(fluxSourceString("Bucket spec.provider: generic (S3-compatible, Flux's default), aws, gcp or azure. Flux's gcp provider ignores endpoint and fetches from storage.googleapis.com, which is then the host the policy's allowed registries must list."), orEmpty(bucketProviders)...),
		"bucketName":         fluxSourceRequiredString("Bucket spec.bucketName: the object storage bucket."),
		"endpoint":           fluxSourceRequiredString("Bucket spec.endpoint: the object storage address, host[:port] or a URL as the provider expects. Except under provider gcp, its host must be in the policy's allowed registries when that list is non-empty; such a list also refuses an Amazon S3 endpoint (any containing amazonaws) unless the provider is azure or gcp, since Flux's S3 client picks the host it contacts from region at runtime."),
		"sts":                fluxSourceObject("Bucket spec.sts: a Security Token Service for temporary credentials (aws and generic providers). Its endpoint is not checked against the allowed registries."),
		"insecure":           fluxSourceBool("Bucket spec.insecure: allow a non-TLS endpoint."),
		"region":             fluxSourceString("Bucket spec.region of the endpoint. With an Amazon S3 endpoint it selects the host Flux fetches from (see endpoint)."),
		"prefix":             fluxSourceString("Bucket spec.prefix for server-side filtering of objects."),
		"secretRef":          fluxSourceObject("Bucket spec.secretRef: the Secret holding the credentials, in the namespace the Bucket lands in."),
		"serviceAccountName": fluxSourceString("Bucket spec.serviceAccountName for workload identity (gcp and aws providers)."),
		"certSecretRef":      fluxSourceObject("Bucket spec.certSecretRef: the Secret holding a client certificate and/or CA certificate (generic provider)."),
		"proxySecretRef":     fluxSourceObject("Bucket spec.proxySecretRef: the Secret holding the proxy configuration."),
		"interval":           fluxSourceString("Bucket spec.interval as a Flux duration: unsigned, units ms, s, m, h, e.g. 10m or 1h30m; 0s or at least 1ms. Defaults to 60m when unset or zero."),
		"timeout":            fluxSourceString("Bucket spec.timeout for fetch operations, as a Flux duration: unsigned, units ms, s, m (no h), e.g. 30s or 5m; 0s or at least 1ms. An hour or more is emitted in minutes, 90m as 90m0s."),
		"ignore":             fluxSourceString("Bucket spec.ignore: exclusion patterns in .sourceignore format."),
		"suspend":            fluxSourceBool("Bucket spec.suspend: stop reconciling the source."),
	}), registryBounds("endpoint", "provider")))
}

// ToApplicationConfig decodes the component's properties strictly into a
// sourcev1.BucketSpec: any key BucketSpec does not declare, at any depth, and
// any wrongly typed value is an error. Checks: bucketName and endpoint are set.
func (h *BucketHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	spec, _, err := builtin.DecodeStrictJSON[sourcev1.BucketSpec](component.Properties)
	if err != nil {
		return nil, errors.Errorf("bucket: properties do not decode as a BucketSpec: %w", err)
	}
	if err := checkAuthoredFluxDurations("bucket", component.Properties, bucketDurations); err != nil {
		return nil, err
	}
	cfg := &BucketConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredProperties(component.Properties, bucketRequired); err != nil {
		return nil, err
	}
	return cfg, nil
}

// bucketRequired is the required list of the bucket kind, generated as
// helmReleaseRequired is and read, as it is, after the kind's own checks.
var bucketRequired = generatedKindRequired("bucket")

// BucketConfig implements stack.ApplicationConfig for bucket components.
type BucketConfig struct {
	// Name is the component name, and the Bucket's name unless ObjectName
	// names it.
	Name string
	// ObjectName names the Bucket (oam.Component.ObjectName). Empty for Name.
	ObjectName string
	// Metadata is the labels and annotations authored for the Bucket
	// (oam.Component.ObjectMetadata).
	Metadata oam.ObjectMetadata
	// Namespace is the application namespace. The Bucket lands here unless a
	// Flux namespace is set (SetFluxNamespace).
	Namespace string
	// Spec is the Bucket spec as authored. Generate copies it and applies the
	// interval default to the copy.
	Spec sourcev1.BucketSpec

	// fluxNS overrides the Bucket's namespace. Set by postProcessFluxNamespace
	// via TransformContext.FluxNamespace.
	fluxNS string
}

// validate holds the checks shared by the parse path and Generate, which
// repeats them for a config built directly by a library caller. The CRD has no
// pattern for endpoint, so only its presence is checked.
func (c *BucketConfig) validate() error {
	if err := checkFluxDurations("bucket", &c.Spec, bucketDurations); err != nil {
		return err
	}
	if c.Spec.BucketName == "" {
		return errors.New("bucket: bucketName is required")
	}
	if c.Spec.Endpoint == "" {
		return errors.New("bucket: endpoint is required")
	}
	return nil
}

// gcsHost is the host Flux's gcp Bucket provider fetches from: its client is
// Google Cloud Storage's own, built without an endpoint option, so it reaches
// the storage service's default host and never reads spec.endpoint.
const gcsHost = "storage.googleapis.com"

// ApplyPolicy rejects a Bucket whose fetch host is not in the policy's allowed
// registries: the endpoint host for the generic, aws and azure providers (and
// none, which Flux treats as generic), and gcsHost for gcp, whose endpoint Flux
// ignores. Under a non-empty allowlist it also refuses an Amazon S3 endpoint on
// the S3 client's path (every provider but gcp and azure), whose contacted host
// cannot be checked (namesAmazonS3).
func (c *BucketConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if c.Spec.Provider == sourcev1.BucketProviderGoogle {
		return enforceFluxSourceHost("bucket", "provider gcp (Flux ignores endpoint)", gcsHost, p)
	}
	if c.Spec.Provider != sourcev1.BucketProviderAzure && p != nil && len(p.AllowedRegistries()) > 0 &&
		namesAmazonS3(c.Spec.Endpoint) {
		// The endpoint is named as displayHost renders its host, or not at all:
		// userinfo or a query on it can carry a credential.
		shown, _ := displayHost(urlAuthority(c.Spec.Endpoint))
		if shown == "" {
			shown = "(host not shown)"
		} else {
			shown = strconv.Quote(shown)
		}
		return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("bucket: endpoint: %s is treated as an Amazon S3 host (it contains \"amazonaws\"): "+
			"Flux's S3 client fetches such a bucket not from endpoint but from the S3 host of spec.region, or of the bucket's "+
			"location when region is unset, chosen at runtime, so the host cannot be checked against the allowed registries %v",
			shown, p.AllowedRegistries()))
	}
	return enforceFluxSourceHost("bucket", "endpoint", c.Spec.Endpoint, p)
}

// namesAmazonS3 reports whether a Bucket endpoint may be one the S3 client
// behind Flux's generic and aws providers (minio-go) treats as Amazon S3. For
// such an endpoint that client replaces the host with the regional S3 host of
// the bucket's region — spec.region, which may name any AWS region or
// partition, else the location it discovers — so the endpoint an allowlist
// admitted is not the host fetched from. It errs broad, since the refusal it
// drives fails closed: the client's Amazon host patterns leave their dots
// unescaped, so look-alikes such as s3.x-amazonaws.com match them too, and any
// endpoint containing "amazonaws", in any case, counts. The whole value is
// tested: an endpoint is host[:port], and the client refuses one with a path.
func namesAmazonS3(endpoint string) bool {
	return strings.Contains(strings.ToLower(endpoint), "amazonaws")
}

// SetFluxNamespace moves the Bucket to ns. Satisfies
// pkg/oam.fluxNamespaceSettable.
func (c *BucketConfig) SetFluxNamespace(ns string) { c.fluxNS = ns }

// Generate emits the Bucket.
func (c *BucketConfig) Generate(_ *stack.Application) ([]*client.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	b := fluxcd.CreateBucket(kindObjectName(c.ObjectName, c.Name), fluxSourceNamespace(c.Namespace, c.fluxNS))
	// A deep copy, so no render shares a pointer or slice with the config.
	b.Spec = *c.Spec.DeepCopy()
	defaultFluxSourceInterval(&b.Spec.Interval)
	return emitFluxSource("bucket", b, b.Spec.Timeout, c.Metadata)
}
