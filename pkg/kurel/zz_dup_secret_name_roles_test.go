package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// namingSecretTraits are web's expose trait, whose ingress rendering manages
// TLS under withManagedTLS, and an external-secret trait whose produced Secret
// web's Deployment reads through envFrom and a secret volume.
const namingSecretTraits = `        - type: expose
          properties:
            hostnames: [shop.example.com]
        - type: external-secret
          properties:
            secretName: web-creds
            secretStoreRef:
              name: vault
            envFrom: true
            mountPath: /secrets
            data:
              - secretKey: DB_PASSWORD
                remoteRef:
                  key: prod/web/db
`

// withManagedTLS gives ctx the expose capability of an ingress controller with
// a cert-manager cluster issuer, so the expose trait manages its Ingress's TLS,
// and the certificate capability's issuer.
func withManagedTLS(ctx oam.TransformContext) oam.TransformContext {
	ctx.Capabilities = map[string]oam.CapabilityBinding{
		"expose": {Rendering: map[string]any{
			"controllerType":           "ingress",
			"ingressClassName":         "nginx",
			"certManagerClusterIssuer": "letsencrypt",
		}},
		"certificate": {Rendering: map[string]any{
			"issuerRef": map[string]any{"name": "letsencrypt"},
		}},
	}
	return ctx
}
