package checker_test

import (
	"strings"
	"testing"
)

func TestEnumMembers(t *testing.T) {
	prefix := "import std\nenum Color { Red Green Blue }\nenum Size { Small Large }\n"
	wrap := func(body string) string {
		return prefix + "func main(): int {\n  " + body + "\n  return 0\n}\n"
	}
	ok := []string{
		"let c: Color = Color.Green",
		"var c = Color.Red\n  c = Color.Blue",
		"let b = Color.Red == Color.Blue",
		"let b = Color.Red != Color.Blue",
		"let n: int = (int)Color.Blue",
		"let s = \"c=\" + Color.Red",
		"let s = \"${Color.Red}\"",
		"std.io.println(Color.Red)",
		"let a: array<Color> = [Color.Red, Color.Green]",
		"let Color = 5\n  let x = Color + 1", // a variable shadows the enum
	}
	for _, body := range ok {
		if err := checkSource(t, wrap(body)); err != nil {
			t.Errorf("%q: unexpected error: %v", body, err)
		}
	}
	bad := map[string]string{
		"let c = Color.Purple":            `enum Color has no member "Purple"`,
		"let b = Color.Red < Color.Blue":  "operator < is not defined on enum values",
		"let x = Color.Red + 1":           "operator + is not defined on enum values",
		"let b = Color.Red == 0":          "cannot compare Color with int",
		"let b = Color.Red == Size.Small": "cannot compare Color with Size",
		"let c: Color = 1":                "cannot assign int to Color",
		"let n: int = Color.Red":          "cannot assign Color to int",
		"let c = (Color)1":                "cannot cast int to Color",
	}
	for body, want := range bad {
		err := checkSource(t, wrap(body))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: expected error containing %q, got %v", body, want, err)
		}
	}
	if err := checkSource(t, "enum E { A B A }\nfunc main(): int { return 0 }\n"); err == nil || !strings.Contains(err.Error(), "duplicate member A in enum E") {
		t.Errorf("duplicate member: got %v", err)
	}
}
