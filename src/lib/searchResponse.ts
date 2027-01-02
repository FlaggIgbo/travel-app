// TODO(@FlaggIgbo): [LeetCode Easy: Normalize Array Field]
//
// normalizeSearchResponse returns a shallow copy of `response` where
// `results` is guaranteed to be an Array.
//
// Why it matters: in production, when FlightClaw failed, the backend
// serialized a nil slice as `"results": null`. The Svelte UI then ran
// `searchResponse.results.length === 0` and crashed with:
//   TypeError: Cannot read properties of null (reading 'length')
//
// Example 1:
// Input:  response = { results: null, summary: "No flights" }
// Output: { results: [], summary: "No flights" }
//
// Example 2:
// Input:  response = { summary: "No flights" }  // results is undefined
// Output: { results: [], summary: "No flights" }
//
// Example 3:
// Input:  response = { results: [{ id: "1" }], summary: "Found 1" }
// Output: { results: [{ id: "1" }], summary: "Found 1" }
//
// Constraints:
//   - If `response.results` is already an Array (Array.isArray), keep it.
//   - Otherwise (null, undefined, non-array), replace it with [].
//   - Do not mutate the input `response` object.
export function normalizeSearchResponse<T extends { results?: unknown }>(
  response: T
): T & { results: unknown[] } {
  // Placeholder: returns `response` unchanged so the app still builds.
  return response as T & { results: unknown[] };
}
