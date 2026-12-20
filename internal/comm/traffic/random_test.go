package traffic

import (
	"strings"
	"testing"
)

func TestRandomTrafficSpecValidationAndDefaults(t *testing.T) {
	var nilSpec *RandomTrafficSpec
	if err := nilSpec.Validate(); err != nil {
		t.Fatalf("nil spec should validate: %v", err)
	}
	spec := RandomTrafficSpec{Enabled: true}
	spec.Normalized()
	if spec.QueryParams != 1 || spec.NameLength != DefaultRandomNameLen || spec.ValueLength != DefaultRandomValueLen || spec.Alphabet != DefaultRandomAlphabet {
		t.Fatalf("unexpected defaults: %+v", spec)
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("default spec should validate: %v", err)
	}
	bad := []RandomTrafficSpec{
		{Enabled: true, QueryParams: -1, NameLength: 8, ValueLength: 8, Alphabet: "abc"},
		{Enabled: true, QueryParams: 9, NameLength: 8, ValueLength: 8, Alphabet: "abc"},
		{Enabled: true, QueryParams: 1, NameLength: 3, ValueLength: 8, Alphabet: "abc"},
		{Enabled: true, QueryParams: 1, NameLength: 8, ValueLength: 0, Alphabet: "abc"},
		{Enabled: true, QueryParams: 1, NameLength: 8, ValueLength: 8, Alphabet: "a"},
		{Enabled: true, QueryParams: 1, NameLength: 8, ValueLength: 8, Alphabet: "aba"},
		{Enabled: true, QueryParams: 1, NameLength: 8, ValueLength: 8, Alphabet: "ab c"},
	}
	for i, candidate := range bad {
		if err := candidate.Validate(); err == nil {
			t.Fatalf("case %d should reject: %+v", i, candidate)
		}
	}
}

func TestRandomTrafficSpecGenerateIsFreshAndWellFormed(t *testing.T) {
	spec := RandomTrafficSpec{
		Enabled: true, QueryParams: 2, Headers: 1, Cookies: 1,
		NameLength: 10, ValueLength: 16, Alphabet: "abcXYZ0123_-",
	}
	first, err := spec.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	second, err := spec.Generate()
	if err != nil {
		t.Fatalf("Generate second: %v", err)
	}
	if len(first.Query) != 2 || len(first.Headers) != 1 || len(first.Cookies) != 1 {
		t.Fatalf("unexpected noise counts: %+v", first)
	}
	seen := map[string]bool{}
	for _, group := range []map[string]string{first.Query, first.Headers, first.Cookies} {
		for name, value := range group {
			if len(name) != 10 || len(value) != 16 {
				t.Fatalf("unexpected name/value lengths: %q=%q", name, value)
			}
			if strings.ContainsAny(name+value, " \r\n") {
				t.Fatalf("noise contains unsafe characters: %q=%q", name, value)
			}
			for _, r := range name + value {
				if !strings.ContainsRune(spec.Alphabet, r) {
					t.Fatalf("symbol %q outside alphabet", r)
				}
			}
			key := strings.ToLower(name)
			if seen[key] {
				t.Fatalf("duplicate noise name %q", name)
			}
			seen[key] = true
		}
	}
	same := 0
	for name, value := range first.Query {
		if second.Query[name] == value {
			same++
		}
	}
	for name, value := range first.Headers {
		if second.Headers[name] == value {
			same++
		}
	}
	if same == len(first.Query)+len(first.Headers)+len(first.Cookies) {
		t.Fatal("two generated exchanges were identical; expected fresh random noise")
	}
	disabledSpec := RandomTrafficSpec{}
	disabled, err := disabledSpec.Generate()
	if err != nil || len(disabled.Query)+len(disabled.Headers)+len(disabled.Cookies) != 0 {
		t.Fatalf("disabled spec must generate no noise: %+v err=%v", disabled, err)
	}
}

func TestRandomTrafficDoesNotDriftContractHash(t *testing.T) {
	base := DefaultTrafficProfile()
	baseHash, err := base.ContractHash()
	if err != nil {
		t.Fatalf("base ContractHash: %v", err)
	}

	withDisabled := base
	withDisabled.Request.Random = &RandomTrafficSpec{Enabled: false, QueryParams: 2, Headers: 1, NameLength: 6, ValueLength: 10}
	norm := withDisabled.Normalized()
	if norm.Request.Random != nil {
		t.Fatalf("expected disabled random spec to normalize to nil, got %+v", norm.Request.Random)
	}
	disabledHash, err := withDisabled.ContractHash()
	if err != nil || disabledHash != baseHash {
		t.Fatalf("disabled random spec drifted ContractHash: got %q want %q err=%v", disabledHash, baseHash, err)
	}

	withEnabled := base
	withEnabled.Request.Random = &RandomTrafficSpec{Enabled: true, QueryParams: 2, Headers: 1, NameLength: 8, ValueLength: 12, Alphabet: DefaultRandomAlphabet}
	enabledHash, err := withEnabled.ContractHash()
	if err != nil || enabledHash != baseHash {
		t.Fatalf("client-only random noise must not drift server ContractHash: got %q want %q err=%v", enabledHash, baseHash, err)
	}
}
