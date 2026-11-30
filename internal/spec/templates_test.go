package spec

import (
	"strings"
	"testing"
)

// The committed cache is edited by hand as well as by Generate, so check
// it against the same direction rule Validate enforces.
func TestCommittedTemplatesHaveValidDirections(t *testing.T) {
	s, err := Load("../../templates/templates.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, fp := range s.Fingerprints() {
		sp, _ := s.Get(fp)
		if !sp.Direction.Valid() {
			t.Errorf("%s: direction %q is not valid", fp[:10], sp.Direction)
		}
	}
}

// One sender, one spelling: a bank's SMS can arrive under "Fidelity" and
// "fidelity", and generate keeps the spelling the cache already has.
func TestCommittedTemplatesSpellEachSenderOneWay(t *testing.T) {
	s, err := Load("../../templates/templates.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, fp := range s.Fingerprints() {
		sp, _ := s.Get(fp)
		key := strings.ToLower(sp.Sender)
		first, ok := seen[key]
		if !ok {
			seen[key] = sp.Sender
		} else if first != sp.Sender {
			t.Errorf("%s: sender %q, but other templates spell it %q", fp[:10], sp.Sender, first)
		}
	}
}

func TestSenderSpelling(t *testing.T) {
	s := NewStore()
	s.Put(Spec{Fingerprint: "a", Sender: "Fidelity"})
	for in, want := range map[string]string{"fidelity": "Fidelity", "FIDELITY": "Fidelity", "Ecobank": "Ecobank"} {
		if got := s.SenderSpelling(in); got != want {
			t.Errorf("SenderSpelling(%q) = %q, want %q", in, got, want)
		}
	}
}
