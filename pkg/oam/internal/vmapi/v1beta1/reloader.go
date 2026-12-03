package v1beta1

// HasAnyRule reports whether the config holds an aggregation rule or names the
// config map that does: the operator's StreamAggrConfig.HasAnyRule at v0.76.0.
func (config *StreamAggrConfig) HasAnyRule() bool {
	return config != nil && (len(config.Rules) > 0 || config.RuleConfigMap != nil)
}

// HasConfigReloader reports whether the operator starts a config-reloader
// container for the VMSingle: its VMSingle.HasConfigReloader at v0.76.0, which
// is true when ingestOnlyMode is false (absent reads as true), or any relabel
// rule, or any stream-aggregation rule is set. Where it is false the reloader's
// image is never pulled.
func (s *VMSingleSpec) HasConfigReloader() bool {
	ingestOnly := s.IngestOnlyMode == nil || *s.IngestOnlyMode
	hasRelabel := s.RelabelConfig != nil || len(s.InlineRelabelConfig) > 0
	return !ingestOnly || hasRelabel || s.StreamAggrConfig.HasAnyRule()
}
