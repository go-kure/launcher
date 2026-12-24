package model

import (
	"strings"
	"time"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"
)

// cel-go reads two things from the machine that evaluates, so a package would not build the same
// on every machine. timestamp(string) gives a time of the zone of the machine where the offset of
// the text is the offset of that zone, and a sum then follows the summer time of the machine. A
// time function reads a zone name from the zone files of the machine. The two nodes below close
// both.

// writtenOffsetTime is timestamp(). Its result has a zone that is the offset of the text and
// nothing else.
type writtenOffsetTime struct{ interpreter.InterpretableCall }

func (e *writtenOffsetTime) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

// Exec runs cel-go's conversion, which reports its own cost.
func (e *writtenOffsetTime) Exec(f *interpreter.ExecutionFrame) ref.Val {
	v := e.InterpretableCall.Exec(f)
	if t, ok := v.(types.Timestamp); ok {
		_, offset := t.Zone()
		return types.Timestamp{Time: t.In(time.FixedZone("", offset))}
	}
	return v
}

// fixedZoneGetter is a time function with a zone argument. It takes 'UTC', the empty text and an
// offset, which cel-go tells from a name by its colon.
type fixedZoneGetter struct{ interpreter.InterpretableCall }

func (e *fixedZoneGetter) Eval(a interpreter.Activation) ref.Val {
	return interpreter.EvalActivation(a, e.Exec)
}

func (e *fixedZoneGetter) Exec(f *interpreter.ExecutionFrame) ref.Val {
	return execCall(f, e, func(vals []ref.Val) ref.Val {
		if zone, ok := vals[1].(types.String); ok && zone != "" && zone != "UTC" && !strings.Contains(string(zone), ":") {
			return types.NewErr("%s: the time zone name %.40q is not read, its rules differ between machines: write 'UTC' or an offset such as '+01:00'",
				e.Function(), string(zone))
		}
		t, ok := vals[0].(types.Timestamp)
		if !ok {
			return types.MaybeNoSuchOverloadErr(vals[0])
		}
		return t.Receive(e.Function(), e.OverloadID(), vals[1:])
	})
}
