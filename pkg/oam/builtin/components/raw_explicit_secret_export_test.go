package components

// VMKeyRow is one writer of vm_common.go that prints a map key or a header name,
// as a raw object of the kind: its spec, the path the refusal must name and the
// text it must not hold (vmKeyCases).
type VMKeyRow struct {
	Name, Component, Kind string
	Spec                  map[string]any
	Want                  string
	Absent                []string
}

// VMKeyRows lists the rows of vmKeyCases for the external tests.
func VMKeyRows() []VMKeyRow {
	var out []VMKeyRow
	for _, c := range vmKeyCases() {
		out = append(out, VMKeyRow{c.name, c.typ, c.kind, c.props, c.want, c.absent})
	}
	return out
}

// RawExplicitSecretComponents lists the typed component of each row of
// rawExplicitSecretChecks, for the external tests.
func RawExplicitSecretComponents() []string {
	out := make([]string, 0, len(rawExplicitSecretChecks))
	for _, row := range rawExplicitSecretChecks {
		out = append(out, row.component)
	}
	return out
}
