package kurel

// claimKind is a kind component of type typ.
func claimKind(name, typ, properties string) string {
	return `    - name: ` + name + `
      type: ` + typ + `
      properties:
` + properties
}
