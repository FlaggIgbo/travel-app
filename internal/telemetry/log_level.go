package telemetry

// TODO(@FlaggIgbo): [LeetCode Easy: Classify a Request]
//
// httpLogLevel returns the log level ("info", "warn", or "error") for one
// finished HTTP request.
//
// Inputs:
//   - status: the HTTP status code that was sent to the client.
//   - hasHandlerError: true if the handler attached an error with c.Error(...).
//
// Rules:
//  1. A server failure (status 500-599) is always "error".
//  2. A client mistake (status 400-499) is always "warn", even when the
//     handler attached an error. The client sent a bad request; our server
//     is healthy, so this should not page anyone.
//  3. Any other status is "error" if the handler attached an error
//     (something went wrong, even though the client got a success code).
//  4. Otherwise it is "info".
//
// Why it matters: in production, POST /api/llm/flights/search returned 422
// ("Missing required flight search fields") and was logged as "error" only
// because the handler called c.Error(...). That is normal user behavior.
//
// Example 1:
// Input:  status = 200, hasHandlerError = false
// Output: "info"
//
// Example 2:
// Input:  status = 422, hasHandlerError = true
// Output: "warn"
// Explanation: rule 2 wins over the attached error.
//
// Example 3:
// Input:  status = 502, hasHandlerError = false
// Output: "error"
//
// Example 4:
// Input:  status = 200, hasHandlerError = true
// Output: "error"
//
// Constraints:
//   - 100 <= status <= 599
//   - Return exactly one of: "info", "warn", "error".
func httpLogLevel(status int, hasHandlerError bool) string {
	// Placeholder: everything is "info" until implemented.
	return "info"
}
