package idempotency

import "testing"

func TestScopeValidationAndHash(t *testing.T) {
	valid := Scope{ActorID: 4, Method: "post", Path: "/v1/incidents", Key: "incident-2026-08"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid scope: %v", err)
	}
	if valid.Hash() == "" || valid.Hash() != valid.Hash() {
		t.Fatal("scope hash is unstable")
	}
	changed := valid
	changed.ActorID++
	if changed.Hash() == valid.Hash() {
		t.Fatal("actor scope ignored")
	}
	for _, bad := range []Scope{{}, {ActorID: 1, Method: "POST", Path: "v1/no-slash", Key: "abcdefgh"}, {ActorID: 1, Method: "POST", Path: "/x", Key: "short"}} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted bad scope: %+v", bad)
		}
	}
}

func TestRequestHashStableAcrossEquivalentValues(t *testing.T) {
	first, err := RequestHash(struct {
		A string `json:"a"`
	}{"value"})
	if err != nil {
		t.Fatalf("hash first: %v", err)
	}
	second, err := RequestHash(struct {
		A string `json:"a"`
	}{"value"})
	if err != nil || first != second {
		t.Fatalf("hash unstable: %s %s %v", first, second, err)
	}
}
