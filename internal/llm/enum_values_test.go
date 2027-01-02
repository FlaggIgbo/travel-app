package llm

import (
	"reflect"
	"testing"
)

func TestRemoveEmptyStrings(t *testing.T) {
	tests := []struct {
		name   string
		values []string
		want   []string
	}{
		{"leading empty", []string{"", "oneway", "roundtrip"}, []string{"oneway", "roundtrip"}},
		{"empties in the middle and end", []string{"Economy", "", "Business", ""}, []string{"Economy", "Business"}},
		{"only empties", []string{"", ""}, []string{}},
		{"nil input", nil, []string{}},
		{"no empties", []string{"exact", "flexible"}, []string{"exact", "flexible"}},
		{"space is not empty", []string{" ", ""}, []string{" "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := removeEmptyStrings(tc.values)
			if got == nil {
				t.Fatalf("removeEmptyStrings(%q) returned nil, want non-nil %q", tc.values, tc.want)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("removeEmptyStrings(%q) = %q, want %q", tc.values, got, tc.want)
			}
		})
	}
}

func TestRemoveEmptyStrings_DoesNotModifyInput(t *testing.T) {
	input := []string{"", "a", "", "b"}
	_ = removeEmptyStrings(input)
	want := []string{"", "a", "", "b"}
	if !reflect.DeepEqual(input, want) {
		t.Fatalf("input was modified: got %q, want %q", input, want)
	}
}

// The real production bug: Gemini rejects any enum that contains "".
func TestToGeminiSchema_FlightIntentHasNoEmptyEnumValues(t *testing.T) {
	gemini := flightSearchIntentSchema.ToGeminiSchema()
	props := gemini["properties"].(map[string]any)
	for name, raw := range props {
		prop := raw.(map[string]any)
		enum, ok := prop["enum"].([]string)
		if !ok {
			continue
		}
		for _, v := range enum {
			if v == "" {
				t.Fatalf("Gemini schema property %q has an empty enum value: %q", name, enum)
			}
		}
	}
}

// Our own validator must still accept "" for optional enum fields, because
// the prompt tells the model to send "" when the user did not specify a value.
func TestFlightIntentSchema_StillAcceptsEmptyEnumValue(t *testing.T) {
	raw := []byte(`{"origin":"","destination":"","departureDate":"","cabinClass":"","tripType":""}`)
	if err := flightSearchIntentSchema.Validate(raw); err != nil {
		t.Fatalf("expected empty cabinClass/tripType to be valid, got %v", err)
	}
}
