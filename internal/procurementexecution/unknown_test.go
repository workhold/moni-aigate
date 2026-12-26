package procurementexecution

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestUnknownOutcomeKeepsCausePrivate(t *testing.T) {
	const code = "procurement_outcome_unknown"
	cause := errors.New("private diagnostic")
	unknown := &UnknownOutcome{cause: cause}
	if unknown.Error() != code || unknown.PublicCode() != code || !errors.Is(unknown, cause) {
		t.Fatal("unknown outcome lost its public code or underlying cause")
	}
	for _, value := range []any{unknown, *unknown, []any{unknown}, struct{ Unknown *UnknownOutcome }{unknown}} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			if strings.Contains(fmt.Sprintf(format, value), "private") {
				t.Fatalf("unknown outcome exposed its cause with %s", format)
			}
		}
		body, err := json.Marshal(value)
		if err != nil || !strings.Contains(string(body), code) || strings.Contains(string(body), "private") {
			t.Fatal("unknown outcome did not serialize as a public code")
		}
	}
	body, err := unknown.MarshalText()
	if err != nil || string(body) != code {
		t.Fatal("unknown text encoding changed")
	}
}
