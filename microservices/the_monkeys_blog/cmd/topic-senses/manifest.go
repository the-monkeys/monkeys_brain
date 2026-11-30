package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/the-monkeys/the_monkeys/common/topicregistry"
)

const maxManifestBytes = 2 << 20
const maxDefinitions = 1000

var errManifest = errors.New("invalid topic sense manifest")
var slugPattern = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")
var taxonomyPattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]*$")

func readManifest(reader io.Reader) ([]manifestEntry, error) {
	raw, err := io.ReadAll(io.LimitReader(reader, maxManifestBytes+1))
	if err != nil || len(raw) > maxManifestBytes || !utf8.Valid(raw) {
		return nil, errManifest
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if uniqueJSONValue(decoder, 0) != nil {
		return nil, errManifest
	}
	if _, err = decoder.Token(); err != io.EOF {
		return nil, errManifest
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil || len(root) != 1 || root["definitions"] == nil {
		return nil, errManifest
	}
	var rows []json.RawMessage
	if json.Unmarshal(root["definitions"], &rows) != nil || len(rows) < 1 || len(rows) > maxDefinitions {
		return nil, errManifest
	}
	out := make([]manifestEntry, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		var fields map[string]json.RawMessage
		if json.Unmarshal(row, &fields) != nil || len(fields) != 2 || fields["definition"] == nil || fields["expected_version"] == nil || bytes.Equal(bytes.TrimSpace(fields["expected_version"]), []byte("null")) {
			return nil, errManifest
		}
		var entry manifestEntry
		if json.Unmarshal(fields["expected_version"], &entry.ExpectedVersion) != nil || entry.ExpectedVersion < 0 || entry.ExpectedVersion == math.MaxInt64 {
			return nil, errManifest
		}
		var definitionFields map[string]json.RawMessage
		if json.Unmarshal(fields["definition"], &definitionFields) != nil || len(definitionFields) != 7 {
			return nil, errManifest
		}
		for _, key := range []string{"topic_id", "sense_slug", "display_label", "category", "definition", "taxonomy_version", "active"} {
			if definitionFields[key] == nil || bytes.Equal(bytes.TrimSpace(definitionFields[key]), []byte("null")) {
				return nil, errManifest
			}
		}
		if json.Unmarshal(fields["definition"], &entry.Definition) != nil {
			return nil, errManifest
		}
		entry.Definition, err = validateDefinition(entry.Definition)
		if err != nil {
			return nil, errManifest
		}
		identity, _ := json.Marshal([]any{entry.Definition.TopicID, entry.Definition.SenseSlug})
		key := string(identity)
		if seen[key] {
			return nil, errManifest
		}
		seen[key] = true
		out = append(out, entry)
	}
	return out, nil
}

// Match the registry's explicit management contract before opening any DB.
// Store.Upsert remains the authoritative validator/CAS inside its own transaction.
func validateDefinition(d topicregistry.Definition) (topicregistry.Definition, error) {
	if len(d.Definition) > 4096 {
		return d, errManifest
	}
	if d.TopicID <= 0 || d.TopicID > math.MaxInt32 || len(d.SenseSlug) > 80 || !slugPattern.MatchString(d.SenseSlug) || len(d.TaxonomyVersion) > 64 || !taxonomyPattern.MatchString(d.TaxonomyVersion) {
		return d, errManifest
	}
	for _, field := range []struct {
		text      *string
		max       int
		multiline bool
	}{{&d.DisplayLabel, 160, false}, {&d.Category, 100, false}, {&d.Definition, 4000, true}} {
		value := strings.TrimSpace(*field.text)
		count := utf8.RuneCountInString(value)
		meaningful := false
		if !utf8.ValidString(value) || count < 1 || count > field.max {
			return d, errManifest
		}
		for _, r := range value {
			if unicode.IsControl(r) && !(field.multiline && (r == '\n' || r == '\t')) {
				return d, errManifest
			}
			meaningful = meaningful || unicode.IsLetter(r) || unicode.IsNumber(r)
		}
		if !meaningful {
			return d, errManifest
		}
		*field.text = value
	}
	return d, nil
}
func uniqueJSONValue(decoder *json.Decoder, depth int) error {
	if depth > 32 {
		return errManifest
	}
	token, err := decoder.Token()
	if err != nil {
		return errManifest
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		keys := map[string]bool{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return errManifest
			}
			name, ok := key.(string)
			if !ok || keys[name] {
				return errManifest
			}
			keys[name] = true
			if uniqueJSONValue(decoder, depth+1) != nil {
				return errManifest
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim('}') {
			return errManifest
		}
	case '[':
		for decoder.More() {
			if uniqueJSONValue(decoder, depth+1) != nil {
				return errManifest
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim(']') {
			return errManifest
		}
	default:
		return errManifest
	}
	return nil
}
