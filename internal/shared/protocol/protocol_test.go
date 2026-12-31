package protocol

import "testing"

func TestValidName(t *testing.T) {
	for _, ok := range []string{"api-tests", "a", "x1"} {
		if ValidName(ok) != nil {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "-x", "Api", "a b", "a/b"} {
		if ValidName(bad) == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
}
