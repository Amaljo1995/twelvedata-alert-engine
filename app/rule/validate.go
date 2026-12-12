package rule

import (
	"encoding/json"
	"fmt"
)

// validateCreateJSON checks JSON field types before Create, so wrong types
// return field-named 400s instead of silent zero values or "malformed JSON".
func validateCreateJSON(body []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("malformed JSON")
	}
	if nameRaw, ok := raw["name"]; ok {
		var name string
		if err := json.Unmarshal(nameRaw, &name); err != nil {
			return fmt.Errorf("name: expected string")
		}
	}
	if symRaw, ok := raw["symbols"]; ok {
		var arr []json.RawMessage
		if err := json.Unmarshal(symRaw, &arr); err != nil {
			return fmt.Errorf("symbols: expected array")
		}
	} else {
		return fmt.Errorf("symbols: expected array")
	}
	if condRaw, ok := raw["condition"]; ok {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(condRaw, &obj); err != nil {
			return fmt.Errorf("condition: expected object")
		}
	}
	return nil
}
