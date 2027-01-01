package components

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/kubernetes"
	"github.com/go-kure/kure/pkg/manifest"
	"github.com/go-kure/kure/pkg/stack/helm"
	"github.com/go-kure/kure/pkg/stack/layout"
	chartutil "helm.sh/helm/v4/pkg/chart/v2/util"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	yamlutil "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/addrcheck"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file is the one implementation of client-side Helm chart rendering and
// of the Helm hook-group layout partition, run by HelmTemplateConfig (the
// kind-named helmtemplate terminal). It embeds chartRender, which renders once
// and caches the hook groups, and hands it its renderer, its chart source and
// the component type a render failure is prefixed with (a failure to parse the
// rendered output is not prefixed; see chartRender.render).

// renderChartFunc is the chart renderer: kure's helm.RenderChart, or a stub
// injected by a test. Variadic opts matches kure's RenderChart signature (kure
// v0.2.0-beta.10+, helm.RenderOption) so that helm.RenderChart itself
// satisfies it without a wrapper; chartRender.render passes the release
// identity through it (chartSource.renderOptions).
type renderChartFunc = func(chartURL, version string, values map[string]any, opts ...helm.RenderOption) ([]byte, error)

// chartSource is what one client-side render fetches: an inline chart source
// whose Kind inlineChartSourceKind has already resolved and checked against
// URL's scheme, the chart name within a HelmRepository, the chart version, the
// values tree handed to the render as-is, the sensitive values merged over it
// for the render (mergeSecretValues; the two share no path), the namespace the
// render uses as .Release.Namespace (empty leaves kure's default, "default"),
// the release name it uses as .Release.Name, which templateReleaseName has
// already resolved and checked (empty leaves kure's default, "release"), and
// the scope the document states for a rendered kind, which the namespace stamp
// reads (stampRenderedNamespaces). Content is the caller's source of chart
// bytes, from the policy; nil means every chart is fetched (ApplyPolicy sets it).
// InternalHosts is the policy's InternalSourcePolicy list (ApplyPolicy sets it):
// the hosts the render may reach although they resolve to a non-public address,
// and may fetch from over plain http://. Empty means none, whatever the policy.
type chartSource struct {
	URL            string
	Kind           string // "HelmRepository" or "OCIRepository"
	Chart          string
	Version        string
	Values         map[string]any
	SecretValues   map[string]any
	Namespace      string
	ReleaseName    string
	ScopeOverrides map[schema.GroupVersionKind]manifest.ScopeResult
	Content        oam.ContentSource
	InternalHosts  []string
	// HookEvents is HelmTemplateConfig.HookPhases as a set (keptHookEvents): nil
	// keeps today's hooks, else parseChartManifests keeps only these events'.
	HookEvents map[string]bool
	// Cancellation is the context the config was given (oam.CancellationBound);
	// nil for none.
	Cancellation context.Context
	// KubeVersion is HelmTemplateConfig.KubeVersion: "" renders for the release
	// Helm assumes.
	KubeVersion string
}

// renderOptions turns the release name and the namespace into kure render
// options, each when set. The namespace only sets .Release.Namespace: kure
// stamps no metadata.namespace, so a chart that omits it still renders
// namespace-less objects. chartRender.render stamps those afterwards
// (stampRenderedNamespaces). A content source, when the policy carries one, is
// handed to kure as it is (chartContent): the render serves a chart from it
// instead of the network and hands it each chart it fetched.
//
// Two checks are always set, whatever the policy holds (go-kure/launcher#1994).
// The address check refuses a connection to a non-public address at dial time,
// for every request of the render: the index, the archive the index names, the
// registry and their redirects. The URL check refuses a plain http:// request,
// the archive an https:// index names included, so a chart cannot be fetched
// over a connection that can be read or changed on the way. A host in
// InternalHosts passes both. A refusal is a chartRefusal, a RefusalRegistry
// policy refusal that holds the reason and nothing kure adds: the address the
// host resolved to stays out of it. It names the host only when that is the host
// and port of the author's own chart url (chartSource.URL, isAuthorAuthority); any
// other authority, an archive an index names, a redirect or a registry hop, is the
// server's, and it can carry what the server was sent, so that refusal reads
// "chart fetch refused: <reason>".
//
// s.Cancellation, when set, stops the render as helm.WithContext does: between
// its steps and during the pull of an OCI chart, not during an HTTP repository
// download (of an OCI archive its index names too) or the rendering of a
// template.
func (s chartSource) renderOptions() []helm.RenderOption {
	opts := []helm.RenderOption{
		helm.WithAddressCheck(s.checkAddress),
		helm.WithURLCheck(s.checkURL),
	}
	if s.Cancellation != nil {
		opts = append(opts, helm.WithContext(s.Cancellation))
	}
	if s.ReleaseName != "" {
		opts = append(opts, helm.WithReleaseName(s.ReleaseName))
	}
	if s.Namespace != "" {
		opts = append(opts, helm.WithNamespace(s.Namespace))
	}
	// Unset, kure renders for Helm's default release and judges no constraint.
	if s.KubeVersion != "" {
		opts = append(opts, helm.WithKubeVersion(s.KubeVersion))
	}
	if s.Content != nil {
		opts = append(opts, helm.WithContentSource(chartContent{src: s.Content}))
	}
	return opts
}

// checkAddress is the render's address check (helm.WithAddressCheck): the dial of
// host to addr is refused when addr is not public and host is not one of
// InternalHosts. The refusal names host only when host and the port dialled are
// the author's own (isAuthorAuthority), and never the address.
func (s chartSource) checkAddress(host string, addr netip.AddrPort) error {
	if err := addrcheck.Check(host, addr.Addr(), s.InternalHosts); err != nil {
		if s.isAuthorAuthority(host, int(addr.Port())) {
			return newChartRefusal(fmt.Sprintf("connection to host %s refused: %s", shownDialHost(host), err))
		}
		return newChartRefusal(fmt.Sprintf("chart fetch refused: %s", err))
	}
	return nil
}

// checkURL is the render's URL check (helm.WithURLCheck): a plain http:// request
// to u is refused unless its host is one of InternalHosts. The refusal names the
// authority as u writes it only when its host and effective port are the author's
// own (isAuthorAuthority).
func (s chartSource) checkURL(u *url.URL) error {
	if err := addrcheck.CheckURL(u, s.InternalHosts); err != nil {
		if port, ok := effectivePort(u); ok && s.isAuthorAuthority(u.Hostname(), port) {
			return newChartRefusal(fmt.Sprintf("request to host %s refused: %s", shownHostPort(u.Host), err))
		}
		return newChartRefusal(fmt.Sprintf("chart fetch refused: %s", err))
	}
	return nil
}

// isAuthorAuthority reports whether hostname and port, a request's host name and
// the port it reaches, are the host and port of the author's own chart url
// (s.URL, the repository or oci:// url the document wrote): the one authority of a
// chart fetch that is not the server's to choose. It is the one test of every
// refusal that names a host, so another port on the author's host name is the
// server's choice there too, whether or not the refusal shows the port. Ports
// compare as numbers, and a port the url does not write is its scheme's default
// (effectivePort).
func (s chartSource) isAuthorAuthority(hostname string, port int) bool {
	u, err := url.Parse(s.URL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	authorPort, ok := effectivePort(u)
	return ok && authorPort == port && strings.EqualFold(u.Hostname(), hostname)
}

// effectivePort is the port u reaches as a number: the one it writes, even with
// leading zeros (https://host:00443 reaches 443), else its scheme's default, 80 for
// http and 443 for https and oci://, which names a registry reached over https.
// ok is false for a port that is not a number in 1 to 65535.
func effectivePort(u *url.URL) (port int, ok bool) {
	written := u.Port()
	if written == "" {
		if u.Scheme == "http" {
			return 80, true
		}
		return 443, true
	}
	n, err := strconv.Atoi(written)
	return n, err == nil && n >= 1 && n <= 65535
}

// chartRefusal is the refusal of the chart render's own address or URL check
// (renderOptions): a RefusalRegistry policy refusal that errors.As reaches as
// *oam.PolicyRefusal, and that renderChartGroups returns in place of kure's
// error around it. That error prints the resolved address and port and the
// host as the render named it; this one holds only the author's own host, passed
// through displayHost, and the reason, so it is safe to show, to return as it is
// where a sensitive value is merged in, and to read for its class.
type chartRefusal struct{ refusal error }

func newChartRefusal(message string) error {
	return &chartRefusal{refusal: oam.NewPolicyRefusal(oam.RefusalRegistry, message)}
}

func (e *chartRefusal) Error() string { return e.refusal.Error() }

func (e *chartRefusal) Unwrap() error { return e.refusal }

// shownHostPort renders a url's host, port included, for a refusal, through
// displayHost, or "(not shown)" when it is not a plain host name or address.
func shownHostPort(hostPort string) string {
	if shown, _ := displayHost(hostPort); shown != "" {
		return shown
	}
	return "(not shown)"
}

// validHelmReleaseName reports whether name is a release name Helm accepts,
// by Helm's own rule (chartutil.ValidateReleaseName): a DNS-1123 subdomain of
// at most 53 characters. kure's render checks nothing, so a name Helm would
// refuse to install under would otherwise render.
func validHelmReleaseName(name string) bool {
	return chartutil.ValidateReleaseName(name) == nil
}

// helmReleaseNameRule completes a refused release name's message, in place of
// Helm's, which quotes its regular expression.
const helmReleaseNameRule = "must be a DNS-1123 subdomain of at most 53 characters, as a Helm release name is"

// templateReleaseName resolves the release name of a client-side render:
// releaseName when set, else the default every Helm release of the component
// gets (defaultHelmReleaseName), so a chart renders under the same name under
// either delivery of the helm rule. An authored name is never shortened; it
// must be a valid Helm release name (validHelmReleaseName). Every error is
// prefixed with owner, the component type.
func templateReleaseName(owner, releaseName, componentName string) (string, error) {
	if releaseName != "" {
		if !validHelmReleaseName(releaseName) {
			return "", errors.Errorf("%s: releaseName %q %s", owner, releaseName, helmReleaseNameRule)
		}
		return releaseName, nil
	}
	return defaultHelmReleaseName(owner, componentName)
}

// defaultHelmReleaseName is the release name of a Helm release whose component
// authors none, under either delivery (go-kure/launcher#785): the component
// name, shortened above 53 characters as Flux helm-controller shortens a
// release name (oam.ShortenName at oam.ShortenLimitHelmRelease). The helmrelease
// terminal writes it to spec.releaseName and the helmtemplate terminal renders
// under it, so a chart is released under one name whatever delivers it. It must
// be a valid Helm release name (validHelmReleaseName); one that is not (Flux's
// shortening can cut a dotted name just after a '.', leaving a label that
// starts with '-') is refused with the remedy to set releaseName. So is an
// empty component name, which only a config built directly can have: there is
// nothing to derive a default from. The error is prefixed with owner, the
// component type.
func defaultHelmReleaseName(owner, componentName string) (string, error) {
	if componentName == "" {
		return "", errors.Errorf("%s: no release name: releaseName is unset and the component has no name to derive it from; set releaseName or the component name", owner)
	}
	name := oam.ShortenName(componentName, oam.ShortenLimitHelmRelease)
	if !validHelmReleaseName(name) {
		return "", errors.Errorf("%s: the default release name %q, derived from the component name %q as Flux derives a HelmRelease's, %s; set releaseName", owner, name, componentName, helmReleaseNameRule)
	}
	return name, nil
}

// chartURL is the location handed to the renderer: a HelmRepository's base URL
// joined with the chart name, or an OCIRepository's URL unchanged.
func (s chartSource) chartURL() string {
	if s.Kind == "OCIRepository" {
		return s.URL // OCI URL already embeds the chart path
	}
	return strings.TrimRight(s.URL, "/") + "/" + s.Chart
}

// inlineChartSourceKind resolves an inline chart source's kind and checks it
// against the URL's scheme, shared by the helm rule and the helmtemplate
// terminal so both enforce one set. An empty kind is
// inferred from the scheme: oci:// is OCIRepository, anything else
// HelmRepository. A HelmRepository needs an http:// or https:// URL and a chart
// name; an OCIRepository needs an oci:// URL. A URL carrying a user or password
// is refused (refuseURLUserinfo), with the client-side render's remedy; the
// helm rule's flux delivery checks it first, with its own. Every error is
// prefixed with owner, the component type.
func inlineChartSourceKind(owner, url, kind, chart string) (string, error) {
	if err := refuseURLUserinfo(owner, url, templateUserinfoRemedy); err != nil {
		return "", err
	}
	if kind == "" {
		if strings.HasPrefix(url, "oci://") {
			kind = "OCIRepository"
		} else {
			kind = "HelmRepository"
		}
	}

	switch kind {
	case "HelmRepository":
		if strings.HasPrefix(url, "oci://") {
			return "", errors.Errorf("%s: source.kind HelmRepository is incompatible with oci:// URL", owner)
		}
		if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
			return "", errors.Errorf("%s: HelmRepository source.url must start with https:// or http://", owner)
		}
		if chart == "" {
			return "", errors.Errorf("%s: source.kind HelmRepository requires chart to be specified", owner)
		}
	case "OCIRepository":
		if !strings.HasPrefix(url, "oci://") {
			return "", errors.Errorf("%s: source.kind OCIRepository requires an oci:// URL", owner)
		}
	default:
		return "", errors.Errorf("%s: source.kind %q is not valid for inline source; must be HelmRepository or OCIRepository", owner, kind)
	}
	return kind, nil
}

// templateUserinfoRemedy completes refuseURLUserinfo's message for a chart
// rendered client-side, whose render options carry no credentials.
const templateUserinfoRemedy = "; a client-side render takes no credentials"

// refuseURLUserinfo refuses an inline chart source URL that carries a user or
// password (https://user:token@host, oci://user@registry/chart): every path
// copies the URL verbatim, into a generated source or the rendered component,
// so the credential would land in plain text in the build output. remedy
// completes the message. No message names the URL, and an unparsable one is
// refused without url.Parse's error, whose text repeats the whole URL.
func refuseURLUserinfo(owner, rawURL, remedy string) error {
	return refuseFieldUserinfo(owner, "source.url", rawURL, remedy)
}

// refuseFieldUserinfo is refuseURLUserinfo for the URL of the named field: a
// kind whose object carries a URL verbatim refuses a user or password in it by
// the same rule and in the same words.
func refuseFieldUserinfo(owner, field, rawURL, remedy string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.Errorf("%s: %s is not a valid URL", owner, field)
	}
	if u.User != nil {
		return errors.Errorf("%s: %s must not carry a user or password%s", owner, field, remedy)
	}
	return nil
}

// refuseHostedFieldUserinfo is refuseFieldUserinfo for a field whose API
// pattern takes only a URL with a scheme and a host (`http://`, `oci://`). A
// value with no host that holds an `@` is refused too: `bot:pw@host` parses as
// an opaque URL of scheme `bot` and `bot@host` as a path, neither with a user,
// and the object would carry it in plain text before the API server refused
// the pattern. The refusal does not name the value.
func refuseHostedFieldUserinfo(owner, field, rawURL, remedy string) error {
	if err := refuseFieldUserinfo(owner, field, rawURL, remedy); err != nil {
		return err
	}
	if u, _ := url.Parse(rawURL); u.Host == "" && strings.Contains(rawURL, "@") {
		return errors.Errorf("%s: %s holds an @ and is no URL with a host, so a user or password in it cannot be ruled out%s", owner, field, remedy)
	}
	return nil
}

// refuseSSHFieldPassword is refuseHostedFieldUserinfo for an ssh:// URL, whose
// user is the SSH login and no credential: Flux's Git client takes that login
// from the URL alone (fluxcd/pkg/git NewAuthOptions reads no Secret username
// over SSH, and falls back to `git`), so a bare user is admitted and only a
// password is refused. A value with no host that holds an `@` is refused as
// refuseHostedFieldUserinfo refuses it. The refusal does not name the value.
func refuseSSHFieldPassword(owner, field, rawURL, remedy string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return errors.Errorf("%s: %s is not a valid URL", owner, field)
	}
	if _, set := u.User.Password(); set {
		return errors.Errorf("%s: %s must not carry a password%s", owner, field, remedy)
	}
	if u.Host == "" && strings.Contains(rawURL, "@") {
		return errors.Errorf("%s: %s holds an @ and is no URL with a host, so a password in it cannot be ruled out%s", owner, field, remedy)
	}
	return nil
}

// chartRender is a chart's client-side render, cached and split by Helm hook
// phase and weight. HelmTemplateConfig embeds it and declares its own
// AugmentLayout; chartRender must never gain one, since kure's layout walker
// type-asserts layout.LayoutAugmenter by presence and the method would be
// promoted onto every embedder, augmenter or not.
type chartRender struct {
	// hookGroups caches the rendered chart's manifests, split by Helm hook phase
	// and weight (via helm.SplitByHookWeight). Populated by render on first
	// call; nil until then. Not goroutine-safe — concurrent Generate/AugmentLayout
	// calls on the same config race on rendered/hookGroups (an identical cache in
	// a downstream consumer's analogous handler isn't goroutine-safe either).
	//
	// These objects are the render as ApplyPolicy checked it and are never
	// handed out: objects returns copies.
	hookGroups []helm.HookGroup
	// rendered reports whether render has already populated hookGroups, so that
	// ApplyPolicy, Generate and AugmentLayout (the transform's and kure's layout
	// walker's call order) render the chart over the network exactly once.
	rendered bool
	// emitted is the copy of hookGroups the last objects call handed out, group
	// by group; nil until then. partition builds the child layouts from it, so
	// they hold the very objects Generate returned, with whatever a trait
	// decorator did to them.
	emitted []helm.HookGroup
}

// render renders src client-side via renderFn on first call (a nil renderFn
// means helm.RenderChart), parses the result into Helm-hook-partitioned groups
// via parseChartManifests, and caches them in hookGroups. Subsequent calls are
// no-ops — rendered guards re-render — so a config used through both Generate
// (which flattens hookGroups into its returned union, objects) and
// AugmentLayout (partition, which repartitions the same groups into child
// layouts) — kure's layout walker's usual call order — renders the chart over
// the network exactly once. A render failure is reported as
// `<componentType> "<name>": rendering chart`. A failure to parse the rendered
// output (parseChartManifests) is returned as is, with no component type or
// name, under either caller.
//
// The render uses src's release identity (chartSource.renderOptions), which
// each caller decides. A namespaced object the chart rendered without
// metadata.namespace is then given src.Namespace (stampRenderedNamespaces), so
// the cached groups — what ApplyPolicy checks and what objects and partition
// hand out — already carry it. A scope override the rendered objects contradict
// is refused there, as `<componentType> "<name>": object <kind> "<name>": …`,
// and nothing is cached.
//
// With src.SecretValues set, the chart is rendered with them merged over
// src.Values, and neither render failure above is reported as it came: a
// template error can quote the value it failed on, and a parse error the
// rendered text around it. secretRenderFailure reports what can be said
// without them. Four failures are returned as they came, with or without them: a
// refusal by the render's own address or URL check (chartRefusal), which holds
// a host and a class, a failed fetch (fetchError), a fixed sentence and a class,
// a render the caller stopped (stoppedRender), which holds
// the context's error and at most a fixed sentence, and a chart whose
// kubeVersion does not fit (helm.KubeVersionError), which holds the constraint
// and the release; none holds a value. A refusal of a contradicted scope override, which names the
// object, and one by the checks each rendered object is held to
// (checkRenderedObjects) are each withheld unless the render without them
// (renderWithoutSecretValues) gets the same one.
func (r *chartRender) render(renderFn renderChartFunc, componentType, name string, src chartSource) error {
	if r.rendered {
		return nil
	}
	groups, err := renderChartGroups(renderFn, componentType, name, src, mergeSecretValues(src.Values, src.SecretValues))
	if err != nil {
		// A refusal by the render's own checks holds a host and a class and
		// nothing the chart wrote, so it is returned as it is: a second render
		// to diagnose it could be answered differently and lose it.
		// So is a failed fetch, a fixed sentence that holds no value, which a
		// second render would only download again.
		// So is a render the caller stopped: what renderChartGroups says of
		// it holds nothing of the chart, and a second render would not run.
		var refusal *chartRefusal
		// A kubeVersion refusal holds the chart's constraint and the stated
		// version, and no value reaches either.
		var version *helm.KubeVersionError
		var fetch *fetchError
		if len(src.SecretValues) > 0 && !errors.As(err, &refusal) && !errors.As(err, &version) && !errors.As(err, &fetch) && !stoppedByCaller(src, err) {
			return secretRenderFailure(renderFn, componentType, name, src, err)
		}
		return err
	}
	if err := stampRenderedNamespaces(src.Namespace, src.ScopeOverrides, groups); err != nil {
		if len(src.SecretValues) > 0 {
			// The kind is withheld with the name: an object's kind is the
			// chart's to write.
			if _, same := renderWithoutSecretValues(renderFn, componentType, name, src); same == nil || same.Error() != err.Error() {
				err = errors.Errorf("a %s entry is contradicted by a CustomResourceDefinition the chart renders with %s, and not the same way without them; the object's name and the cause are withheld because they can repeat a sensitive value", scopeOverridesKey, helmSecretValuesKey)
			}
		}
		return errors.Wrapf(oam.NewRenderedObjectRefusal(err), "%s %q", componentType, name)
	}
	// The volumeMounts of a rendered workload are held to the rules of an
	// app.yaml mount, and its pod spec to the container name, lifecycle sleep and
	// regular init container rules, policy or none, as those of the kind
	// components are (go-kure/launcher#1223, go-kure/launcher#1253,
	// go-kure/launcher#1238), and nothing is kept of a refused render. They run
	// in the order the typed pod reader applies them (validateAuthoredPodSpec):
	// container names, then mounts, then the pod rules, so a chart, a
	// passthrough component and a manifests source (validateManifestObjects,
	// go-kure/launcher#1297) refuse an object with the same first error. Hook
	// groups are included.
	if err := checkRenderedObjects(renderFn, componentType, name, src, groups, fmt.Sprintf("%s %q", componentType, name), []renderedCheck{
		{"container name", validateObjectContainerNames},
		{"volume mount", validateObjectMounts},
		{"pod rules", validateObjectPodRules},
	}); err != nil {
		return err
	}
	r.hookGroups = groups
	r.rendered = true
	return nil
}

// renderedCheck is one check a rendered object is held to, with the name a
// withheld refusal calls it by.
type renderedCheck struct {
	name  string
	check func(client.Object) error
}

// checkRenderedObjects holds every object of groups, src's render, to checks
// and returns the first refusal, as `<prefix>: rendered <object>: …`.
//
// A check quotes what it refuses, which the chart may have built from a
// sensitive value. With src.SecretValues set, the refusal is therefore returned
// only when the render with src.Values alone gets the same one, word for word:
// that text is made without any sensitive value. Otherwise the object's name,
// its namespace and the check's text are withheld. The error then names the
// check and, for an object of a type the decode knows, its kind, and a policy
// refusal keeps its class (go-kure/launcher#1784).
func checkRenderedObjects(renderFn renderChartFunc, componentType, name string, src chartSource, groups []helm.HookGroup, prefix string, checks []renderedCheck) error {
	obj, check, refusal := firstRenderedRefusal(groups, prefix, checks)
	if refusal == nil || len(src.SecretValues) == 0 {
		return oam.NewRenderedObjectRefusal(refusal)
	}
	if plain, err := renderWithoutSecretValues(renderFn, componentType, name, src); err == nil {
		if _, _, same := firstRenderedRefusal(plain, prefix, checks); same != nil && same.Error() == refusal.Error() {
			return oam.NewRenderedObjectRefusal(refusal)
		}
	}
	// An untyped object's kind is whatever the chart wrote.
	kind := "object"
	if _, untyped := obj.(*unstructured.Unstructured); !untyped {
		kind = obj.GetObjectKind().GroupVersionKind().Kind
	}
	withheld := fmt.Sprintf("%s: rendered %s is refused by the %s check with %s, and not the same way without them; the object's name and the cause are withheld because they can repeat a sensitive value", prefix, kind, check, helmSecretValuesKey)
	var policy *oam.PolicyRefusal
	if errors.As(refusal, &policy) {
		// The refusal is copied, not built anew, so its class stays the one its
		// own constructor named.
		kept := *policy
		kept.Message = withheld
		return oam.NewRenderedObjectRefusal(&kept)
	}
	return oam.NewRenderedObjectRefusal(errors.New(withheld))
}

// firstRenderedRefusal returns the first object of groups that one of checks
// refuses, taken group by group, object by object and check by check, with that
// check's name and its refusal. The refusal is nil when every object passes.
func firstRenderedRefusal(groups []helm.HookGroup, prefix string, checks []renderedCheck) (client.Object, string, error) {
	for _, g := range groups {
		for _, obj := range g.Resources {
			for _, c := range checks {
				if err := c.check(obj); err != nil {
					return obj, c.name, errors.Wrapf(err, "%s: rendered %s", prefix, renderedObjectRef(obj))
				}
			}
		}
	}
	return nil, "", nil
}

// stoppedRender is the failure of a render the caller stopped: the context's
// error and at most a fixed sentence.
type stoppedRender struct{ cause error }

func (e *stoppedRender) Error() string { return e.cause.Error() }
func (e *stoppedRender) Unwrap() error { return e.cause }

// stoppedByCaller tells whether err is a stoppedRender. With no context there is
// none to find, and the lookup's allocation is not made.
func stoppedByCaller(src chartSource, err error) bool {
	if src.Cancellation == nil {
		return false
	}
	var stopped *stoppedRender
	return errors.As(err, &stopped)
}

// renderChartGroups renders src with values, by renderFn or, when it is nil,
// helm.RenderChart, and parses the result into hook groups, with render's two
// errors.
func renderChartGroups(renderFn renderChartFunc, componentType, name string, src chartSource, values map[string]any) ([]helm.HookGroup, error) {
	if renderFn == nil {
		renderFn = helm.RenderChart
	}
	raw, err := renderFn(src.chartURL(), src.Version, values, src.renderOptions()...)
	if err != nil {
		// The render's own checks refused a request: report that refusal alone,
		// in place of kure's error around it, which prints the resolved address.
		var refusal *chartRefusal
		if errors.As(err, &refusal) {
			err = refusal
		} else if src.Cancellation != nil && src.Cancellation.Err() != nil {
			// The caller stopped the render: say so. The fixed sentence of a
			// fetch that failed stays; kure's own text, which can hold what the
			// server chose, does not.
			var failed *fetchError
			cause := src.Cancellation.Err()
			if errors.As(chartFetchFailure(err, src), &failed) {
				cause = errors.Errorf("%w (%s)", cause, failed.Error())
			}
			err = &stoppedRender{cause}
		} else {
			err = chartFetchFailure(err, src)
		}
		step := "rendering chart"
		var version *helm.KubeVersionError
		if errors.As(err, &version) {
			step += " for spec.kubernetesVersion"
		}
		return nil, errors.Wrapf(err, "%s %q: %s", componentType, name, step)
	}
	return parseChartManifests(raw, src.HookEvents)
}

// chartFetchStages are the wraps kure puts around a fetch that failed, or an
// archive that does not load, each with the sentence that reports it here. The
// list mirrors kure's own wraps in pkg/stack/helm/render.go (v0.2.0-rc.9):
// renderHTTP's "find chart" (the index), "parse archive URL", "no getter for
// scheme" and "download chart" (the archive an index names), renderOCI's "pull
// chart" (the registry) and, for a chart whose root is an image index,
// pullChild's "chart <url>:<version>: pull index child", and both renders' "load
// chart archive", whose cause can quote an entry name of the archive. The index
// child wrap begins with the chart, which the caller knows, so {chart} stands for
// it. Each sentence names only what the author wrote or the step that failed.
//
// This is a prefix match on kure's text until kure has a typed fetch error, so a
// kure release that renames one of the wraps lets that error through (a
// helm.TokenRealmError is typed and is replaced under any wrap). The tests of
// helmtemplate_fetch_error_test.go drive kure's real render against local
// servers for the stages a test server reaches, and go red then; the other two,
// "parse archive URL" and "pull index child", are held by
// helmtemplate_fetch_error_internal_test.go against kure's text written out in
// full, as are the errors about an archive an index names in a registry, which
// chartFetchFailure tells by their reference.
var chartFetchStages = []struct{ prefix, sentence string }{
	{"find chart ", "the chart repository index could not be read, or does not list this chart version"},
	{"parse archive URL ", unusableArchiveSentence},
	{"no getter for scheme ", unusableArchiveSentence},
	{"download chart ", "the chart archive could not be downloaded"},
	{"pull chart ", pullSentence},
	{"chart {chart}: pull index child ", pullSentence},
	{"load chart archive: ", "the downloaded chart archive cannot be read as a chart"},
}

const (
	unusableArchiveSentence = "the chart repository's index names an archive url that cannot be used"
	pullSentence            = "the chart could not be pulled from the registry"
	// indexArchiveSentence reports an error kure gives under the reference of an
	// oci:// archive an http repository's index names: a failed pull of an image
	// index's child, and kure's checks of what came. A failed first pull of that
	// archive is a "download chart" error, and an archive that does not load a
	// "load chart archive" one; each reads as its stage.
	indexArchiveSentence = "the chart archive the repository's index names could not be pulled, or failed a check"
	// tokenRealmClass is the class of a helm.TokenRealmError: the registry's
	// login challenge names a token service that is not used.
	tokenRealmClass = "the registry sends the login to an address, or over a scheme, that is not allowed"
)

// chartFetchFailure replaces a failed chart fetch of kure's, a fetched archive
// that does not load included, with a fetchError: a
// fixed sentence for the step that failed and, where the failure has one, its
// class (tokenRealmClass, else failureOf). kure's error holds what the server chose: the archive url an
// index names, the target of a redirect, a registry's token realm and the address
// a name resolved to, and none of it is shown or kept
// (go-kure/launcher#1997). The host of the author's own chart url is not named
// either: the error cannot tell which request failed. An error whose chart
// reference is not the author's is about the archive the repository's index
// names, and is replaced whole. Any other error, a chart's own template failure
// included (kure starts it with "render templates:"), is returned as it is. src
// is the chart the render was asked for.
func chartFetchFailure(err error, src chartSource) error {
	text := err.Error()
	chart := src.chartURL() + ":" + src.Version
	sentence := ""
	for _, stage := range chartFetchStages {
		if strings.HasPrefix(text, strings.ReplaceAll(stage.prefix, "{chart}", chart)) {
			sentence = stage.sentence
			break
		}
	}
	var refused *helm.TokenRealmError
	isRefused := errors.As(err, &refused)
	switch {
	case sentence != "":
	case strings.HasPrefix(text, "chart oci://") && !strings.HasPrefix(text, "chart "+chart+": "):
		sentence = indexArchiveSentence
	case isRefused:
		sentence = pullSentence
	default:
		return err
	}
	msg := "chart fetch failed: " + sentence
	class, kept := failureOf(err)
	// Nothing of a token service refusal is kept: what it wraps quotes what the
	// registry chose.
	if isRefused {
		class, kept = tokenRealmClass, nil
	}
	if class != "" {
		msg += ": " + class
	}
	return &fetchError{msg: msg, cause: kept}
}

// renderWithoutSecretValues renders src with src.Values alone and stamps the
// namespaces, as render does: what the chart yields with no sensitive value in
// it, to compare a refusal with. The groups are the caller's own, and nothing is
// cached.
func renderWithoutSecretValues(renderFn renderChartFunc, componentType, name string, src chartSource) ([]helm.HookGroup, error) {
	groups, err := renderChartGroups(renderFn, componentType, name, src, src.Values)
	if err != nil {
		return nil, err
	}
	if err := stampRenderedNamespaces(src.Namespace, src.ScopeOverrides, groups); err != nil {
		return nil, err
	}
	return groups, nil
}

// secretRenderFailure reports a render with secretValues that failed, without
// the failure's own text. It renders src once more with src.Values alone, a
// render no sensitive value is part of, so whatever that render reports can be
// shown: a template that fails either way is then still named. A chart that requires a value set only in secretValues
// fails this second render for that reason, which is why the message says the
// reported cause is the one without them. When the second render succeeds, the
// report says only that, and the first cause is withheld.
//
// first is the failure with secretValues. The report is a
// oam.RenderedObjectRefusal or an oam.RenderedDecodeFailure exactly when first
// is one, and of that type only, whatever the second render says.
func secretRenderFailure(renderFn renderChartFunc, componentType, name string, src chartSource, first error) error {
	const withheld = "the cause is withheld because it can repeat a sensitive value"
	var refused *oam.RenderedObjectRefusal
	isRefusal := errors.As(first, &refused)
	var undecodable *oam.RenderedDecodeFailure
	isUndecodable := errors.As(first, &undecodable)
	_, err := renderChartGroups(renderFn, componentType, name, src, src.Values)
	var report error
	if err == nil {
		report = errors.Errorf("%s %q: rendering chart with %s failed, and without them it renders; %s", componentType, name, helmSecretValuesKey, withheld)
	} else {
		// The second failure keeps its chain only where that adds neither of the
		// two types to a report whose first failure does not have it.
		if (!isRefusal && errors.As(err, &refused)) || (!isUndecodable && errors.As(err, &undecodable)) {
			err = errors.New(err.Error())
		}
		report = errors.Wrapf(err, "%s %q: rendering chart with %s failed; %s. Without them it fails with", componentType, name, helmSecretValuesKey, withheld)
	}
	switch {
	case isRefusal:
		return oam.NewRenderedObjectRefusal(report)
	case isUndecodable:
		return oam.NewRenderedDecodeFailure(report)
	}
	return report
}

// stampRenderedNamespaces sets namespace on every emitted object that is
// namespaced and carries no metadata.namespace, which is where a Helm install
// into that namespace would create it. It resolves each object's scope as the
// manifests component does (resolveObjectScope): the scope overrides states
// for the object's apiVersion and kind, else kure's scope table, plus the
// scope a CustomResourceDefinition among the emitted objects declares for the
// kind it defines. A chart's crds/ directory is not rendered, so a CRD shipped
// there defines no scope here.
//
// Unlike the manifests component, it refuses nothing about what the chart
// wrote, since a chart is not authored by the application:
//
//   - a namespace the chart wrote is kept, on a cluster-scoped object too, as
//     Helm keeps it, and also when an override calls the kind cluster-scoped
//     (the manifests component refuses that object);
//   - an object whose scope is unknown — a kind kure does not register, custom
//     or built-in, with no CRD for it among the emitted objects and no
//     override — is left as rendered, namespace-less: stamping it would be a
//     guess, and a cluster-scoped object must not carry a namespace;
//   - a cluster-scoped object is left as rendered.
//
// The one thing it refuses is the document's own statement: an override that
// disagrees with the CustomResourceDefinition among the emitted objects for
// the same kind, which no cluster can honour. The error names the object's
// kind and name and both scopes, and nothing else of the object.
//
// An empty namespace (a config built directly, with none) stamps nothing; a
// contradicted override is refused all the same.
func stampRenderedNamespaces(namespace string, overrides map[schema.GroupVersionKind]manifest.ScopeResult, groups []helm.HookGroup) error {
	if namespace == "" && len(overrides) == 0 {
		return nil
	}
	crdScopes := map[schema.GroupKind]apiextv1.ResourceScope{}
	for _, g := range groups {
		for _, o := range g.Resources {
			if gk, scope, ok := manifest.CRDScope(o); ok {
				crdScopes[gk] = scope
			}
		}
	}
	for _, g := range groups {
		for _, o := range g.Resources {
			scope, declared, conflict := resolveObjectScope(o, overrides, crdScopes)
			if conflict {
				gvk := o.GetObjectKind().GroupVersionKind()
				return errors.Errorf("object %s %q: scopeOverrides says %s but the CustomResourceDefinition for %s the chart renders declares %s; that CRD defines the scope the cluster will serve, so drop the override", gvk.Kind, o.GetName(), scopeName(scope), gvk.GroupKind().String(), declared)
			}
			if namespace != "" && o.GetNamespace() == "" && scope == manifest.ScopeNamespaced {
				o.SetNamespace(namespace)
			}
		}
	}
	return nil
}

// objects flattens a deep copy of hookGroups in execution order, and records
// that copy in emitted. This is the union partition later repartitions into
// child layouts for a layout-walking consumer — Generate itself always returns
// the flat set, which is what keeps kurel build (which never walks a
// layout.ManifestLayout) and every validator unaffected, and is the premise
// GenerateCoversAugmentLayout's guard opt-out rests on.
//
// Each call copies afresh, as the manifests component copies what it decoded:
// the objects are typed, so a trait decorator that edits a workload in place
// (a mounted ConfigMap, topology spread constraints) edits the copy, and a
// second Generate starts again from the render instead of meeting the first
// call's edits.
func (r *chartRender) objects() []*client.Object {
	r.emitted = make([]helm.HookGroup, len(r.hookGroups))
	var objects []*client.Object
	for i, g := range r.hookGroups {
		r.emitted[i] = helm.HookGroup{Phase: g.Phase, Weight: g.Weight, Resources: make([]client.Object, len(g.Resources))}
		for j, obj := range g.Resources {
			o, _ := obj.DeepCopyObject().(client.Object)
			r.emitted[i].Resources[j] = o
			objects = append(objects, &o)
		}
	}
	return objects
}

// onlyEmitted refuses, before partition runs, a layout of a chart with more
// than one hook group whose Resources hold an object the chart did not
// render: partition rebuilds the layout from emitted alone, so that object
// would be dropped with no error (go-kure/launcher#1852). An object counts as
// rendered when it is one of the objects in emitted itself, the very ones
// Generate returned, which kure's layout walker puts in the layout unchanged;
// a copy of one is not, and neither is an object that is not a pointer (it
// cannot be one of them). A nil entry, or a typed nil pointer, holds no object
// and is skipped. With at most one hook group nothing is partitioned and nothing is
// checked; ml is never touched.
//
// The refusal names the object's kind, namespace and name, as
// `<componentType> "<name>": the layout holds <Kind> "<namespace>/<name>", …`.
// With secretValues set (withhold), the object can be a copy of one rendered
// with them, and a chart can write any of the three from a value (an
// unstructured object's kind included), so all three are withheld and the
// refusal names the object's Go type and its entry in ml.Resources instead.
func (r *chartRender) onlyEmitted(componentType, name string, withhold bool, ml *layout.ManifestLayout) error {
	if len(r.hookGroups) <= 1 {
		return nil
	}
	if r.emitted == nil {
		r.objects()
	}
	rendered := map[client.Object]bool{}
	for _, g := range r.emitted {
		for _, o := range g.Resources {
			if pointerObject(o) {
				rendered[o] = true
			}
		}
	}
	for i, o := range ml.Resources {
		if v := reflect.ValueOf(o); o == nil || (v.Kind() == reflect.Pointer && v.IsNil()) || (pointerObject(o) && rendered[o]) {
			continue
		}
		const drop = "partitioning the chart into hook groups would drop it; take it out of the layout before AugmentLayout and place it after"
		if withhold {
			return errors.Errorf("%s %q: the layout holds an object of Go type %T, entry %d of the layout's resources, that the chart did not render; %s (its kind, namespace and name are withheld because it may copy an object rendered with %s)", componentType, name, o, i, drop, helmSecretValuesKey)
		}
		kind := o.GetObjectKind().GroupVersionKind().Kind
		if kind == "" {
			kind = fmt.Sprintf("%T", o)
		}
		id := o.GetName()
		if ns := o.GetNamespace(); ns != "" {
			id = ns + "/" + id
		}
		return errors.Errorf("%s %q: the layout holds %s %q, which the chart did not render; %s", componentType, name, kind, id, drop)
	}
	return nil
}

// pointerObject reports whether o is a pointer, which a map hashes by address
// without panicking. Every object the chart renders is one (each is a
// DeepCopyObject result), so a value that is not cannot be rendered; testing
// comparability instead misses a value that still panics when hashed, such as
// a zero-length array of an uncomparable element.
func pointerObject(o client.Object) bool {
	return o != nil && reflect.ValueOf(o).Kind() == reflect.Pointer
}

// partition is AugmentLayout's work once the chart is rendered. With at most
// one hook group, ml.Resources already carries the flat union Generate
// returned and no children are needed. With multiple groups, that union is
// partitioned: ml.Resources is cleared and rebuilt solely from r.emitted (the
// copy of the render the last Generate flattened and returned; a fresh copy
// when Generate never ran), so this relies on ml.Resources containing exactly
// those objects when AugmentLayout runs. Every trait decorator in this repo
// (traits/decorator.go's decoratorBase-embedding types) only mutates the
// objects its inner Generate returns in place and never appends a new one; a
// trait's own additional resources (e.g. a ConfigMap or Secret) are emitted as
// a separate stack.Application and never merged into this Application's
// ml.Resources. AugmentLayout refuses a layout that holds any other object
// before partition runs (onlyEmitted), so a consumer that adds one takes it
// out before AugmentLayout and places it after. Each group becomes a child
// ManifestLayout written to a numbered sub-directory in execution order,
// chained via DependsOn so kure's FluxCD integrator (in FluxIntegratedPerLayout
// placement) waits for each hook group to reconcile healthy before the next.
// That placement alone gives a child a Kustomization of its own: under any
// other, kure refuses the child's DependsOn and KustomizationName and names
// the child (go-kure/kure#1032), so a chart with more than one hook group
// builds under FluxIntegratedPerLayout only.
//
// Each child's Namespace is the parent's path (ml.FullRepoPath()): kure's
// FullRepoPath() joins Namespace and Name verbatim, so the child's directory
// is "<parent>/<dirName>". A Namespace that already ended in the
// child's own name would nest it twice (go-kure/kure#771).
//
// Children inherit the parent's Mode/FluxPlacement/FileNaming/FilePer — but
// deliberately NOT ApplicationFileMode, left AppFileUnset on every child
// regardless of the parent's own value. kure's walker sets only three of the
// five layout-rule fields on the layout it hands the augmenter; a downstream
// consumer's identical augmenter copies all five verbatim, carrying the risk
// this deviation avoids (fixing that other copy is out of this repo's
// scope). kure reads a child's own literal ApplicationFileMode first, and an
// AppFileSingle child is no directory: it writes one "<dirName>.yaml" into
// its Namespace — the parent's own directory — which the parent's
// kustomization.yaml then lists directly, and under FluxIntegratedPerLayout
// kure's integrator gives such a child no Kustomization CR of its own, so it
// would refuse the child's DependsOn — the hook-group ordering — and its
// KustomizationName. Left AppFileUnset, a child under FluxIntegratedPerLayout
// is pinned to a directory by that integrator and gets its own Kustomization
// CR (spec.path its FullRepoPath(), spec.dependsOn from DependsOn); under any
// other placement the writer applies its own Config default to the child,
// exactly as to a walked application layout, once kure accepted the tree.
//
// The partitioned layout itself, when its own ApplicationFileMode is
// AppFileUnset (always, for a layout kure's walker built), is pinned to
// AppFilePerResource: it must stay a directory whose kustomization.yaml lists
// the hook-group children. Left unset, kure's WriteManifest would give it the
// writer's Config.ApplicationFileMode under every placement except
// FluxIntegratedPerLayout, and under an AppFileSingle default a layout with
// children is refused ("is AppFileSingle and has child layouts"). With the
// pin, each child under such a default is written as one "<dirName>.yaml" in
// this layout's directory and listed there. Everywhere else the pin changes
// nothing: under FluxIntegratedPerLayout WriteManifest already resolves the
// layout as a directory and kure's integrator pins an unset mode to
// AppFilePerResource itself; WriteToDisk, WriteToTar and kure's Flux
// generator compare the literal mode with AppFileSingle only, so
// AppFilePerResource and AppFileUnset read the same there; and the walker's
// single-tier flattening never absorbs a layout that has children. A caller
// that sets the layout's mode explicitly keeps it.
//
// A child is named after naming and ml (hookGroupNaming.childNames). By
// default that is the application and ml (hookGroupChildName): component
// names are unique only within one application, while the Kustomization CRs a
// consumer generates for the children of every application can share one
// namespace, so the application name is what keeps two differently named
// applications with a same-named component apart (go-kure/launcher#792). An
// empty application — a config built directly — leaves the names beginning
// with ml.Name.
//
// A child carries the name of its Flux Kustomization
// (ManifestLayout.KustomizationName, go-kure/launcher#787) only where a prefix
// names it; otherwise the base library's layout integrator names it
// "<unit>-<child name>" under per-layout placement (childNames). A child's
// DependsOn lists the previous child's layout name; the integrator writes that
// sibling's Kustomization name into spec.dependsOn, whichever named it. A
// child name naming refuses is returned before ml is touched.
func (r *chartRender) partition(naming hookGroupNaming, ml *layout.ManifestLayout) error {
	if len(r.hookGroups) <= 1 {
		return nil
	}
	if r.emitted == nil {
		r.objects()
	}
	names, err := naming.childNames(ml.Name, r.childSuffixes())
	if err != nil {
		return err
	}
	ml.Resources = nil
	if ml.ApplicationFileMode == layout.AppFileUnset {
		ml.ApplicationFileMode = layout.AppFilePerResource
	}
	parentPath := ml.FullRepoPath()
	for i, g := range r.emitted {
		child := &layout.ManifestLayout{
			Name:              names[i].dir,
			Namespace:         parentPath,
			Resources:         append([]client.Object(nil), g.Resources...),
			Mode:              ml.Mode,
			FluxPlacement:     ml.FluxPlacement,
			FileNaming:        ml.FileNaming,
			FilePer:           ml.FilePer,
			KustomizationName: names[i].kustomization,
			// ApplicationFileMode intentionally omitted (left AppFileUnset) — see the doc comment above.
		}
		if i > 0 {
			child.DependsOn = []string{names[i-1].dir}
		}
		ml.Children = append(ml.Children, child)
	}
	return nil
}

// childSuffixes returns what ends the name of each hook-group child layout
// partition creates (hookGroupSuffix), in order: none with at most one hook
// group, which is not partitioned.
//
// It reads the render (hookGroups), while partition creates its children from
// the copy (emitted) and names child i by suffix i. The two are the same list
// of groups: render alone assigns hookGroups, once (it returns early when
// rendered is set); objects alone assigns emitted, as one group per group of
// hookGroups, at the same index, with its Phase and Weight and a copy of every
// one of its objects. Nothing is left out between the two: a hook the render
// does not keep (by default a test, delete or rollback hook; with
// HelmTemplateConfig.HookPhases set, one it does not list) is left out by
// parseChartManifests, before hookGroups exists, so its group is in neither.
// That is also why the names can be checked as soon as the chart is rendered,
// before any Generate.
func (r *chartRender) childSuffixes() []string {
	if len(r.hookGroups) <= 1 {
		return nil
	}
	suffixes := make([]string, len(r.hookGroups))
	for i, g := range r.hookGroups {
		suffixes[i] = hookGroupSuffix(i, g)
	}
	return suffixes
}

// parseChartManifests decodes multi-doc YAML produced by renderChart and
// splits it into Helm hook-phase-and-weight groups via kure's
// helm.SplitByHookWeight.
//
// The decode is kure's parser with unstructured objects allowed
// (decodeChartManifests): an object of a kind kure's scheme registers is its
// Go type, which is what lets ApplyPolicy read a rendered workload's pod spec,
// and any other object is unstructured.
//
// With events nil, every object is grouped as below. With events set
// (HelmTemplateConfig.HookPhases), keptHookGrouping decides instead which
// objects are returned at all and in which group: what it leaves out is in no
// group, so nothing after the decode reads it.
//
// kure's SplitByHookWeight documents (pkg/stack/helm/hooks.go:35-36) that a
// comma-separated helm.sh/hook annotation (e.g. "pre-install,pre-upgrade") is
// treated as one opaque phase string and sorted into the alphabetical
// "unknown" bucket, which its own phaseOrder (hooks.go:60-75) places *after*
// post-upgrade — inverting the ordering guarantee for exactly the kind of
// resource that annotation exists to order. Likewise a multi-value annotation
// whose tokens are all members of kure's excludedHookPhases (hooks.go:20-26,
// exact-string matched) is never excluded either, for the same reason. Both
// are corrected here, before objects reach SplitByHookWeight, via a grouping-
// only object copy (normalizeHookAnnotationForGrouping) — the original
// objects, with their original unmodified annotations, are what land in
// HookGroup.Resources and therefore in emitted output.
func parseChartManifests(raw []byte, events map[string]bool) ([]helm.HookGroup, error) {
	objs, err := decodeChartManifests(raw)
	if err != nil {
		return nil, err
	}

	groupingObjs := make([]client.Object, 0, len(objs))
	origByGroupingObj := make(map[client.Object]client.Object, len(objs))
	for _, obj := range objs {
		var grouping client.Object
		if events == nil {
			grouping = normalizeHookAnnotationForGrouping(obj)
		} else {
			kept, keep := keptHookGrouping(obj, events)
			if !keep {
				continue
			}
			grouping = kept
		}
		groupingObjs = append(groupingObjs, grouping)
		if grouping != obj {
			origByGroupingObj[grouping] = obj
		}
	}

	groups := helm.SplitByHookWeight(groupingObjs)
	for gi := range groups {
		if events != nil {
			groups[gi].Phase = strings.TrimPrefix(groups[gi].Phase, lateHookPrefix)
		}
		for ri, r := range groups[gi].Resources {
			if orig, ok := origByGroupingObj[r]; ok {
				groups[gi].Resources[ri] = orig
			}
		}
	}
	return groups, nil
}

// hookPhaseOrder mirrors kure's own phaseOrder priority for the four ordered
// Helm lifecycle phases (kure pkg/stack/helm/hooks.go:60-75) that participate
// in FluxCD Kustomization ordering. "" (main/non-hook) is deliberately
// excluded — a comma-separated annotation is by definition non-empty.
var hookPhaseOrder = map[string]int{
	"pre-install":  0,
	"pre-upgrade":  1,
	"post-install": 2,
	"post-upgrade": 3,
}

// excludedHookPhases mirrors kure's own unexported excludedHookPhases set
// (kure pkg/stack/helm/hooks.go:20-26) — phases with no FluxCD GitOps
// lifecycle equivalent, which SplitByHookWeight drops from its output. Kept
// as a local copy since kure's map is unexported and this package must not
// edit the pinned dependency.
var excludedHookPhases = map[string]bool{
	"pre-delete":    true,
	"post-delete":   true,
	"pre-rollback":  true,
	"post-rollback": true,
	"test":          true,
}

// normalizeHookAnnotationForGrouping returns a client.Object suitable for
// handing to kure's helm.SplitByHookWeight for grouping-key determination.
// Single-value and empty helm.sh/hook annotations are already correct under
// kure's own logic and are returned unchanged (same pointer as obj — callers
// use pointer identity to detect whether a copy was made).
//
// For a comma-separated annotation, every excluded-phase token
// (excludedHookPhases) is first dropped from consideration — an excluded
// token must never influence the grouping decision for an object that is
// otherwise emitted, exactly as it never would if it were the object's only
// hook value. What remains after dropping excluded tokens is then
// classified:
//   - nothing remains (every token was excluded) -> rewritten to a single
//     excluded literal ("test") so kure's own exclusion logic (hooks.go:49)
//     drops the object, instead of it falling into the mis-sorted unknown
//     bucket.
//   - at least one surviving token is a recognized ordered phase
//     (hookPhaseOrder) -> rewritten to the earliest such token by kure's own
//     priority; any unrecognized tokens mixed in are dropped too (they
//     contribute no valid ordering).
//   - every surviving token is an unrecognized custom hook name, and at
//     least one excluded token was dropped to reach that state -> rewritten
//     to just the surviving tokens (comma-joined, original relative order)
//     so the dropped excluded token cannot affect the unknown-bucket
//     grouping key or hookGroupDir's slug.
//   - every original token was already an unrecognized custom hook name (no
//     excluded token was ever present) -> left unchanged verbatim. There is
//     no defined ordering priority among custom names, and kure's existing
//     unknown-bucket fallback is not wrong for this case — rewriting would
//     only reorder or reformat it for no behavioral reason.
//   - a degenerate annotation with no non-empty token at all (e.g. "," or
//     " , ") -> left unchanged verbatim, same as the previous case. "no
//     non-empty token was ever excluded" is a different condition from
//     "every non-empty token was excluded" — only the latter drops the
//     object; kure's own (pre-normalization) handling of such a literal
//     string is to treat it as one opaque unknown-phase string, not to
//     exclude or drop it, and this function must not change that.
func normalizeHookAnnotationForGrouping(obj client.Object) client.Object {
	ann := obj.GetAnnotations()
	hook := ann["helm.sh/hook"]
	if hook == "" || !strings.Contains(hook, ",") {
		return obj
	}

	sawToken := false
	anyExcluded := false
	var remaining []string
	bestPhase := ""
	bestOrder := -1
	for _, tok := range strings.Split(hook, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		sawToken = true
		if excludedHookPhases[tok] {
			anyExcluded = true
			continue
		}
		remaining = append(remaining, tok)
		if order, ok := hookPhaseOrder[tok]; ok && (bestOrder == -1 || order < bestOrder) {
			bestOrder = order
			bestPhase = tok
		}
	}

	switch {
	case sawToken && len(remaining) == 0:
		return cloneWithHookAnnotation(obj, ann, "test")
	case bestOrder != -1:
		return cloneWithHookAnnotation(obj, ann, bestPhase)
	case anyExcluded:
		return cloneWithHookAnnotation(obj, ann, strings.Join(remaining, ","))
	default:
		return obj
	}
}

// cloneWithHookAnnotation returns a copy of obj with its helm.sh/hook
// annotation rewritten to newHook, leaving obj itself — and its original
// annotations map — untouched. The copy exists only to steer kure's
// helm.SplitByHookWeight to the correct group; parseChartManifests swaps it
// back out for the original object before returning, so the rewritten
// annotation never reaches emitted output. The deep copy is safe on every
// object decodeChartManifests returns: a typed object copies itself, and an
// unstructured one was decoded from JSON, so its content is JSON-typed.
func cloneWithHookAnnotation(obj client.Object, ann map[string]string, newHook string) client.Object {
	cp, _ := obj.DeepCopyObject().(client.Object)
	newAnn := make(map[string]string, len(ann))
	maps.Copy(newAnn, ann)
	newAnn["helm.sh/hook"] = newHook
	cp.SetAnnotations(newAnn)
	return cp
}

// hookGroupDir returns a DNS-1123-safe directory-name segment for a
// HookGroup: Phase == "" (main / non-hook resources) maps to "main"; any
// other phase is slugified — lowercased, runs of characters outside
// [a-z0-9-] collapsed to a single "-", leading/trailing "-" trimmed,
// truncated to 40 characters and re-trimmed (the cut can expose a new
// trailing "-"), "unknown" if the result is empty.
//
// Deviates from a downstream consumer's analogous helper, which returns the
// phase verbatim: kure's
// SplitByHookWeight puts a comma-separated or otherwise malformed
// helm.sh/hook annotation into one opaque phase string (kure hooks.go) that
// becomes both a path segment and a literal Kustomization object name via
// kure's createKustomizationForLayout, which validates neither
// (pkg/stack/fluxcd/resource_generator.go). Unsanitized, a phase like
// "pre-install,post-install" breaks path safety and DNS-1123 validity, and
// Helm imposes no length limit on the annotation. Fixed here rather than
// inherited — see partition's doc comment for the write-time hazard this
// avoids.
func hookGroupDir(g helm.HookGroup) string {
	if g.Phase == "" {
		return "main"
	}
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(g.Phase) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	const maxSlugLen = 40
	if len(slug) > maxSlugLen {
		slug = strings.TrimRight(slug[:maxSlugLen], "-")
	}
	if slug == "" {
		return "unknown"
	}
	return slug
}

// decodeChartManifests decodes multi-doc YAML from RenderChart into Kubernetes
// objects with kure's parser, unstructured objects allowed — the decode the
// manifests component gives a fetched document (decodeManifestDocuments). An
// object whose group, version and kind kure's scheme registers is its Go type
// (*appsv1.Deployment, *batchv1.Job); any other is *unstructured.Unstructured.
// A list is replaced by its items: those of a `v1` List and of a list kind the
// scheme does not register (a kind that ends in List and states `items`) each
// decoded as a document of its own, a nested list flattened in turn, to the
// depth kure's parser bounds; those of a typed list (DeploymentList) as the
// kind the list holds. An empty or comment-only document is skipped (kure
// filters NOTES.txt upstream).
//
// Every document that does not decode is an error, and the parser reports them
// together: invalid YAML; a document that is not a mapping; one without
// apiVersion or kind, or with either under a key of another case; a field of a
// registered kind whose value has the wrong type; a list whose own metadata
// carries labels or annotations; and a list item that does not decode, named
// by its position.
//
// A field the vendored API type of a registered kind does not declare is not
// dropped, as the parser alone would drop it: a workload or a claim that sets
// one is an error naming the object and the field, and an object of any other
// registered kind comes back unstructured, as rendered, the field kept. An
// item of a list is held to that as a document of its own is. An object of a
// kind the scheme does not register, and that does not end in List, is an
// error when it carries a top-level `items` array (refuseItemsOnNoList).
//
// A list where a helm.sh/hook annotation is involved is refused before the
// parse (refuseHookInList), in launcher's own words: on an item, which the
// parser would return as an ordinary object, and on the list, where the parser
// refuses any annotation but reads the metadata under that exact key only.
func decodeChartManifests(raw []byte) ([]client.Object, error) {
	if err := refuseHookInList(raw); err != nil {
		return nil, errors.Wrap(err, "decoding rendered manifests")
	}
	objs, err := decodeDocuments(raw, oam.NewRenderedObjectRefusal, oam.NewRenderedDecodeFailure)
	if err != nil {
		return nil, errors.Wrap(err, "decoding rendered manifests")
	}
	return objs, nil
}

// helmHookAnnotation is the annotation Helm reads a hook from.
const helmHookAnnotation = "helm.sh/hook"

// refuseHookInList returns an error for the first list document of raw where a
// helm.sh/hook annotation is involved: on the list's own metadata, or on one
// of its items.
//
// Helm reads a hook from the metadata of the rendered document, whatever its
// kind, and from nowhere else. kure's parser replaces a list by its items and
// returns only those. So a list that carries the annotation is a hook to Helm,
// and its items would be emitted as ordinary resources; an item that carries
// it inside a list that is no hook is an ordinary resource to Helm, and would
// be grouped as a hook here (or dropped, in an excluded phase). Neither can be
// rendered as Helm installs it.
//
// The parser refuses a list whose metadata carries any annotation, in its own
// words, and reads that metadata under the exact key only. Helm reads the key
// whatever its case, so a hook under Metadata is one the parser does not see:
// the check of the list's own metadata stays, and it is what names the hook.
//
// The documents are split as the parser splits them, and each is read as the
// parser reads it (listDocumentOf): the check must not skip, or read
// differently, a document the parser accepts. One the parser will report
// (invalid YAML, not a mapping, apiVersion or kind under a key of another
// case) is left to it: the build fails on it.
func refuseHookInList(raw []byte) error {
	if err := kubernetes.RegisterSchemes(); err != nil {
		return errors.Wrap(err, "registering kure's scheme")
	}
	decoder := yamlutil.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	var doc runtime.RawExtension
	for decoder.Decode(&doc) == nil {
		if err := hookInList(doc.Raw, listIdentity{}, 0); err != nil {
			return oam.NewRenderedObjectRefusal(err)
		}
		doc = runtime.RawExtension{}
	}
	return nil
}

// maxCheckedListNesting is the deepest a list may sit inside lists whose items
// are documents of their own (the `v1` List and the list of an unregistered
// kind) for hookInList to follow its items: the depth kure's parser flattens a
// list to (its maxListNesting). A list nested deeper is a build error there,
// whatever its kind, so nothing below it is emitted. The bound also keeps the
// check's cost linear in the document: each level reads what it holds again.
const maxCheckedListNesting = 8

// hookInList is refuseHookInList's check of one document, read with given
// where it leaves apiVersion or kind out and nesting lists deep. What is a list
// is the parser's one reading of it (listDocumentOf): a kind the scheme does
// not register is a list only when it ends in List and states `items`, and is
// otherwise one object, whose hook stays its own. The items of a `v1` List and
// of a list of an unregistered kind are documents of their own, so a list
// among them is checked in turn; an item of a typed list is one object.
func hookInList(doc json.RawMessage, given listIdentity, nesting int) error {
	list, ok := listDocumentOf(doc, given)
	if !ok {
		return nil
	}
	if hasHelmHook(doc) {
		return errors.Errorf("list %s carries a %s annotation on its own metadata: Helm reads the hook there, and the items that replace the list do not carry it",
			docRef(doc), helmHookAnnotation)
	}
	for i, item := range list.items {
		if hasHelmHook(item) {
			return errors.Errorf("item %d (%s) of list %s carries a %s annotation: Helm reads a hook only on the rendered document's own metadata, so it installs the item as an ordinary resource",
				i, docRef(item), docRef(doc), helmHookAnnotation)
		}
		if !list.itemsAreDocuments() || nesting > maxCheckedListNesting {
			continue
		}
		if err := hookInList(item, list.itemIdentity(), nesting+1); err != nil {
			return errors.Errorf("item %d of list %s: %w", i, docRef(doc), err)
		}
	}
	return nil
}

// hasHelmHook reports whether doc's own metadata carries the helm.sh/hook
// annotation, with any value. Every metadata and every annotations doc states
// is read, under any case of those two keys: a JSON document may state a key
// more than once, the typed decode merges the statements and the unstructured
// one keeps the last, and Helm reads both keys whatever their case. A hook in
// any of them is one Helm or the decoded object may carry. The annotation's
// own key is a map key, which every reader matches exactly.
func hasHelmHook(doc json.RawMessage) bool {
	for _, metadata := range jsonMembers(doc, "metadata") {
		for _, annotations := range jsonMembers(metadata, "annotations") {
			if len(jsonExactMembers(annotations, helmHookAnnotation)) > 0 {
				return true
			}
		}
	}
	return false
}

// docRef names doc in an error: its kind and its quoted name, as far as it
// states them.
func docRef(doc json.RawMessage) string {
	name := ""
	if metadata := jsonMembers(doc, "metadata"); len(metadata) > 0 {
		name = jsonString(metadata[len(metadata)-1], "name")
	}
	return strings.TrimSpace(fmt.Sprintf("%s %q", jsonString(doc, "kind"), name))
}

// jsonMembers returns every value the JSON object raw states under key, in the
// order it states them, and nil when raw is not an object. Each value is
// returned as written, undecoded, so one no Go type holds (a number beyond
// float64) does not fail the read, and a key stated twice yields both values.
// The key is matched whatever its case, as a decode into a Go struct matches
// it (Helm's read of a document's head, the Kubernetes decoder's read of
// apiVersion and kind): Metadata and KIND are members too.
func jsonMembers(raw json.RawMessage, key string) []json.RawMessage {
	return jsonMembersMatching(raw, func(name string) bool { return strings.EqualFold(name, key) })
}

// jsonExactMembers is jsonMembers for a key that is matched exactly: a map key
// (an annotation), or a field every reader matches by its exact name (items).
func jsonExactMembers(raw json.RawMessage, key string) []json.RawMessage {
	return jsonMembersMatching(raw, func(name string) bool { return name == key })
}

func jsonMembersMatching(raw json.RawMessage, match func(name string) bool) []json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return nil
	}
	var values []json.RawMessage
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return values
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return values
		}
		if key, isString := name.(string); isString && match(key) {
			values = append(values, value)
		}
	}
	return values
}

// jsonStrings returns every string the JSON object raw states under key,
// whatever the key's case, in the order it states them. A value that is not a
// string is left out.
func jsonStrings(raw json.RawMessage, key string) []string {
	var values []string
	for _, value := range jsonMembers(raw, key) {
		var s string
		if json.Unmarshal(value, &s) == nil {
			values = append(values, s)
		}
	}
	return values
}

// jsonString returns the last of jsonStrings, "" when there is none.
func jsonString(raw json.RawMessage, key string) string {
	values := jsonStrings(raw, key)
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// hookGroupChildName computes partition's dirName for hook group i:
// "<application>-<ml.Name>-<%02d>-<hookGroupDir(g)>", or
// "<ml.Name>-<%02d>-<hookGroupDir(g)>" when application is empty (a config
// built directly, which no transform told its application). application and
// ml.Name are each a validated DNS-1123 subdomain up to 253 characters
// (pkg/oam/validate.go,
// k8s.io/apimachinery/pkg/util/validation.DNS1123SubdomainMaxLength), so the
// composed name can exceed 253 even with hookGroupDir's own 40-character slug
// cap — additional to that slug-only cap. Truncating the composed string from
// the right is wrong: near the limit, the fixed numeric+phase suffix would be
// cut away entirely and every group would yield the identical dirName — a
// deterministic collision. So the PREFIX (application and ml.Name, joined) is
// capped instead, by the one shortening rule (oam.ShortenNameWithSuffix): the
// digest of the full prefix takes the place of what is cut, so two different
// long prefixes are vanishingly unlikely to shorten to the same name (a
// probabilistic guarantee, not an absolute one).
//
// The join is a plain "-", which both names may contain: application "a-b"
// with component "c" and application "a" with component "b-c" compose the
// same prefix. Two applications with a same-named component and different
// names do not. Two applications with one name do, whatever their namespaces:
// the prefix, like the bundle name, carries no namespace.
func hookGroupChildName(application, mlName string, i int, g helm.HookGroup) string {
	return oam.ShortenNameWithSuffix(hookGroupDefaultPrefix(application, mlName), hookGroupSuffix(i, g), oam.ShortenLimitSubdomain)
}

// hookGroupDefaultPrefix is what leads a hook-group child's default name:
// "<application>-<ml.Name>", or ml.Name alone when application is empty.
func hookGroupDefaultPrefix(application, mlName string) string {
	if application == "" {
		return mlName
	}
	return application + "-" + mlName
}

// hookGroupSuffix is what ends the name of hook group i, whatever leads it:
// "-<%02d>-<hookGroupDir(g)>". It is at most 44 characters for a chart with
// fewer than 100 groups.
func hookGroupSuffix(i int, g helm.HookGroup) string {
	return fmt.Sprintf("-%02d-%s", i, hookGroupDir(g)) // %02d is a minimum width, not a cap
}

// hookGroupKustomizationNameLimit is the longest name a Flux Kustomization may
// have: the base library refuses a longer one where it creates the object
// (stack.ValidateKustomizationName).
const hookGroupKustomizationNameLimit = oam.ShortenLimitLabel

// hookGroupNaming is what a helmtemplate config names its hook-group child
// layouts by: the component they belong to, for a refusal; the application,
// which leads the default; and prefix, the author's or the consumer's own in
// place of the default (HelmTemplateConfig.HookGroupNamePrefix).
type hookGroupNaming struct {
	component   string
	application string
	prefix      string
}

// hookGroupChildNames are the two names of one hook-group child layout: dir is
// its layout name, which is its directory, and kustomization the name of its
// Flux Kustomization, empty where the base library names it.
type hookGroupChildNames struct{ dir, kustomization string }

// childNames returns the names of the hook-group children of the layout named
// mlName, one per suffix (hookGroupSuffix), in order.
//
// With no prefix a child's layout name comes from the default prefix
// (hookGroupDefaultPrefix), shortened to 253 characters by the one shortening
// rule with the suffix kept whole (hookGroupChildName), and its Kustomization
// name is left to the base library: "<unit>-<layout name>", which it shortens
// past 63 characters by its own rule (go-kure/kure#1030). Its unit keeps two
// applications of one name in different bundles apart, and it refuses a
// Kustomization name used twice.
//
// A prefix is used as written, for both names, and never shortened: a child
// name built from it that cannot be a Flux Kustomization's is refused (check).
// The author or the consumer chose that name, so the base library does not
// add its unit to it.
func (n hookGroupNaming) childNames(mlName string, suffixes []string) ([]hookGroupChildNames, error) {
	names := make([]hookGroupChildNames, len(suffixes))
	if n.prefix == "" {
		prefix := hookGroupDefaultPrefix(n.application, mlName)
		for i, suffix := range suffixes {
			names[i] = hookGroupChildNames{dir: oam.ShortenNameWithSuffix(prefix, suffix, oam.ShortenLimitSubdomain)}
		}
		return names, nil
	}
	if err := n.check(suffixes); err != nil {
		return nil, err
	}
	for i, suffix := range suffixes {
		names[i] = hookGroupChildNames{dir: n.prefix + suffix, kustomization: n.prefix + suffix}
	}
	return names, nil
}

// check refuses a child name built from n.prefix and one of suffixes that is
// over 63 characters, or no DNS-1123 subdomain, naming the component, the role
// and the whole name. With no prefix it refuses nothing: the default is
// shortened. With no suffix it refuses nothing either: a chart with at most
// one hook group has no child, so the prefix names nothing, whatever its
// length. The longest child name is the one refused for its length, as an
// *oam.HookGroupNameError, so the prefix length the message asks for fits every
// child.
//
// It needs the suffixes and nothing of the layout, so it is the same refusal
// wherever the render is known: when the layout is built (childNames), and in a
// transform that rendered the chart (HelmTemplateConfig.CheckHookGroupNames).
func (n hookGroupNaming) check(suffixes []string) error {
	if n.prefix == "" || len(suffixes) == 0 {
		return nil
	}
	longest := ""
	for _, suffix := range suffixes {
		if len(suffix) > len(longest) {
			longest = suffix
		}
	}
	if name := n.prefix + longest; len(name) > hookGroupKustomizationNameLimit {
		return &oam.HookGroupNameError{
			ComponentType: helmTemplateType,
			Component:     n.component,
			Role:          oam.NameRoleHookGroup,
			Name:          name,
			Length:        len(name),
			Limit:         hookGroupKustomizationNameLimit,
			Prefix:        n.prefix,
		}
	}
	for _, suffix := range suffixes {
		name := n.prefix + suffix
		if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
			return errors.Errorf("%s: component %q: hook-group name %q (role %q) is not a valid DNS-1123 subdomain: %s; its prefix %q was set by %s or returned by the Naming hook",
				helmTemplateType, n.component, name, oam.NameRoleHookGroup, strings.Join(errs, "; "), n.prefix, oam.HookGroupNamePrefixProperty)
		}
	}
	return nil
}
