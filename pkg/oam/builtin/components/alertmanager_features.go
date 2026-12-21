package components

import (
	"slices"
	"strings"

	"github.com/blang/semver/v4"
	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"

	"github.com/go-kure/launcher/pkg/errors"
)

// alertmanagerFeatureFlagsOfMinor are the names --enable-feature takes at one
// minor version of Alertmanager 0.x: its releases and prereleases take the
// same names.
type alertmanagerFeatureFlagsOfMinor struct {
	minor uint64
	names []string
}

// alertmanagerFeatureFlags are those names, by minor, from 0.27, the first the
// operator passes enableFeatures to (alertmanagerVersionGates), to 0.35.
//
// TestAlertmanagerFeatureFlags_MatchVendoredSource holds the table to
// Alertmanager's source: for each row, the names NewFlags takes in
// featurecontrol/featurecontrol.go of the minor's latest release, vendored by
// scripts/vendor-alertmanager-features.sh, are exactly the row's, and the
// vendored minors are exactly the rows'.
var alertmanagerFeatureFlags = []alertmanagerFeatureFlagsOfMinor{
	{27, []string{"classic-mode", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{28, []string{"auto-gomaxprocs", "auto-gomemlimit", "classic-mode", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{29, []string{"auto-gomaxprocs", "auto-gomemlimit", "classic-mode", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{30, []string{"auto-gomaxprocs", "auto-gomemlimit", "classic-mode", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{31, []string{"alert-names-in-metrics", "auto-gomaxprocs", "auto-gomemlimit", "classic-mode", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{32, []string{"alert-names-in-metrics", "auto-gomaxprocs", "auto-gomemlimit", "classic-mode", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{33, []string{"alert-names-in-metrics", "auto-gomemlimit", "classic-mode", "event-recorder", "group-key-in-metrics", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{34, []string{"alert-names-in-metrics", "auto-gomemlimit", "classic-mode", "event-recorder", "group-key-in-metrics", "receiver-name-in-metrics", "utf8-strict-mode"}},
	{35, []string{"alert-names-in-metrics", "auto-gomemlimit", "classic-mode", "event-recorder", "group-key-in-metrics", "muted-alerts-in-nflog", "receiver-name-in-metrics", "utf8-strict-mode"}},
}

// refuseUnusableAlertmanagerFeatures refuses an enableFeatures Alertmanager
// exits on at startup, at version, the version the operator runs (the spec's,
// or its default where unset), written in messages as at. The operator passes
// the list from 0.27.0 on, joined with ",", as --enable-feature
// (pkg/alertmanager/statefulset.go:311-315 at prometheus-operator v0.94.1).
// A list of one empty element joins to an empty value, which the operator
// writes as --enable-feature alone (BuildArgs, pkg/operator/argument.go:69-75
// there), and Alertmanager's flag parser (kingpin v2.4.0, flags.go:126-130,
// at every minor of the table) fails on a string flag without a value and
// exits (cmd/alertmanager/main.go:98 at v0.34.0), at any version. Alertmanager
// splits any other value on "," and fails on an element that is not a feature
// flag of its version, an empty one included, and on classic-mode with
// utf8-strict-mode (NewFlags, featurecontrol/featurecontrol.go:135-180 at
// v0.34.0), and then exits (cmd/alertmanager/main.go:104-108 at v0.34.0). So
// an element with a "," in it is read as two. The value is read as the kubelet
// passes it (alertmanagerFeatureElements): $$ as $, and an element a reference
// to an environment variable lies in, as $(AM_FEATURE), is left alone, as the
// kind cannot see what the kubelet expands it to; the other elements are
// judged, and classic-mode with utf8-strict-mode is refused where both are
// such elements. Below 0.27.0 the version gate
// has refused a nonempty list already; above the table's last minor the names
// are not known, and are not refused. No message names the value, as
// refuseUnservableExternalURL names none.
func refuseUnusableAlertmanagerFeatures(spec *monitoringv1.AlertmanagerSpec, version semver.Version, at string) error {
	if len(spec.EnableFeatures) == 0 {
		return nil
	}
	joined := strings.Join(spec.EnableFeatures, ",")
	if joined == "" {
		return errors.New("enableFeatures: one empty element: the Prometheus operator passes it as --enable-feature without a value, and Alertmanager exits at startup on a flag without its value; leave enableFeatures unset to enable no feature")
	}
	if version.Major != 0 {
		return nil
	}
	i := slices.IndexFunc(alertmanagerFeatureFlags, func(r alertmanagerFeatureFlagsOfMinor) bool { return r.minor == version.Minor })
	if i < 0 {
		return nil
	}
	names := alertmanagerFeatureFlags[i].names
	classic, utf8Strict := false, false
	for _, element := range alertmanagerFeatureElements(joined) {
		if element.touched {
			continue
		}
		name := element.name
		if !slices.Contains(names, name) {
			return errors.Errorf("enableFeatures: not a feature flag of Alertmanager 0.%d, at %s: the Prometheus operator passes the list joined with \",\" as --enable-feature, and Alertmanager exits at startup on an element it does not take, an empty one included; it takes %s", version.Minor, at, strings.Join(names, ", "))
		}
		classic = classic || name == "classic-mode"
		utf8Strict = utf8Strict || name == "utf8-strict-mode"
	}
	if classic && utf8Strict {
		return errors.New("enableFeatures: classic-mode with utf8-strict-mode: Alertmanager exits at startup on both; name one of them")
	}
	return nil
}

// alertmanagerFeatureElement is an element of the enableFeatures value
// Alertmanager splits on ",": its name as the kubelet passes it, or, where
// touched, an element a reference to an environment variable lies in, whose
// name the kind cannot see.
type alertmanagerFeatureElement struct {
	name    string
	touched bool
}

// alertmanagerFeatureElements returns the elements of joined, the list joined
// with ",", as Alertmanager splits the argument the kubelet passes it. The
// references are found in joined as a whole (kubeletArgumentParts) before it
// is split, as a reference spans the list's elements where its name holds a
// "," (tryReadVariableName reads to the first ")"), and a "," in what the
// kubelet expands a reference to lies in the touched element.
func alertmanagerFeatureElements(joined string) []alertmanagerFeatureElement {
	elements := []alertmanagerFeatureElement{{}}
	for _, p := range kubeletArgumentParts(joined) {
		if p.ref {
			elements[len(elements)-1].touched = true
			continue
		}
		for j, text := range strings.Split(p.text, ",") {
			if j > 0 {
				elements = append(elements, alertmanagerFeatureElement{})
			}
			elements[len(elements)-1].name += text
		}
	}
	return elements
}
