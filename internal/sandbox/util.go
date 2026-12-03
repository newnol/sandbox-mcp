package sandbox

import "encoding/json"

// jsonMarshal is a small indirection so engine code does not import encoding
// directly in multiple places.
func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
