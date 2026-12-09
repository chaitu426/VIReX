package text

import "testing"

// An index built from nothing must survive Marshal/Unmarshal.
func TestEmptyRoundTrip(t *testing.T) {
	x := Build(nil)
	y, err := Unmarshal(x.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if y.NumTerms() != 0 {
		t.Fatal("want empty index")
	}
}
