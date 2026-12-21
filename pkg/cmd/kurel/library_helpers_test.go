package kurel

import (
	"fmt"

	"github.com/go-kure/launcher/pkg/oam"
)

// hookComponent is a component named name of componentType (helmtemplate, or
// helm, which extra then switches to delivery: template) on the chart at url.
// extra is appended to its properties, one "        key: value\n" line each.
func hookComponent(name, componentType, url, extra string) string {
	return fmt.Sprintf(`    - name: %s
      type: %s
      properties:
        chart: testchart
        version: "0.1.0"
        source:
          url: %s
%s`, name, componentType, url, extra)
}

// hookApp is a document named application holding components, and tail after
// them (policies).
func hookApp(application, components, tail string) string {
	return fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: %s
  namespace: default
spec:
  components:
%s%s`, application, components, tail)
}

// fluxObjectKeyPrefix is the prefix of the keys kustomize-controller reads on
// an object, written out literally. kurel's output carries none for the
// prune-protection and force-replace traits: they set a delivery intent on the
// application, which kurel's flat output has no place for
// (go-kure/launcher#782).
const fluxObjectKeyPrefix = "kustomize.toolkit.fluxcd.io/"

// registryPolicy is NoopPolicy with a registry allowlist.
type registryPolicy struct {
	*oam.NoopPolicy
	registries []string
}

func (p registryPolicy) AllowedRegistries() []string { return p.registries }

// noExplicitSecrets is NoopPolicy forbidding explicit secrets.
type noExplicitSecrets struct{ *oam.NoopPolicy }

func (noExplicitSecrets) AllowExplicitSecrets() bool { return false }

// builtinCapPolicy is a Policy whose capability lists are set per test.
type builtinCapPolicy struct {
	oam.NoopPolicy
	forbidden, allowed, required []string
}

func (p *builtinCapPolicy) ForbiddenCapabilities() []string { return p.forbidden }

func (p *builtinCapPolicy) AllowedCapabilities() []string { return p.allowed }

func (p *builtinCapPolicy) RequiredCapabilities() []string { return p.required }
