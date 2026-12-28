package project_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackedengineer/twixt/internal/project"
)

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Acme":                  "Acme",
		"  Acme \t\n  Stores ":  "Acme Stores",
		"Ben & Jerry's (India)": "Ben & Jerry's (India)",
		"St. John Clinic":       "St. John Clinic",
		"Studio 2027":           "Studio 2027",
		"स्वाद किचन":            "स्वाद किचन",
		"Café Über":             "Café Über",
		strings.Repeat("é", 40): strings.Repeat("é", 40),
	} {
		if got, err := project.CleanName(in); err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]error{
		"":                       project.ErrNameLength,
		" \n ":                   project.ErrNameLength,
		strings.Repeat("a", 41):  project.ErrNameLength,
		"evil.example":           project.ErrNameContent,
		"Visit evil.example now": project.ErrNameContent,
		"https://evil":           project.ErrNameContent,
		"help@evil":              project.ErrNameContent,
		"evil。example":           project.ErrNameContent, // an ideographic full stop also makes a link
		"Call 98765 43210":       project.ErrNameContent,
		"Call ٩٨٧٦٥":             project.ErrNameContent, // digits in any script
		"123":                    project.ErrNameContent,
		"<b>Acme</b>":            project.ErrNameContent,
		"Acme\u202eemca":         project.ErrNameContent, // reverses the text after it
		"Ac\u200bme":             project.ErrNameContent, // invisible
		"Acme\x00":               project.ErrNameContent,
		"Acme \xff":              project.ErrNameContent,
	} {
		if got, err := project.CleanName(in); !errors.Is(err, want) {
			t.Errorf("CleanName(%q) = %q, %v; want %v", in, got, err, want)
		}
	}
}

func TestPublicNameHidesNamesNobodyChoseOrMayShow(t *testing.T) {
	for in, want := range map[string]string{
		"Acme": "Acme", project.DefaultName: "", "my first project": "", "evil.example": "", strings.Repeat("a", 120): "",
	} {
		if got := project.PublicName(in); got != want {
			t.Errorf("PublicName(%q) = %q, want %q", in, got, want)
		}
	}
}
