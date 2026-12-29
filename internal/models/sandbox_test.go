package models

import "testing"

func TestResolveSandbox(t *testing.T) {
	cases := []struct {
		name                      string
		override, project, global string
		want                      string
	}{
		{"all unset", "", "", "", "none"},
		{"project on, global unset", "", "on", "", "auto"},
		{"project auto, global unset", "", "auto", "", "none"},
		{"project auto follows global off", "", "auto", "none", "none"},
		{"project empty follows global off", "", "", "none", "none"},
		{"project auto follows global on", "", "auto", "auto", "auto"},
		{"project on beats global off", "", "on", "none", "auto"},
		{"project none beats global on", "", "none", "auto", "none"},
		{"legacy off means none", "", "off", "auto", "none"},
		{"legacy sandbox-exec follows global", "", "sandbox-exec", "none", "none"},
		{"project backend wins", "", "bwrap", "none", "bwrap"},
		{"global backend", "", "auto", "landlock", "landlock"},
		{"global legacy sandbox-exec", "", "auto", "sandbox-exec", "auto"},
		{"override none beats project on", "none", "on", "auto", "none"},
		{"override backend", "seatbelt", "none", "none", "seatbelt"},
	}
	for _, c := range cases {
		if got := ResolveSandbox(c.override, c.project, c.global); got != c.want {
			t.Errorf("%s: ResolveSandbox(%q,%q,%q) = %q, want %q", c.name, c.override, c.project, c.global, got, c.want)
		}
	}
}

func TestValidateSandbox(t *testing.T) {
	for _, v := range []string{"", "auto", "none", "off", "bwrap", "seatbelt", "landlock", "sandbox-exec"} {
		if err := ValidateGlobalSandbox(v); err != nil {
			t.Errorf("global %q: unexpected error %v", v, err)
		}
	}
	for _, v := range []string{"", "auto", "on", "none", "off", "bwrap", "inherit"} {
		if err := ValidateProjectSandbox(v); err != nil {
			t.Errorf("project %q: unexpected error %v", v, err)
		}
	}
	for _, v := range []string{"docker", "yes please"} {
		if ValidateGlobalSandbox(v) == nil || ValidateProjectSandbox(v) == nil {
			t.Errorf("%q: expected an error", v)
		}
	}
}

func TestCanonicalProjectSandbox(t *testing.T) {
	cases := map[string]string{"": "auto", "inherit": "auto", "auto": "auto", "on": "on", "off": "none", "none": "none", "bwrap": "bwrap"}
	for in, want := range cases {
		if got := CanonicalProjectSandbox(in); got != want {
			t.Errorf("CanonicalProjectSandbox(%q) = %q, want %q", in, got, want)
		}
	}
}
