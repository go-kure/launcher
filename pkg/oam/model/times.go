package model

import (
	"strings"
	"sync"
	"time"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/interpreter"
)

// The zone of the machine that evaluates can reach a result in two ways, so a package would not
// build the same on every machine. A time read from a text, by timestamp() or by the YAML decoder,
// has the zone of the machine where the offset of the text is the offset of that zone, and a sum
// then follows the summer time of the machine. A time function of cel-go reads a zone name from
// the zone files of the machine. The adapter and the two nodes below close these.

// offsetZones holds one zone for each offset. A map key that is a timestamp is found only by a
// time of the same zone value, so two times of one offset share it.
var offsetZones sync.Map // int, the offset in seconds, to *time.Location

// atWrittenOffset gives t the zone of its own offset and nothing else: UTC for the offset zero.
func atWrittenOffset(t time.Time) time.Time {
	_, offset := t.Zone()
	if offset == 0 {
		return t.UTC()
	}
	zone, ok := offsetZones.Load(offset)
	if !ok {
		zone, _ = offsetZones.LoadOrStore(offset, time.FixedZone("", offset))
	}
	return t.In(zone.(*time.Location))
}

// offsetAdapter is the type adapter of the environment. A property or a default can hold a
// time.Time: YAML reads an unquoted timestamp as one, in the zone of the machine where its offset
// is that zone's. An expression reads it at its written offset, also inside a list or a map.
type offsetAdapter struct{ types.Adapter }

func (a offsetAdapter) NativeToValue(v any) ref.Val {
	switch x := v.(type) {
	case time.Time:
		return types.Timestamp{Time: atWrittenOffset(x)}
	case map[string]any:
		return types.NewStringInterfaceMap(a, x)
	case map[any]any:
		// a key is looked up as the Go value it is, so a time key takes the zone too
		keyed := make(map[any]any, len(x))
		for k, item := range x {
			if t, ok := k.(time.Time); ok {
				k = atWrittenOffset(t)
			}
			keyed[k] = item
		}
		if len(keyed) < len(x) {
			return types.NewErr("a map holds one time as two of its keys")
		}
		return types.NewDynamicMap(a, keyed)
	case []any:
		return types.NewDynamicList(a, x)
	}
	return a.Adapter.NativeToValue(v)
}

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
		return types.Timestamp{Time: atWrittenOffset(t.Time)}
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
