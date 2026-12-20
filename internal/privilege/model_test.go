package privilege

import "testing"

func TestNormalizeIdentity(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "empty defaults to original", raw: "", want: IdentityOriginal},
		{name: "original", raw: IdentityOriginal, want: IdentityOriginal},
		{name: "elevated", raw: IdentityElevated, want: IdentityElevated},
		{name: "current removed", raw: "current", wantErr: true},
		{name: "unknown", raw: "invalid", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeIdentity(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeIdentity(%q) error = nil, want error", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeIdentity(%q) error = %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeIdentity(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNilCommandMetaDefaultsToOriginal(t *testing.T) {
	var meta *CommandMeta
	got := meta.AsResponse()
	if got.RequestedIdentity != IdentityOriginal || got.EffectiveIdentity != IdentityOriginal {
		t.Errorf("nil CommandMeta identity = %q/%q, want %q/%q", got.RequestedIdentity, got.EffectiveIdentity, IdentityOriginal, IdentityOriginal)
	}
	if got.ExecutorKind != "native" {
		t.Errorf("nil CommandMeta executor = %q, want native", got.ExecutorKind)
	}
}

func TestCommandMetaAsResponsePreservesIdentityLabel(t *testing.T) {
	meta := &CommandMeta{
		RequestedIdentity: IdentityElevated,
		EffectiveIdentity: IdentityElevated,
		IdentityLabel:     `NT AUTHORITY\SYSTEM`,
		Elevated:          true,
		Scope:             "host",
		ExecutorKind:      ExecutorWindowsToken,
	}
	got := meta.AsResponse()
	if got.IdentityLabel != meta.IdentityLabel {
		t.Errorf("identity_label = %q, want %q", got.IdentityLabel, meta.IdentityLabel)
	}
}
