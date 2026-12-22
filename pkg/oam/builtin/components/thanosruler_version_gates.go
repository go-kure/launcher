package components

import (
	"slices"
	"strings"

	"github.com/blang/semver/v4"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"

	"github.com/go-kure/launcher/pkg/errors"
)

// The version gates of the thanosruler kind (go-kure/launcher#976; the class
// is described in monitoring_version_gates.go): the fields of
// monitoringv1.ThanosRulerSpec the Prometheus operator reads only from some
// Thanos version on, at prometheus-operator v0.96.0.
//
// TestThanosRulerVersionGates_MatchVendoredSource holds the table to the
// operator's source: every comparison of a version in the operator's package
// pkg/thanos, vendored whole, is a row here, at its bound. An unset version
// is judged at the operator's default, prometheusThanosDefaultVersion, which
// the prometheus kind's sidecar shares (DefaultThanosVersion,
// pkg/operator/defaults.go).
//
// From v0.96.0 the operator generates the remote write configuration of a
// Thanos ruler with the Prometheus code, at the Prometheus version equivalent
// to the Thanos one (PrometheusVersionForThanos, pkg/operator/validations.go),
// so a remote write field is read from the Thanos version whose equivalent
// reaches the Prometheus minimum of the prometheus kind's gate
// (thanosRulerRemoteWriteGates), and a field whose minimum lies beyond every
// equivalent is read at no version (thanosRulerNeverReadFields).

// thanosRulerMinRemoteWrite is the Thanos version below which the operator
// refuses a remoteWrite at reconcile (minRemoteWriteVersion,
// pkg/thanos/operator.go), before it reaches any entry.
const thanosRulerMinRemoteWrite = "0.24.0"

// The kind's texts of what the operator does with a field below its minimum,
// completing "at <version> it ...".
const (
	thanosRulerFlagDropped = "does not pass it to Thanos Ruler, and the ruler runs without it"
	thanosRulerRefused     = "refuses the object at reconcile, and the ThanosRuler is not updated"
	// thanosRulerAzureADBelow is what the operator does with an azureAd below
	// the Thanos version that reads it: it drops the block, or refuses the
	// object where the block names no authentication method.
	thanosRulerAzureADBelow       = "drops it from the remote write configuration, or refuses the object at reconcile where it names no authentication method"
	thanosRulerRemoteWriteDropped = "drops it from the remote write configuration, and the ruler writes without it"
	thanosRulerWebPlainHTTP       = "mounts no web configuration, and the web endpoint serves plain HTTP without the authored settings"
)

// thanosRulerGate is an idGate of the thanosruler kind; an empty id is the
// path.
func thanosRulerGate(id, path, minimum, below string, authored func(s *monitoringv1.ThanosRulerSpec) bool) idGate[monitoringv1.ThanosRulerSpec] {
	return idGate[monitoringv1.ThanosRulerSpec]{id, versionGate[monitoringv1.ThanosRulerSpec]{path, minimum, below, authored}}
}

// thanosRulerVersionGates are the fields the operator reads only from some
// Thanos version on, by id. Where the operator tests a field beside another
// condition, authored tests the same: an empty ruleQueryOffset, or a
// ruleConcurrentEval of 0, is passed at no version.
var thanosRulerVersionGates = func() []idGate[monitoringv1.ThanosRulerSpec] {
	type spec = monitoringv1.ThanosRulerSpec
	g := func(path, minimum, below string, authored func(s *spec) bool) idGate[spec] {
		return thanosRulerGate("", path, minimum, below, authored)
	}
	duration := func(d *monitoringv1.Duration) bool { return d != nil && *d != "" }
	tls := func(s *spec) *monitoringv1.GRPCServerTLSConfig { return s.GRPCServerTLSConfig }
	return []idGate[spec]{
		// The flags of the thanos-ruler container (makeStatefulSetSpec,
		// pkg/thanos/statefulset.go).
		g("ruleOutageTolerance", "0.30.0", thanosRulerFlagDropped, func(s *spec) bool { return duration(s.RuleOutageTolerance) }),
		g("ruleGracePeriod", "0.30.0", thanosRulerFlagDropped, func(s *spec) bool { return duration(s.RuleGracePeriod) }),
		g("ruleConcurrentEval", "0.37.0", thanosRulerFlagDropped, func(s *spec) bool { return s.RuleConcurrentEval != nil && *s.RuleConcurrentEval > 0 }),
		g("ruleQueryOffset", "0.38.0", thanosRulerFlagDropped, func(s *spec) bool { return duration(s.RuleQueryOffset) }),
		g("enableFeatures", "0.39.0", thanosRulerFlagDropped, func(s *spec) bool { return len(s.EnableFeatures) > 0 }),
		g("grpcServerTlsConfig.minVersion", "0.37.0", thanosRulerFlagDropped, func(s *spec) bool { return tls(s) != nil && set(tls(s).MinVersion) }),
		g("grpcServerTlsConfig.cipherSuites", "0.42.0", thanosRulerFlagDropped, func(s *spec) bool { return tls(s) != nil && len(tls(s).CipherSuites) > 0 }),
		g("grpcServerTlsConfig.curves", "0.42.0", thanosRulerFlagDropped, func(s *spec) bool { return tls(s) != nil && len(tls(s).Curves) > 0 }),
		g("web.tlsConfig", "0.21.0", thanosRulerWebPlainHTTP, func(s *spec) bool { return s.Web != nil && s.Web.TLSConfig != nil }),
		g("web.httpConfig", "0.21.0", thanosRulerWebPlainHTTP, func(s *spec) bool { return s.Web != nil && s.Web.HTTPConfig != nil }),

		// The remote write endpoints are refused at reconcile below
		// minRemoteWriteVersion (pkg/thanos/operator.go); their fields are
		// thanosRulerRemoteWriteGates.
		g("remoteWrite", thanosRulerMinRemoteWrite, thanosRulerRefused, func(s *spec) bool { return len(s.RemoteWrite) > 0 }),
	}
}()

// thanosRulerPrometheusEquivalents are the Prometheus versions the operator
// reads a remote write at, by Thanos version, ascending
// (thanosPrometheusEquivalents, pkg/operator/validations.go): a Thanos
// version takes the entry of the greatest Thanos version at or below it, and
// one below the first takes the first (PrometheusVersionForThanos).
// TestThanosRulerPrometheusEquivalents_MatchVendoredSource holds it to the
// operator's source.
var thanosRulerPrometheusEquivalents = []struct{ thanos, prometheus string }{
	{"0.24.0", "2.32.0"},
	{"0.28.0", "2.38.0"},
	{"0.30.0", "2.40.7"},
	{"0.31.0", "2.42.0"},
	{"0.32.0", "2.48.0"},
	{"0.36.0", "2.52.2"},
	{"0.37.0", "2.55.1"},
	{"0.38.0", "3.1.0"},
	{"0.40.0", "3.5.1"},
}

// thanosRulerPrometheusAt is the Prometheus version the operator reads a
// remote write at for the Thanos version v (PrometheusVersionForThanos).
func thanosRulerPrometheusAt(v semver.Version) semver.Version {
	equivalent := semver.MustParse(thanosRulerPrometheusEquivalents[0].prometheus)
	for _, e := range thanosRulerPrometheusEquivalents {
		if v.GTE(semver.MustParse(e.thanos)) {
			equivalent = semver.MustParse(e.prometheus)
		}
	}
	return equivalent
}

// refuseThanosRulerRelabelLabelNames refuses, at a Thanos version whose
// equivalent Prometheus version is below prometheusUTF8LabelNamesMinimum, a
// label name of a remote write's writeRelabelConfigs outside the legacy
// scheme (promNonLegacyLabelName): the operator validates the list at the
// equivalent version and refuses the object at reconcile.
func refuseThanosRulerRelabelLabelNames(spec *monitoringv1.ThanosRulerSpec, v semver.Version, at string) error {
	if thanosRulerPrometheusAt(v).GTE(semver.MustParse(prometheusUTF8LabelNamesMinimum)) {
		return nil
	}
	refused, name := promNonLegacyLabelName(&monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{RemoteWrite: spec.RemoteWrite}})
	if refused == "" {
		return nil
	}
	return errors.Errorf("%s; at %s it %s; %s", refused, at, thanosRulerRefused, name)
}

// thanosRulerReadsFrom is the least Thanos version at which a remote write
// field the prometheus kind reads from Prometheus prom is read: the first
// whose equivalent reaches prom. It is "" where that is every version a
// remote write is accepted at (read, a gate would never be missed), and
// where none does (read false: the operator reads it at no Thanos version).
func thanosRulerReadsFrom(prom string) (thanos string, read bool) {
	for i, e := range thanosRulerPrometheusEquivalents {
		if semver.MustParse(e.prometheus).GTE(semver.MustParse(prom)) {
			if i == 0 {
				return "", true
			}
			return e.thanos, true
		}
	}
	return "", false
}

// thanosRulerRemoteWriteGates are the remote write fields the operator reads
// only from some Thanos version on, by the id of the prometheus kind's gate
// of the same field: every gate of the prometheus kind on a remote write
// field (path remoteWrite[]...), moved from its Prometheus minimum to the
// least Thanos version whose equivalent reaches it. A field the operator
// reads at no Thanos version is thanosRulerNeverReadFields.
// TestThanosRulerRemoteWriteGates_FollowPrometheus holds the table to the
// prometheus kind's.
var thanosRulerRemoteWriteGates = func() []idGate[monitoringv1.ThanosRulerSpec] {
	var gates []idGate[monitoringv1.ThanosRulerSpec]
	for _, g := range prometheusVersionGates {
		if !strings.HasPrefix(g.gate.path, "remoteWrite[]") {
			continue
		}
		minimum, read := thanosRulerReadsFrom(g.gate.minimum)
		if minimum == "" || !read {
			continue
		}
		authored := g.gate.authored
		below := thanosRulerRemoteWriteDropped
		if g.gate.below != promKeyDropped {
			below = strings.ReplaceAll(g.gate.below, "Prometheus", "ThanosRuler")
		}
		if g.gate.path == "remoteWrite[].azureAd" {
			below = thanosRulerAzureADBelow
		}
		gates = append(gates, thanosRulerGate(g.id, g.gate.path, minimum, below, func(s *monitoringv1.ThanosRulerSpec) bool {
			return authored(&monitoringv1.PrometheusSpec{CommonPrometheusFields: monitoringv1.CommonPrometheusFields{RemoteWrite: s.RemoteWrite}})
		}))
	}
	return gates
}()

// thanosRulerAllVersionGates is thanosRulerVersionGates with
// thanosRulerRemoteWriteGates after them.
var thanosRulerAllVersionGates = append(slices.Clone(thanosRulerVersionGates), thanosRulerRemoteWriteGates...)

// thanosRulerNeverRead is one remote write field the operator passes to
// Thanos at no version: below is what it does with the field instead,
// completing "it ...".
type thanosRulerNeverRead struct {
	path     string
	below    string
	authored func(r *monitoringv1.RemoteWriteSpec) bool
}

// thanosRulerNeverReadFields are the remote write fields the operator reads
// at no Thanos version (go-kure/launcher#1020): each is a gate of the
// prometheus kind whose Prometheus minimum lies beyond every equivalent of a
// Thanos version. The operator refuses a workloadIdentity at reconcile
// (validateRemoteWriteSpec, below 3.7.0), and drops the others.
//
// TestThanosRulerRemoteWriteGates_FollowPrometheus holds the list to the
// prometheus kind's table: every gate of a remote write field it holds at a
// minimum no equivalent reaches is a row here, with the text of what the
// operator does.
var thanosRulerNeverReadFields = []thanosRulerNeverRead{
	{"remoteWrite[].azureAd.workloadIdentity", thanosRulerRefused, func(r *monitoringv1.RemoteWriteSpec) bool {
		return r.AzureAD != nil && r.AzureAD.WorkloadIdentity != nil
	}},
	{"remoteWrite[].azureAd.scope", thanosRulerRemoteWriteDropped, func(r *monitoringv1.RemoteWriteSpec) bool {
		return r.AzureAD != nil && r.AzureAD.Scope != nil
	}},
	{"remoteWrite[].mode", thanosRulerRemoteWriteDropped, func(r *monitoringv1.RemoteWriteSpec) bool {
		return r.Mode != nil
	}},
	{"remoteWrite[].queueConfig.shardByLabels", thanosRulerRemoteWriteDropped, func(r *monitoringv1.RemoteWriteSpec) bool {
		return r.QueueConfig != nil && len(r.QueueConfig.ShardByLabels) > 0
	}},
	// Without a roleArn the API server refuses the object at apply
	// (thanosRulerRulesLeft), and the operator never reads it.
	{"remoteWrite[].sigv4.externalId", thanosRulerRemoteWriteDropped, func(r *monitoringv1.RemoteWriteSpec) bool {
		return r.Sigv4 != nil && r.Sigv4.ExternalID != "" && r.Sigv4.RoleArn != ""
	}},
	// The prometheus kind reads maxRetries only below Prometheus 2.11.0
	// (prometheusVersionCeilings), under every equivalent of a Thanos version.
	{"remoteWrite[].queueConfig.maxRetries", thanosRulerRemoteWriteDropped, func(r *monitoringv1.RemoteWriteSpec) bool {
		return r.QueueConfig != nil && r.QueueConfig.MaxRetries != 0
	}},
}

// refuseThanosRulerNeverRead refuses the first field of
// thanosRulerNeverReadFields that an entry of spec's remoteWrite sets.
func refuseThanosRulerNeverRead(spec *monitoringv1.ThanosRulerSpec) error {
	for _, f := range thanosRulerNeverReadFields {
		if anyOf(spec.RemoteWrite, f.authored) {
			return f.refusal("leave " + f.path + " unset")
		}
	}
	return nil
}

// refusal refuses f, with remedy as what the author does instead.
func (f thanosRulerNeverRead) refusal(remedy string) error {
	return errors.Errorf("%s: the Prometheus operator does not pass it to Thanos at any version: it %s; %s", f.path, f.below, remedy)
}

// refuseThanosRulerWorkloadIdentityOnly refuses an azureAd whose only method is
// workloadIdentity, the first row of thanosRulerNeverReadFields. Unsetting it
// alone would leave an azureAd with no method: below Thanos 0.32.0, which does
// not read azureAd, the whole of it is to be unset, below
// thanosRulerMinRemoteWrite the whole of remoteWrite, and from 0.32.0 on the
// methods that take its place are named.
func refuseThanosRulerWorkloadIdentityOnly(v semver.Version) error {
	f := thanosRulerNeverReadFields[0]
	if v.LT(semver.MustParse(thanosRulerMinRemoteWrite)) {
		return f.refusal("leave remoteWrite unset")
	}
	if v.LT(semver.MustParse("0.32.0")) {
		return f.refusal("leave remoteWrite[].azureAd unset")
	}
	return f.refusal("set " + thanosRulerAzureADMethodsAt(v) + " in its place, or leave remoteWrite[].azureAd unset")
}

// validateThanosRulerVersion refuses a field of thanosRulerVersionGates that
// spec authors below its minimum, at version, or the operator's default
// where it is unset. A version the operator cannot parse is left to it: it
// fails the reconcile on one (makeStatefulSetSpec), and no gate applies.
func validateThanosRulerVersion(spec *monitoringv1.ThanosRulerSpec) error {
	version, at := prometheusThanosDefaultVersion, "the operator's default version "+prometheusThanosDefaultVersion
	if set(spec.Version) {
		version, at = *spec.Version, "version "+*spec.Version
	}
	if v, err := semver.ParseTolerant(version); err == nil {
		return refuseThanosRulerAtVersion(spec, v, at)
	}
	return nil
}

// refuseThanosRulerAtVersion holds spec to the parsed version v, named by at,
// refusals ahead of drops, so that no refusal the kind holds is preempted by
// a text saying the ruler runs or writes without a field. The other entries
// validateRemoteWriteSpec refuses (combined credentials or azureAd methods,
// an oauth clientId not a UUID) are not held, and get such a text all the
// same (the components README lists them). First a non-legacy relabel label
// name below the equivalent of Prometheus 3.0.0 and an azureAd with no method
// but workloadIdentity, which no version clears. Then the gates whose miss leads
// the operator to refuse the object at reconcile, or may
// (thanosRulerRefusingGate): below thanosRulerMinRemoteWrite remoteWrite
// itself, and of azureAd a managed identity without a client id and the
// methods it drops. Then an azureAd authored with no authentication method,
// which the operator refuses whatever it drops (refuseAzureADWithoutMethod),
// with the methods that remain at v. Then a field the operator passes to
// Thanos at no version (refuseThanosRulerNeverRead), workloadIdentity first,
// whose drop may leave an azureAd with no method refused, and last the other
// gates, of fields it only drops. Where spec authors several fields below
// their versions, refusing or dropping, all are refused at once, ahead of the
// rest, with no consequence claimed for any (refuseVersionMisses): that order
// is the kind's, not the operator's.
func refuseThanosRulerAtVersion(spec *monitoringv1.ThanosRulerSpec, v semver.Version, at string) error {
	// A label name the operator refuses at the equivalent Prometheus version,
	// and an azureAd whose only method is the workloadIdentity it never
	// passes, are refused at every Thanos version, so a version a later text
	// names cannot clear them: they come before any text that names one.
	if err := refuseThanosRulerRelabelLabelNames(spec, v, at); err != nil {
		return err
	}
	if anyOf(spec.RemoteWrite, thanosRulerWorkloadIdentityOnly) {
		return refuseThanosRulerWorkloadIdentityOnly(v)
	}
	if misses := gateMisses(spec, v, at, "Thanos", gatesOf(thanosRulerAllVersionGates)); len(misses) > 1 {
		return refuseVersionMisses(misses, authoredRange(spec, gatesOf(thanosRulerAllVersionGates), nil), at, "version")
	}
	var refusing, dropping []versionGate[monitoringv1.ThanosRulerSpec]
	for _, g := range gatesOf(thanosRulerAllVersionGates) {
		if thanosRulerRefusingGate(g.path) {
			refusing = append(refusing, g)
		} else {
			dropping = append(dropping, g)
		}
	}
	if err := refuseVersionGates(spec, v, at, "Thanos", refusing); err != nil {
		return err
	}
	if err := refuseAzureADWithoutMethod(spec.RemoteWrite, thanosRulerAzureADMethodsAt(v)+" (the operator does not pass workloadIdentity to Thanos)"); err != nil {
		return err
	}
	if err := refuseThanosRulerNeverRead(spec); err != nil {
		return err
	}
	return refuseVersionGates(spec, v, at, "Thanos", dropping)
}

// thanosRulerWorkloadIdentityOnly reports whether an entry's azureAd names
// workloadIdentity and no other authentication method: the operator does not
// pass workloadIdentity to Thanos, so it refuses the entry at every version.
func thanosRulerWorkloadIdentityOnly(r *monitoringv1.RemoteWriteSpec) bool {
	a := r.AzureAD
	return a != nil && a.WorkloadIdentity != nil && a.ManagedIdentity == nil && a.OAuth == nil && a.SDK == nil
}

// thanosRulerRefusingGate reports whether the gate of path is one whose miss
// leads the operator to refuse the object at reconcile, or may: remoteWrite
// itself, every gate of an entry's azureAd and googleIAM and every relabeling
// action the operator's validator refuses below its version.
func thanosRulerRefusingGate(path string) bool {
	return path == "remoteWrite" || path == "remoteWrite[].googleIAM" || strings.HasPrefix(path, "remoteWrite[].azureAd") || strings.HasPrefix(path, "remoteWrite[].writeRelabelConfigs[].action")
}

// thanosRulerAzureADMethodsAt names the authentication methods of azureAd the
// operator passes to Thanos at v, from 0.32.0 on, where the gate of azureAd
// admits one: a managed identity, needing a client id below 0.40.0, oauth,
// and sdk from 0.36.0 on (thanosRulerRemoteWriteGates).
func thanosRulerAzureADMethodsAt(v semver.Version) string {
	managed := "managedIdentity"
	if v.LT(semver.MustParse("0.40.0")) {
		managed = "managedIdentity with a clientId"
	}
	if v.LT(semver.MustParse("0.36.0")) {
		return managed + " or oauth"
	}
	return managed + ", oauth or sdk"
}
