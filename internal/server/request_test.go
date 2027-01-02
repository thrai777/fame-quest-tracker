package server

import "testing"

// TestFieldPresenceChecks pins the missing/null distinction the
// generated request types cannot express, including the
// duplicate-key and case-variant resolution encoding/json
// applies to the struct decode.
func TestFieldPresenceChecks(t *testing.T) {
	required := []struct {
		body string
		want bool
	}{
		{`{"total":0}`, true},
		{`{}`, false},
		{`{"total":null}`, false},
		{`null`, false},
		{`{"TOTAL":5}`, true},
		{`{"total":null,"total":5}`, true},
		{`{"total":5,"total":null}`, false},
		{`{"total":null,"TOTAL":5}`, true},
	}
	for _, tc := range required {
		if got := hasRequiredFields([]byte(tc.body), "total"); got != tc.want {
			t.Errorf("hasRequiredFields(%s) = %v; want %v", tc.body, got, tc.want)
		}
	}
	nullField := []struct {
		body string
		want bool
	}{
		{`{"status":"completed"}`, false},
		{`{}`, false},
		{`{"status":null}`, true},
		{`{"Status":null}`, true},
		{`{"status":null,"status":"completed"}`, false},
		{`{"status":"completed","status":null}`, true},
		{`null`, false},
	}
	for _, tc := range nullField {
		if got := hasNullField([]byte(tc.body), "status"); got != tc.want {
			t.Errorf("hasNullField(%s) = %v; want %v", tc.body, got, tc.want)
		}
	}
}
