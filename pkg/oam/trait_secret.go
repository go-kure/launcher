package oam

// What the engine gives the `secret` trait beside its properties
// (go-kure/launcher#2078).

// literalSecretData holds values a lowering rule gives a `secret` trait. It
// keeps them behind a function: a printer, one that follows pointers and reads
// unexported fields included, writes an address and no value.
type literalSecretData struct{ read func() map[string]any }

// SetLiteralSecretData gives a `secret` trait that a lowering rule builds the
// values of the Secret to write, key to string: the trait then writes that
// Secret and declares no keys. It is not a property: no document can write it,
// and no refusal or report prints it. The engine resolves no class for such a
// trait. A rule's input properties are kept while a provenance report is built,
// so a rule that makes a secret value passes it on as literal data and never as
// a property of what it emits.
//
// The values are carried beside the properties, so copy the trait and do not
// rebuild it: a new Trait made from Type and Properties loses them, and is
// refused for declaring no key.
func (t *Trait) SetLiteralSecretData(data map[string]any) {
	t.literal = &literalSecretData{read: func() map[string]any { return data }}
}

// LiteralSecretData returns what SetLiteralSecretData set.
func (t Trait) LiteralSecretData() (map[string]any, bool) {
	if t.literal == nil {
		return nil, false
	}
	return t.literal.read(), true
}

// ApplicationName is the name of the application the trait is applied in, set
// on the copy the Transformer hands a handler's Apply and "" on any other.
func (t Trait) ApplicationName() string { return t.selectors.application }

// RunState returns the value this transform keeps under key, and makes it with
// newState the first time a trait asks, as LoweringContext.RunState does for a
// rule. A handler keeps there what the traits of one application share. On a
// trait built outside a transform there is no run, and every call gets a new
// value.
func (t Trait) RunState(key any, newState func() any) any {
	if t.naming == nil || t.naming.resolver == nil {
		return newState()
	}
	r := t.naming.resolver
	if v, ok := r.runState[key]; ok {
		return v
	}
	if r.runState == nil {
		r.runState = map[any]any{}
	}
	v := newState()
	r.runState[key] = v
	return v
}

// applicationScoped is implemented by the config of an object that belongs to
// the application and to no component, such as the ExternalSecret the traits of
// several components share: it carries the application labels only, and no
// trait of a component decorates it.
type applicationScoped interface {
	ApplicationScoped() bool
}

// isApplicationScoped reports whether cfg states that it belongs to the
// application as a whole.
func isApplicationScoped(cfg any) bool {
	s, ok := cfg.(applicationScoped)
	return ok && s.ApplicationScoped()
}
