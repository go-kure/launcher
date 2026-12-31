// Package classrepair words what a person is told to do about a class the
// Cluster Profile lacks.
package classrepair

// AddDefault says to add a class of kind where none is named: a build does not
// take a class for being the only one, so it has to be the default.
func AddDefault(kind string) string {
	return "add a " + kind + " class with `default: true` under spec.classes in the cluster profile"
}
