package oam

import "testing"

// authoredPassThroughComponentRule is checkedPassThroughComponentRule that asks for
// the components it emits to stay authored (AuthoredComponentEmitter,
// go-kure/launcher#1631): what it copies is the author's own, so the reserved key it
// carries is still the author's and is held to the refusal an authored one is.
type authoredPassThroughComponentRule struct {
	checkedPassThroughComponentRule
}

func (authoredPassThroughComponentRule) ComponentType() string { return "authored-pass-through" }

func (authoredPassThroughComponentRule) EmitsAuthoredComponents() bool { return true }

// TestTransform_AuthoredEmitterRulePassThroughOfReservedNullIsRejected: a rule that
// declares a schema and emits authored components has its emitted components checked
// for reserved keys before emission validation strips a null, as the plain kind's
// authored component is. Without the check the null is stripped and the key passes.
func TestTransform_AuthoredEmitterRulePassThroughOfReservedNullIsRejected(t *testing.T) {
	tr := reservedSinkTransformer()
	tr.RegisterComponentLowering(authoredPassThroughComponentRule{})

	_, err := tr.Transform(singleComponentApp("Application", "authored-pass-through", authoredReservedNull()), TransformContext{})
	expectReservedNullRefusedAtEmission(t, err, "component/authored-pass-through")
}

// TestTransform_CheckedRuleWithoutTheInterfaceKeepsItsSynthesizedOutput: the rule
// without the interface is unchanged: its output is the rule's own and passes.
func TestTransform_CheckedRuleWithoutTheInterfaceKeepsItsSynthesizedOutput(t *testing.T) {
	tr := reservedSinkTransformer()
	tr.RegisterComponentLowering(checkedPassThroughComponentRule{})

	if _, err := tr.Transform(singleComponentApp("Application", "checked-pass-through", authoredReservedNull()), TransformContext{}); err != nil {
		t.Fatalf("a schema-declaring rule's output is its own: %v", err)
	}
}
