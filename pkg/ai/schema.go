package ai

// answerSchema is the JSON schema of the answer, for the servers that can force
// a model to follow one. parse still checks every answer.
var answerSchema = object(map[string]any{
	"category":   map[string]any{schemaType: "string", "enum": Categories},
	"root_cause": map[string]any{schemaType: "string"},
	"confidence": map[string]any{schemaType: "number"},
	"evidence":   list(map[string]any{schemaType: "string"}),
	"steps":      list(map[string]any{schemaType: "string"}),
	"changes": list(object(map[string]any{
		"key": map[string]any{schemaType: "string"},
		"to":  map[string]any{schemaType: "string"},
	}, "key", "to")),
}, "category", "root_cause", "confidence", "evidence", "steps", "changes")

const schemaType = "type"

func object(properties map[string]any, required ...string) map[string]any {
	return map[string]any{
		schemaType: "object", "properties": properties, "required": required, "additionalProperties": false,
	}
}

func list(items map[string]any) map[string]any {
	return map[string]any{schemaType: "array", "items": items}
}
