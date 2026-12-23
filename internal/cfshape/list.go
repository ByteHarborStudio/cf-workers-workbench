package cfshape

import (
	"encoding/json"
	"errors"
)

// List accepts the official SDK's result array and the older named wrapper
// while rejecting an absent, null, ambiguous or malformed list.
func List[T any](data json.RawMessage, field string) ([]T, error) {
	var rows []T
	if json.Unmarshal(data, &rows) == nil && rows != nil {
		return rows, nil
	}
	var object map[string]json.RawMessage
	if field == "" || json.Unmarshal(data, &object) != nil {
		return nil, errors.New("invalid API result list")
	}
	raw, ok := object[field]
	if !ok || json.Unmarshal(raw, &rows) != nil || rows == nil {
		return nil, errors.New("missing API result list")
	}
	return rows, nil
}
