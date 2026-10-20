package components

import "testing"

func TestInitials(t *testing.T) {
	for name, want := range map[string]string{
		"Demo user":        "DU",
		"ada":              "A",
		"élise de la tour": "ÉD",
		"  ":               "",
	} {
		if got := Initials(name); got != want {
			t.Errorf("Initials(%q) = %q, want %q", name, got, want)
		}
	}
}
