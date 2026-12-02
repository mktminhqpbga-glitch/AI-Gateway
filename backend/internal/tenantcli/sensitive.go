package tenantcli

import (
	"strings"

	"github.com/MoeForge/moego/json"
)

var sensitiveJSONFields = map[string]bool{
	"authorization": true, "proxyauthorization": true, "cookie": true, "setcookie": true,
	"password": true, "passwd": true, "accesstoken": true, "refreshtoken": true,
	"apikey": true, "secretkey": true, "clientsecret": true, "privatekey": true,
	"bearertoken": true, "oauthtoken": true, "sessiontoken": true,
	"credentials": true,
}

func sensitiveKey(name string) bool {
	normalized := strings.ToLower(name)
	normalized = strings.NewReplacer("_", "", "-", "", " ", "", ".", "").Replace(normalized)
	return sensitiveJSONFields[normalized]
}

// Reject structured credentials before the request is written to the durable
// task database. The tenant API is not a provider-credential upload endpoint.
func containsSensitiveField(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for name, item := range v {
			if sensitiveKey(name) || containsSensitiveField(item) {
				return true
			}
		}
	case []any:
		for _, item := range v {
			if containsSensitiveField(item) {
				return true
			}
		}
	}
	return false
}

func validateStoredRequest(raw []byte) error {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return ErrInvalid
	}
	if containsSensitiveField(value) {
		return ErrInvalid
	}
	return nil
}

// Provider result JSON may include metadata. Strip well-known credential fields
// without changing the requested generated text, images or task IDs.
func redactJSONValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for name, item := range v {
			if sensitiveKey(name) {
				result[name] = "[REDACTED]"
			} else {
				result[name] = redactJSONValue(item)
			}
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = redactJSONValue(item)
		}
		return result
	default:
		return value
	}
}
func redactStoredJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return json.RawMessage(`null`)
	}
	sanitized, err := json.Marshal(redactJSONValue(value))
	if err != nil {
		return json.RawMessage(`null`)
	}
	return sanitized
}
