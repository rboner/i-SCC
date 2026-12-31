package audience

import (
	"bytes"
	"encoding/json"

	"github.com/rboner/i-SCC/backend/internal/broker"
	"github.com/rboner/i-SCC/backend/internal/catalog"
	"github.com/rboner/i-SCC/backend/internal/segment"
)

// The roles a phrase of a brief can have.
const (
	RoleAudience = "audience"
	RoleOffer    = "offer"
	RoleTone     = "tone"
	RoleChannel  = "channel"
	RoleOther    = "other"
)

// The verdicts on a phrase about the audience.
const (
	Mapped      = "mapped"
	Unsupported = "unsupported"
	Unclear     = "unclear"
)

// EveryoneID is what the phrase that means every customer points to, in the
// place of a condition.
const EveryoneID = "everyone"

// Schema is the form of the answer. It says which fields there are and which
// words they may hold, and leaves everything else to the checks: the API
// does not enforce the length of a string or the range of a number.
//
// The values of an attribute and the category of an event are plain strings,
// and not lists of the catalogue's values. With a list the model would have
// to put a label it does not find there onto some value that is, and nobody
// would see that it was one the catalogue does not have.
//
// Each type of condition has a form of its own, because the rule language
// refuses a field that a type does not have. The verdict comes last in a
// phrase, after the note and the conditions it follows from.
func Schema() map[string]any {
	text := map[string]any{"type": "string"}
	orNull := func(kind string) map[string]any { return map[string]any{"type": []any{kind, "null"}} }
	one := func(words ...string) map[string]any {
		list := make([]any, len(words))
		for i, w := range words {
			list[i] = w
		}
		return map[string]any{"type": "string", "enum": list}
	}
	list := func(items map[string]any, least int) map[string]any {
		return map[string]any{"type": "array", "items": items, "minItems": least}
	}
	object := func(fields ...field) map[string]any {
		var properties inOrder
		required := []any{}
		for _, f := range fields {
			properties = append(properties, f)
			required = append(required, f.name)
		}
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}

	conditions := []any{
		object(field{"id", text}, field{"type", one(segment.Attribute)},
			field{"field", one(catalog.City, catalog.Language, catalog.LoyaltyTier)},
			field{"operator", one(segment.In, segment.NotIn)}, field{"values", list(text, 1)}),
		object(field{"id", text}, field{"type", one(segment.Number)},
			field{"field", one(segment.Age, segment.LifetimeSpend)},
			field{"operator", one(segment.AtLeast, segment.AtMost, segment.MoreThan, segment.LessThan)}, field{"value", map[string]any{"type": "integer"}}),
		object(field{"id", text}, field{"type", one(segment.Event)},
			field{"event", one(segment.Visit, segment.CartAdd, segment.Purchase)},
			field{"operator", one(segment.Happened, segment.NotHappened)},
			field{"within_days", orNull("integer")}, field{"min_count", orNull("integer")}, field{"category", orNull("string")}),
		object(field{"id", text}, field{"type", one(segment.CartAbandoned)}, field{"within_days", orNull("integer")}),
	}
	rule := object(field{"match", one(string(segment.All), string(segment.Any))},
		field{"conditions", list(map[string]any{"anyOf": conditions}, 1)})

	return object(
		field{"criteria", list(object(
			field{"source_phrase", text},
			field{"role", one(RoleAudience, RoleOffer, RoleTone, RoleChannel, RoleOther)},
			field{"note", text},
			field{"condition_ids", list(text, 0)},
			field{"verdict", one(Mapped, Unsupported, Unclear)},
		), 0)},
		field{"scope", one(string(segment.Filtered), string(segment.Everyone))},
		field{"rule", map[string]any{"anyOf": []any{rule, map[string]any{"type": "null"}}}},
		field{"channels", list(one(broker.SMS, broker.Email), 1)},
		field{"offer", object(field{"discount", orNull("string")}, field{"code", orNull("string")}, field{"ends", orNull("string")})},
	)
}

type field struct {
	name string
	form map[string]any
}

// inOrder is the fields of an object in the order in which they are to be
// written. The API writes the required fields of an answer in the order of
// the schema, and a Go map has none: its JSON is in the order of the
// alphabet, and the verdict on a phrase would come before what it follows
// from as soon as a field was renamed.
type inOrder []field

func (fields inOrder) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		name, err := json.Marshal(f.name)
		if err != nil {
			return nil, err
		}
		form, err := json.Marshal(f.form)
		if err != nil {
			return nil, err
		}
		b.Write(name)
		b.WriteByte(':')
		b.Write(form)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
