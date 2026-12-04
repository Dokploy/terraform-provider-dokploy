package provider

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"v0.31.8", "0.31.8", 0, true},
		{"v0.32.0", "0.31.8", 1, true},
		{"0.31.7", "0.31.8", -1, true},
		{"v1.0.0-canary.3", "0.31.8", 1, true},
		{"canary", "0.31.8", 0, false},
	}
	for _, c := range cases {
		got, ok := compareVersions(c.a, c.b)
		if got != c.want || ok != c.ok {
			t.Errorf("%s vs %s: got %d %v", c.a, c.b, got, ok)
		}
	}
}

func TestUserAgent(t *testing.T) {
	if got := userAgent("0.2.0", "1.0.0+pulumi-terraform-bridge"); got != "pulumi-dokploy/0.2.0" {
		t.Errorf("bridge: %q", got)
	}
	if got := userAgent("0.2.0", "1.11.4"); got != "terraform-provider-dokploy/0.2.0 (Terraform/1.11.4)" {
		t.Errorf("terraform: %q", got)
	}
}
