package traits

import (
	"time"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	"github.com/go-kure/kure/pkg/kubernetes/certmanager"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
)

// CertificateHandler handles OAM certificate traits.
type CertificateHandler struct{}

// CanHandle returns true for certificate trait type.
func (h *CertificateHandler) CanHandle(traitType string) bool {
	return traitType == "certificate"
}

const issuerClassHint = "the certificate trait names no issuer: write `class` (public or internal), which the Cluster Profile's classes resolve; for a namespaced Issuer or an issuer by its real name, write a `certificate` component"

// UnsupportedFieldHint points a written issuerRef or scope at `class`.
func (h *CertificateHandler) UnsupportedFieldHint(key string) string {
	if key == "issuerRef" || key == "scope" {
		return issuerClassHint
	}
	return ""
}

// PropertySchema declares the certificate trait's user-facing properties.
func (h *CertificateHandler) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"name": {Type: oam.PropertyTypeString, Required: true, Description: "Name of the trait's object: the Certificate, and the Secret that stores the issued certificate and its private key, are both named <component>-<name>, and a reference writes that whole name."},
		"class": {
			Type: oam.PropertyTypeClass, Of: []string{"cert-manager.io/v1/ClusterIssuer"},
			Description: "Who signs the certificate. Unwritten takes the Cluster Profile's default ClusterIssuer class; with no default the build fails.",
		},
		"dnsNames":    {Type: oam.PropertyTypeArray, Required: true, Items: &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "A DNS name (SAN) to include in the certificate."}, Description: "DNS names the certificate is issued for."},
		"duration":    {Type: oam.PropertyTypeString, Default: "2160h", Description: "Total validity duration of the certificate as a Go duration (e.g. 2160h)."},
		"renewBefore": {Type: oam.PropertyTypeString, Default: "360h", Description: "How long before expiry cert-manager renews the certificate, as a Go duration."},
		// privateKey is user-authored (not capability-injected) and optional; when
		// omitted cert-manager applies its own defaults (RSA 2048). algorithm-specific
		// size validation is enforced in parseProperties, not the schema.
		"privateKey": {
			Type:        oam.PropertyTypeObject,
			Description: "Private key options; when omitted cert-manager applies its own defaults (RSA 2048).",
			Properties: map[string]oam.PropertySchema{
				"algorithm":      {Type: oam.PropertyTypeString, Enum: []any{"RSA", "ECDSA", "Ed25519", "MLDSA"}, Description: "Private key algorithm (RSA, ECDSA, Ed25519 or MLDSA). MLDSA needs cert-manager's MLDSAPrivateKeys feature gate."},
				"size":           {Type: oam.PropertyTypeInteger, Description: "Private key size in bits, or the MLDSA parameter set (44, 65 or 87); valid values depend on the algorithm."},
				"encoding":       {Type: oam.PropertyTypeString, Enum: []any{"PKCS1", "PKCS8"}, Description: "Private key encoding (PKCS1 or PKCS8)."},
				"rotationPolicy": {Type: oam.PropertyTypeString, Enum: []any{"Never", "Always"}, Description: "Whether cert-manager regenerates the private key on renewal (Never or Always)."},
			},
		},
	}
}

// Apply creates a cert-manager Certificate resource appended to the bundle.
func (h *CertificateHandler) Apply(trait *oam.Trait, app *stack.Application, bundle *stack.Bundle) error {
	config, err := h.parseProperties(trait.Properties, trait.ClassAlias("class"), app)
	if err != nil {
		return err
	}
	// The Secret cert-manager writes is named as the Certificate is, so no hook
	// is asked for it, and what refers to it (a secret volume, an ingress
	// trait's tls entry) is authored apart: its name is claimed in the namespace
	// it lands in (a Flux object that reads it moves it).
	if config.SecretName, err = traitObjectName(trait, app.Name, config.SecretName); err != nil {
		return err
	}
	if err := trait.ClaimFluxInputName(secretKind, app.Namespace, config.SecretName, "name",
		"Secret", config.SecretName); err != nil {
		return err
	}

	subAppName, err := resolveSubApplicationName(trait, config.SecretName)
	if err != nil {
		return err
	}
	certApp := stack.NewApplication(
		subAppName,
		app.Namespace,
		config,
	)
	bundle.Applications = append(bundle.Applications, certApp)
	return nil
}

// missingClass marks a handler's refusal of a property that names no class of
// kind as a missing class, unless its value is no name at all: that is wrong in
// itself.
func missingClass(value any, kind, alias string, refusal error) error {
	if _, isName := value.(string); !isName && !oam.IsNullValue(value) {
		return refusal
	}
	return oam.NewMissingClassError([]string{kind}, alias, refusal)
}

// classAlias is the alias the engine read in `class`, "" where none was written.
func (h *CertificateHandler) parseProperties(props map[string]any, classAlias string, app *stack.Application) (*CertificateConfig, error) {
	config := &CertificateConfig{
		componentName: app.Name,
		Duration:      "2160h",
		RenewBefore:   "360h",
	}

	// SecretName holds the written name until Apply composes the object's.
	name, ok := props["name"].(string)
	if !ok || name == "" {
		return nil, errors.New("required property 'name' missing or not a string")
	}
	if err := checkAuthoredObjectName("name", "the Certificate and its Secret", name); err != nil {
		return nil, err
	}
	config.SecretName = name

	for _, key := range []string{"issuerRef", "scope"} {
		if _, written := props[key]; written {
			return nil, errors.Errorf("%s: %s", key, issuerClassHint)
		}
	}
	// The engine has replaced the alias of `class` with the ClusterIssuer's name.
	issuer, _ := props["class"].(string)
	if issuer == "" {
		return nil, missingClass(props["class"], issuerClassType, classAlias,
			errors.New("no ClusterIssuer to sign the certificate: give the Cluster Profile a default cert-manager.io/v1/ClusterIssuer class under spec.classes, or write a `class` (public or internal) that one of its classes serves"))
	}
	config.IssuerName = issuer
	config.IssuerKind = "ClusterIssuer"

	dnsNamesRaw, ok := props["dnsNames"].([]any)
	if !ok || len(dnsNamesRaw) == 0 {
		return nil, errors.New("required property 'dnsNames' missing or empty")
	}
	dnsNames := make([]string, 0, len(dnsNamesRaw))
	for i, v := range dnsNamesRaw {
		s, ok := v.(string)
		if !ok {
			return nil, errors.Errorf("dnsNames[%d]: expected string, got %T", i, v)
		}
		dnsNames = append(dnsNames, s)
	}
	if err := hostname.CheckCertificate(dnsNames); err != nil {
		return nil, err
	}
	config.DNSNames = dnsNames

	if dur, ok := props["duration"].(string); ok && dur != "" {
		config.Duration = dur
	} else {
		reportFill(&config.BuiltinDefaultLog, "certificate", "duration")
	}
	if renew, ok := props["renewBefore"].(string); ok && renew != "" {
		config.RenewBefore = renew
	} else {
		reportFill(&config.BuiltinDefaultLog, "certificate", "renewBefore")
	}

	if err := parsePrivateKey(props, config); err != nil {
		return nil, err
	}

	return config, nil
}

// parsePrivateKey reads the optional privateKey block into config, validating
// algorithm-specific size constraints so launcher rejects shapes cert-manager
// would later reject. The block and every field are optional; omitted fields
// leave cert-manager's own defaults in place.
func parsePrivateKey(props map[string]any, config *CertificateConfig) error {
	pk, ok := props["privateKey"].(map[string]any)
	if !ok {
		return nil
	}

	if alg, ok := pk["algorithm"].(string); ok && alg != "" {
		if alg != "RSA" && alg != "ECDSA" && alg != "Ed25519" && alg != "MLDSA" {
			return errors.Errorf("privateKey.algorithm %q is invalid (allowed: RSA, ECDSA, Ed25519, MLDSA)", alg)
		}
		config.PKAlgorithm = alg
	}
	if enc, ok := pk["encoding"].(string); ok && enc != "" {
		if enc != "PKCS1" && enc != "PKCS8" {
			return errors.Errorf("privateKey.encoding %q is invalid (allowed: PKCS1, PKCS8)", enc)
		}
		config.PKEncoding = enc
	}
	if rot, ok := pk["rotationPolicy"].(string); ok && rot != "" {
		if rot != "Never" && rot != "Always" {
			return errors.Errorf("privateKey.rotationPolicy %q is invalid (allowed: Never, Always)", rot)
		}
		config.PKRotationPolicy = rot
	}

	if raw, exists := pk["size"]; exists {
		size, err := coerceInt32(raw)
		if err != nil {
			return errors.Errorf("privateKey.size: %w", err)
		}
		if size <= 0 {
			return errors.Errorf("privateKey.size must be positive, got %d", size)
		}
		config.PKSize = int(size)
	}

	if config.PKSize != 0 {
		// A bare size (no algorithm) is ambiguous: cert-manager would default to
		// RSA, where ECDSA sizes are invalid. Require an explicit algorithm.
		if config.PKAlgorithm == "" {
			return errors.New("privateKey.size requires privateKey.algorithm to be set")
		}
		if err := validatePrivateKeySize(config.PKAlgorithm, config.PKSize); err != nil {
			return err
		}
	}

	return nil
}

// validatePrivateKeySize enforces cert-manager's per-algorithm key sizes.
func validatePrivateKeySize(algorithm string, size int) error {
	switch algorithm {
	case "RSA":
		if size != 2048 && size != 4096 && size != 8192 {
			return errors.Errorf("privateKey.size %d is invalid for RSA (allowed: 2048, 4096, 8192)", size)
		}
	case "ECDSA":
		if size != 256 && size != 384 && size != 521 {
			return errors.Errorf("privateKey.size %d is invalid for ECDSA (allowed: 256, 384, 521)", size)
		}
	case "Ed25519":
		return errors.New("privateKey.size must not be set for Ed25519 (key size is fixed)")
	case "MLDSA":
		if size != 44 && size != 65 && size != 87 {
			return errors.Errorf("privateKey.size %d is invalid for MLDSA (allowed: 44, 65, 87)", size)
		}
	}
	return nil
}

// CertificateConfig implements stack.ApplicationConfig for certificate traits.
type CertificateConfig struct {
	SecretName    string
	componentName string
	IssuerName    string
	IssuerKind    string
	DNSNames      []string
	Duration      string
	RenewBefore   string

	// PrivateKey options; zero values leave cert-manager's defaults in place.
	PKAlgorithm      string
	PKSize           int
	PKEncoding       string
	PKRotationPolicy string

	// BuiltinDefaultLog holds the values parseProperties filled
	// (oam.BuiltinDefaultReporter).
	oam.BuiltinDefaultLog
}

// ComponentName returns the OAM component this sub-app belongs to, for resource
// provenance attribution.
func (c *CertificateConfig) ComponentName() string { return c.componentName }

// FluxNamespaceInput names the Secret cert-manager writes beside the
// Certificate, so the Certificate follows its component's Flux object to the
// Flux namespace when that object reads the Secret (a helmrepository's
// certSecretRef). Its issuer is a ClusterIssuer, which serves it there
// unchanged. Satisfies pkg/oam.fluxNamespaceInput.
func (c *CertificateConfig) FluxNamespaceInput() (kind, name string) { return "Secret", c.SecretName }

// ProducesFluxNamespaceInput is true: cert-manager writes the Secret from the
// Certificate the trait creates. Satisfies pkg/oam.fluxNamespaceProducer.
func (c *CertificateConfig) ProducesFluxNamespaceInput() bool { return true }

// ApplyPolicy is a no-op: certificates have no enforceable policy fields.
func (c *CertificateConfig) ApplyPolicy(_ oam.EnvironmentPolicy) error { return nil }

// Generate creates a cert-manager Certificate resource.
func (c *CertificateConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	dur, err := time.ParseDuration(c.Duration)
	if err != nil {
		return nil, errors.Errorf("invalid duration %q: %w", c.Duration, err)
	}
	renewBefore, err := time.ParseDuration(c.RenewBefore)
	if err != nil {
		return nil, errors.Errorf("invalid renewBefore %q: %w", c.RenewBefore, err)
	}

	cert := certmanager.CreateCertificate(c.SecretName, app.Namespace)
	cert.Spec.SecretName = c.SecretName
	cert.Spec.IssuerRef = cmmeta.IssuerReference{
		Name: c.IssuerName,
		Kind: c.IssuerKind,
	}
	for _, dns := range c.DNSNames {
		certmanager.AddCertificateDNSName(cert, dns)
	}
	certmanager.SetCertificateDuration(cert, &metav1.Duration{Duration: dur})
	certmanager.SetCertificateRenewBefore(cert, &metav1.Duration{Duration: renewBefore})

	// Only populate the privateKey sub-fields the user authored so cert-manager
	// defaults the rest.
	if c.PKAlgorithm != "" || c.PKSize != 0 || c.PKEncoding != "" || c.PKRotationPolicy != "" {
		cert.Spec.PrivateKey = &certv1.CertificatePrivateKey{
			Algorithm:      certv1.PrivateKeyAlgorithm(c.PKAlgorithm),
			Size:           c.PKSize,
			Encoding:       certv1.PrivateKeyEncoding(c.PKEncoding),
			RotationPolicy: certv1.PrivateKeyRotationPolicy(c.PKRotationPolicy),
		}
	}

	obj := client.Object(cert)
	return []*client.Object{&obj}, nil
}
