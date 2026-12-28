package claude

import (
	"encoding/json"
	"testing"
)

// The controller tells a Claude Code that gives no date of the login's end
// (before 2.1.318) from one that knows none.
func TestAuthLoginExpiresAt(t *testing.T) {
	for in, want := range map[string]string{
		`{"loggedIn":true}`:                                             "",
		`{"loggedIn":true,"loginExpiresAt":null}`:                       "null",
		`{"loggedIn":true,"loginExpiresAt":"2027-01-04T02:43:11.334Z"}`: `"2027-01-04T02:43:11.334Z"`,
	} {
		var a Auth
		if err := json.Unmarshal([]byte(in), &a); err != nil {
			t.Fatal(err)
		}
		if string(a.LoginExpiresAt) != want || (a.LoginExpiresAt == nil) != (want == "") {
			t.Errorf("%s: got %q", in, a.LoginExpiresAt)
		}
	}
}
