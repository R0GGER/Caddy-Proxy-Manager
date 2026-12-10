package auth

import (
	"testing"

	"cpm/internal/models"
)

func TestPolicyCheck(t *testing.T) {
	cases := []struct {
		p    Policy
		pw   string
		want bool
	}{
		{Policy{}, "elevenchars", false},
		{Policy{}, "twelve chars", true},
		{Policy{MinLength: 4}, "elevenchars", false},
		{Policy{MinLength: 16}, "fifteen chars!!", false},
		{Policy{MinLength: 16}, "sixteen chars!!!", true},
		{Policy{Complex: true}, "alllowercase12!", false},
		{Policy{Complex: true}, "NoDigitsHere!!", false},
		{Policy{Complex: true}, "NoSymbols1234", false},
		{Policy{Complex: true}, "Complete-Pass1", true},
		{Policy{}, "ééééééééééé", false},
	}
	for _, c := range cases {
		if got := c.p.Check(c.pw) == nil; got != c.want {
			t.Errorf("%+v %q: ok=%v, want %v", c.p, c.pw, got, c.want)
		}
	}
}

func TestPolicyOf(t *testing.T) {
	if p := PolicyOf(models.Settings{}); p.MinLength != 12 || p.Complex {
		t.Fatalf("default: %+v", p)
	}
	if p := PolicyOf(models.Settings{PasswordMinLength: 20, PasswordComplex: true}); p.MinLength != 20 || !p.Complex {
		t.Fatalf("set: %+v", p)
	}
}
