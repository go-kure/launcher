package components

// RawExplicitSecretComponents lists the typed component of each row of
// rawExplicitSecretChecks, for the external tests.
func RawExplicitSecretComponents() []string {
	out := make([]string, 0, len(rawExplicitSecretChecks))
	for _, row := range rawExplicitSecretChecks {
		out = append(out, row.component)
	}
	return out
}
