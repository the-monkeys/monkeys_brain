package topicsemantics

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// FingerprintAuthorContent compares only the complete authored blocks and exact
// tags. A public policy response can add ratings without changing this identity.
func FingerprintAuthorContent(value map[string]any) (string, error) {
	blog, ok := value["blog"].(map[string]any)
	if !ok {
		return "", ErrInvalidInput
	}
	blocks, ok := blog["blocks"].([]any)
	if !ok || blocks == nil {
		return "", ErrInvalidInput
	}
	tags := []string{}
	switch raw := value["tags"].(type) {
	case nil:
	case []string:
		tags = append(tags, raw...)
	case []any:
		for _, v := range raw {
			tag, ok := v.(string)
			if !ok {
				return "", ErrInvalidInput
			}
			tags = append(tags, tag)
		}
	default:
		return "", ErrInvalidInput
	}
	if len(tags) > 64 {
		return "", ErrInvalidInput
	}
	body, err := json.Marshal(struct {
		Blocks []any
		Tags   []string
	}{blocks, tags})
	if err != nil || len(body) > 2<<20 {
		return "", ErrInvalidInput
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// ParseArticleJSON is a bounded strict JSON parser, not an access decision.
func ParseArticleJSON(body []byte) (map[string]any, error) {
	if len(body) > 4<<20 {
		return nil, ErrInvalidResponse
	}
	var value map[string]any
	if decodeUniqueJSON(body, &value, false) != nil || value == nil {
		return nil, ErrInvalidResponse
	}
	return value, nil
}
