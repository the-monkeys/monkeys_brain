package topicsemantics

// SanitizeAuthorInput returns a shallow copy without server-owned discovery keys.
// It never changes authored fields or nested editor blocks, including unknown ones.
func SanitizeAuthorInput(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	copy := make(map[string]any, len(input))
	for key, value := range input {
		if key != "topic_semantics" && key != "topic_senses" {
			copy[key] = value
		}
	}
	return copy
}
