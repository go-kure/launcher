package components

import (
	"net"
	"net/mail"
	"net/url"
	"strings"
	"unicode"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/go-kure/kure/pkg/kubernetes/certmanager"
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
)

// CertificateHandler handles OAM certificate components: the kind-named
// projection of a cert-manager.io/v1 Certificate (go-kure/launcher#790).
//
// Its properties are exactly the top-level fields of certv1.CertificateSpec,
// under their json names, decoded strictly (decodeKindSpec). It emits the
// Certificate, named after the component unless `objectName` names it, in the
// build namespace, and nothing else: cert-manager creates the Secret
// `secretName` names. `issuerRef` is the author's: launcher points it at no
// component and does not check that the issuer exists. The `certificate` trait
// is the Certificate launcher derives for a workload; this kind is the authored
// object. TestCoreKindSchemas_CoverSpec keeps the published key set equal to
// the upstream json tags.
type CertificateHandler struct{}

// CanHandle returns true for the certificate component type.
func (h *CertificateHandler) CanHandle(componentType string) bool {
	return componentType == "certificate"
}

// PropertySchema declares every top-level certv1.CertificateSpec field by its
// json name. Below each are the fields of its type (withAPIDepth); the objects
// stay open, and an unknown key is left to the strict decode.
func (h *CertificateHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("certificate", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *CertificateHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("certificate", publishNestedRequired("certificate", h.declaredSchema()))
}

// declaredSchema is PropertySchema before publishNestedRequired.
func (h *CertificateHandler) declaredSchema() map[string]oam.PropertySchema {
	const spec = "Certificate spec."
	const decoded = " Decoded strictly into cert-manager's API type: see "
	names := func(what string) *oam.PropertySchema {
		return &oam.PropertySchema{Type: oam.PropertyTypeString, Description: what}
	}
	return oam.DeclareBounds(map[string]oam.PropertySchema{
		"subject": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "subject: the requested X.509 subject attributes other than the common name: organizations, countries, organizationalUnits, localities, provinces, streetAddresses, postalCodes, serialNumber. With literalSubject, set none of them." + decoded + "X509Subject in its API reference.",
		},
		"literalSubject": {
			Type:        oam.PropertyTypeString,
			Description: spec + "literalSubject: the requested X.509 subject as an LDAP distinguished name, which fixes the order of its attributes (\"CN=foo,DC=corp,DC=example,DC=com\"). Not together with commonName or an attribute under subject.",
		},
		"commonName": {
			Type:        oam.PropertyTypeString,
			Description: spec + "commonName: the requested common name of the subject, of at most 64 bytes. A TLS client ignores it when a subject alternative name is set. Not together with literalSubject.",
		},
		"duration": {
			Type:        oam.PropertyTypeString,
			Description: spec + "duration: the requested lifetime of the certificate, as a Go duration (\"2160h\"), at least 1h; the issuer may ignore it. Unset, cert-manager requests 90 days. The object carries it in Go's own spelling (2160h0m0s).",
		},
		"renewBefore": {
			Type:        oam.PropertyTypeString,
			Description: spec + "renewBefore: how long before the issued certificate expires cert-manager renews it, as a Go duration (\"360h\"), at least 5m. Unset, a third of the certificate's lifetime. Not together with renewBeforePercentage. The object carries it in Go's own spelling.",
		},
		"renewBeforePercentage": {
			Type:        oam.PropertyTypeInteger,
			Description: spec + "renewBeforePercentage: renewBefore as a percentage of the issued certificate's lifetime that remains when it is renewed, between 1 and 99. Not together with renewBefore.",
		},
		"renewal": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "renewal: how the certificate is renewed: policy (RenewBefore or Disabled) and windows, each with a cron expression and a windowDuration, both required, and a timezone." + decoded + "CertificateRenewal in its API reference.",
		},
		"dnsNames": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "dnsNames: the requested DNS subject alternative names.",
			Items:       names("One DNS name."),
		},
		"ipAddresses": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "ipAddresses: the requested IP address subject alternative names.",
			Items:       names("One IP address."),
		},
		"uris": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "uris: the requested URI subject alternative names.",
			Items:       names("One URI."),
		},
		"otherNames": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "otherNames: the requested otherName subject alternative names, of a UTF-8 string type.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One otherName: oid (the object identifier, as a dotted string) and utf8Value." + decoded + "OtherName in its API reference.",
			},
		},
		"emailAddresses": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "emailAddresses: the requested email subject alternative names.",
			Items:       names("One email address."),
		},
		"secretName": {
			Type: oam.PropertyTypeString, Required: true,
			Description: "Required. " + spec + "secretName: the name of the Secret, in the Certificate's namespace, that cert-manager creates and keeps the private key and the signed certificate in.",
		},
		"secretTemplate": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "secretTemplate: the annotations and labels copied to the Certificate's Secret." + decoded + "CertificateSecretTemplate in its API reference.",
		},
		"keystores": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "keystores: the keystores written into the Certificate's Secret beside the PEM files: jks and pkcs12, each with create (required) and the password that encrypts it, as passwordSecretRef (the key of a Secret) or as password (the password itself, in the object). A password is refused under an EnvironmentPolicy that forbids explicit secrets." + decoded + "CertificateKeystores in its API reference.",
		},
		"issuerRef": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true, Required: true,
			Description: "Required. " + spec + "issuerRef: the issuer that signs the certificate: name (required), kind (Issuer, the default, or ClusterIssuer) and group (cert-manager.io by default). An Issuer is one of the Certificate's namespace." + decoded + "IssuerReference in its API reference.",
		},
		"isCA": {
			Type:        oam.PropertyTypeBoolean,
			Description: spec + "isCA: whether the certificate is requested as a certificate authority; true adds the `cert sign` usage. The issuer may ignore it.",
		},
		"usages": withEnum(oam.PropertySchema{
			Type:        oam.PropertyTypeArray,
			Description: spec + "usages: the requested key usages and extended key usages. Unset, cert-manager requests `digital signature` and `key encipherment` for an RSA key and `digital signature` for an ECDSA, Ed25519 or MLDSA key; isCA adds `cert sign`.",
			Items:       names("One usage, as cert-manager names it (\"server auth\", \"client auth\", \"digital signature\")."),
		}, certificateUsages...),
		"privateKey": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "privateKey: the private key's options: algorithm (RSA, ECDSA, Ed25519 or MLDSA), size, encoding (PKCS1 or PKCS8) and rotationPolicy (Always, the default since cert-manager v1.18, or Never). MLDSA needs the MLDSAPrivateKeys feature gate (alpha, off by default); its size is 44, 65 or 87." + decoded + "CertificatePrivateKey in its API reference.",
		},
		"signatureAlgorithm": withEnum(oam.PropertySchema{
			Type:        oam.PropertyTypeString,
			Description: spec + "signatureAlgorithm: the signature algorithm to request, one that fits the key: SHA256WithRSA, SHA384WithRSA, SHA512WithRSA, ECDSAWithSHA256, ECDSAWithSHA384, ECDSAWithSHA512 or PureEd25519. Left unset for an MLDSA key.",
		}, orEmpty(certificateSignatureAlgorithms)...),
		"encodeUsagesInRequest": {
			Type:        oam.PropertyTypeBoolean,
			Description: spec + "encodeUsagesInRequest: whether the key usage extensions are written into the signing request. Unset, true; false is for an issuer that does not accept them.",
		},
		"revisionHistoryLimit": {
			Type:        oam.PropertyTypeInteger,
			Description: spec + "revisionHistoryLimit: how many of the Certificate's CertificateRequests are kept, at least 1. Unset, 1.",
		},
		"additionalOutputFormats": {
			Type:        oam.PropertyTypeArray,
			Description: spec + "additionalOutputFormats: the extra formats of the key and the certificate chain written into the Certificate's Secret.",
			Items: &oam.PropertySchema{
				Type: oam.PropertyTypeObject, AdditionalProperties: true,
				Description: "One format: type (required), DER or CombinedPEM." + decoded + "CertificateAdditionalOutputFormat in its API reference.",
			},
		},
		"nameConstraints": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: spec + "nameConstraints: the X.509 name constraints of a CA certificate: critical, permitted and excluded, each with dnsDomains, ipRanges, emailAddresses and uriDomains. An alpha feature, behind cert-manager's NameConstraints feature gate." + decoded + "NameConstraints in its API reference.",
		},
	}, map[string][]oam.RefusalClass{"keystores": {oam.RefusalExplicitSecret}})
}

// certificateKind is the certificate kind: see policyHeldKind. The API requires
// `secretName` and `issuerRef` with its `name`, and of what is authored below
// them the fields its generated required list holds (kind_required.go,
// certificateRequiredText); the type would write each one
// empty. Of a renewal window it requires `cron` and `windowDuration`, which
// the type leaves out when they are empty, so that the object would show the
// omission: validate refuses a window without either, and the names
// checkCertificateNames refuses (go-kure/launcher#2131). The rest of the API's
// value rules and of cert-manager's webhook are left to them
// (certmanager_common.go). The policy reaches a keystore password written into
// the object (enforceCertificatePolicy).
var certificateKind = &policyHeldKind[certv1.CertificateSpec]{
	policyFreeKind: policyFreeKind[certv1.CertificateSpec]{
		upstream: "cert-manager.io/v1 CertificateSpec",
		required: generatedKindRequired("certificate"),
		validate: func(spec *certv1.CertificateSpec) error {
			if err := checkCertificateNames(spec); err != nil {
				return err
			}
			if spec.Renewal == nil {
				return nil
			}
			for i, window := range spec.Renewal.Windows {
				switch {
				case window.WindowDuration == nil:
					return errors.Errorf("renewal.windows[%d].windowDuration: required (how long the window stays open from each moment the cron expression names, such as 2h)", i)
				case window.Cron == "":
					return errors.Errorf("renewal.windows[%d].cron: required (the cron expression of the moments the window opens)", i)
				}
			}
			return nil
		},
		build: func(name, namespace string, spec *certv1.CertificateSpec) client.Object {
			cert := certmanager.CreateCertificate(name, namespace)
			spec.DeepCopyInto(&cert.Spec)
			return cert
		},
		// cert-manager writes the issued certificate to the Secret secretName
		// names, in the Certificate's namespace.
		made: func(_ string, spec *certv1.CertificateSpec) (kind, name string, ok bool) {
			return "Secret", spec.SecretName, spec.SecretName != ""
		},
	},
	enforce: enforceCertificatePolicy,
}

// checkCertificateNames refuses a name that cert-manager's webhook refuses or
// that no certificate can carry (go-kure/launcher#2131). It reads nothing inside
// literalSubject, so a certificate that sets one is not held to the length of a
// common name or to having a name. No refusal prints a value, and no parser's
// error is wrapped, since it quotes its input.
func checkCertificateNames(spec *certv1.CertificateSpec) error {
	if err := hostname.CheckCertificate(spec.DNSNames); err != nil {
		return err
	}
	switch s := spec.Subject; {
	case spec.LiteralSubject != "" && spec.CommonName != "":
		return errors.New("commonName: not together with literalSubject, which holds the whole subject: write it as CN= there")
	case spec.LiteralSubject != "" && s != nil && (len(s.Organizations) > 0 || len(s.Countries) > 0 ||
		len(s.OrganizationalUnits) > 0 || len(s.Localities) > 0 || len(s.Provinces) > 0 ||
		len(s.StreetAddresses) > 0 || len(s.PostalCodes) > 0 || s.SerialNumber != ""):
		return errors.New("subject: not together with literalSubject, which holds the whole subject: write its attributes there")
	// The webhook counts bytes, not characters.
	case len(spec.CommonName) > 64:
		return errors.New("commonName: longer than 64 bytes: write a shorter one, or leave it out and list the host name under `dnsNames`")
	case spec.LiteralSubject == "" && spec.CommonName == "" && len(spec.DNSNames) == 0 && len(spec.URIs) == 0 &&
		len(spec.EmailAddresses) == 0 && len(spec.IPAddresses) == 0 && len(spec.OtherNames) == 0:
		return errors.New("no name in the certificate: set at least one of `dnsNames`, `commonName`, `ipAddresses`, `uris`, `emailAddresses`, `otherNames` or `literalSubject`")
	}
	first := map[string]int{}
	for i, address := range spec.IPAddresses {
		ip := net.ParseIP(address)
		if ip == nil {
			return errors.Errorf("ipAddresses[%d]: not an IP address: write an IPv4 or IPv6 address alone, without a port, a prefix length or a zone", i)
		}
		if j, ok := first[ip.String()]; ok {
			return errors.Errorf("ipAddresses[%d]: the same address as ipAddresses[%d]; keep one", i, j)
		}
		first[ip.String()] = i
	}
	// A certificate carries an e-mail address and a URI in ASCII.
	for i, address := range spec.EmailAddresses {
		if parsed, err := mail.ParseAddress(address); err != nil || parsed.Address != address || !isASCII(address) {
			return errors.Errorf("emailAddresses[%d]: not an e-mail address alone: write name@domain, without a display name or angle brackets, in ASCII", i)
		}
	}
	for i, uri := range spec.URIs {
		if _, err := url.Parse(uri); err != nil || !isASCII(uri) {
			return errors.Errorf("uris[%d]: not a URI: write one such as spiffe://cluster.local/ns/shop/sa/web, in ASCII with other characters percent-encoded", i)
		}
	}
	for i, other := range spec.OtherNames {
		switch {
		case other.OID == "":
			return errors.Errorf("otherNames[%d].oid: required (the object identifier, as a dotted string)", i)
		case other.UTF8Value == "":
			return errors.Errorf("otherNames[%d].utf8Value: required", i)
		}
	}
	return nil
}

func isASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r > unicode.MaxASCII }) < 0
}

// ToApplicationConfig decodes an OAM certificate component into its config.
// The object takes the namespace of the application it is generated in.
func (h *CertificateHandler) ToApplicationConfig(component *oam.Component, _ string) (stack.ApplicationConfig, error) {
	return certificateKind.config(component)
}
