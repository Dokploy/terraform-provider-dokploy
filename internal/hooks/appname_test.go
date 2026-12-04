package hooks

import "testing"

func TestStripAppNameSuffix(t *testing.T) {
	cases := map[string]string{
		"shop-db-a1b2c3":                     "shop-db",
		"web-x9y8z7":                         "web",
		"postgres-parse-online-pixel-0f3k2m": "postgres-parse-online-pixel",
		"noprefix":                           "noprefix",
		"short-abc":                          "short-abc",
		"upper-ABCDEF":                       "upper-ABCDEF",
		"-abcdef":                            "-abcdef",
		"my.app_name-zzzzzz":                 "my.app_name",
		"double-suffix-aaaaaa-bbbbbb":        "double-suffix-aaaaaa",
	}
	for in, want := range cases {
		if got := StripAppNameSuffix(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestAppNameHasPrefix(t *testing.T) {
	cases := []struct {
		appName, prefix string
		want            bool
	}{
		{"shop-a1b2c3", "shop", true},
		{"shop-server", "shop-server", true},
		{"shop-server-a1b2c3", "shop-server", true},
		{"shop-server", "shop", true},
		{"shop-server", "shop-s", false},
		{"shop-a1b2c3", "shop-a1b2c3", true},
		{"mydb-a1b2c3", "MyDB", false},
		{"shop-A1B2C3", "shop", false},
		{"shopx-a1b2c3", "shop", false},
	}
	for _, c := range cases {
		if got := AppNameHasPrefix(c.appName, c.prefix); got != c.want {
			t.Errorf("AppNameHasPrefix(%q, %q) = %v", c.appName, c.prefix, got)
		}
	}
}
