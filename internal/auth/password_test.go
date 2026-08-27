package auth

import (
	"errors"
	"testing"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	password := "CorrectHorse!2026"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := VerifyPassword(hash, password); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if VerifyPassword(hash, "WrongHorse!2026") == nil {
		t.Fatal("wrong password accepted")
	}
	if hash == password {
		t.Fatal("password was not hashed")
	}
}

func TestPasswordPolicy(t *testing.T) {
	for _, value := range []string{"short", "alllowercasepassword", "ALLUPPERCASE1234", "NoDigitsPassword!", " LeadingSpace1A"} {
		if err := ValidatePassword(value); err == nil {
			t.Errorf("accepted invalid password %q", value)
		}
	}
	if err := ValidatePassword("ValidPassword!2026"); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
}

func TestTokenHashIsDeterministicAndOpaque(t *testing.T) {
	plain, hash, err := NewToken()
	if err != nil {
		t.Fatalf("new token: %v", err)
	}
	if len(plain) < 40 || hash == plain || HashToken(plain) != hash {
		t.Fatalf("token properties invalid: %q %q", plain, hash)
	}
	if errors.Is(VerifyPassword("bad", "x"), nil) {
		t.Fatal("unexpected nil error")
	}
}
