package builtin

// MetadataRendering holds no rendering keys; ValidateAndApplyDefaults of the
// `metadata` trait rejects any key a ClusterProfile capability supplies. The
// labels and annotations are the author's, and the engine-owned `scope` is merged
// after the capability binding was chosen, so a rendered one could select nothing
// (go-kure/launcher#1912).
type MetadataRendering struct{}
