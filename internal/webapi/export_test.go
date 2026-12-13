package webapi

import "net/http"

// WriteErrForTest exposes writeErr for black-box guardrail tests in package webapi_test.
func WriteErrForTest(w http.ResponseWriter, err error) {
	writeErr(w, err)
}
