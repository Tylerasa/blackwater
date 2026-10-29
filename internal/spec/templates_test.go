package spec

import "testing"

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
