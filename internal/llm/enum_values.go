package llm

// TODO(@FlaggIgbo): [LeetCode Easy: Remove Element]
//
// removeEmptyStrings returns a new slice that contains every value from
// `values` except the empty string "", keeping the original order.
//
// Why it matters: Gemini rejects a response schema whose enum contains ""
// (HTTP 400 "enum[0]: cannot be empty"), which forced every flight-intent
// parse in production to fall back to Ollama.
//
// Example 1:
// Input:  values = ["", "oneway", "roundtrip"]
// Output: ["oneway", "roundtrip"]
// Explanation: "" is dropped, the other values keep their order.
//
// Example 2:
// Input:  values = ["Economy", "", "Business", ""]
// Output: ["Economy", "Business"]
//
// Example 3:
// Input:  values = ["", ""]
// Output: []  (an empty, non-nil slice)
//
// Example 4:
// Input:  values = nil
// Output: []  (an empty, non-nil slice)
//
// Constraints:
//   - 0 <= len(values) <= 100
//   - Only the exact empty string "" is removed. " " (a space) is kept.
//   - Do not modify the caller's `values` slice (other code still reads it).
//   - Always return a non-nil slice.
func removeEmptyStrings(values []string) []string {
	// Placeholder: returns the input unchanged so the app keeps working.
	return values
}
