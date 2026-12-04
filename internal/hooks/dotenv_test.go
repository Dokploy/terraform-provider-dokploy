package hooks

import (
	"maps"
	"strings"
	"testing"
)

// Fixture and expectations from dotenv 16.4.5 tests/.env and test-parse.js.
const dotenvFixture = "BASIC=basic\n" +
	"\n" +
	"# previous line intentionally left blank\n" +
	"AFTER_LINE=after_line\n" +
	"EMPTY=\n" +
	"EMPTY_SINGLE_QUOTES=''\n" +
	"EMPTY_DOUBLE_QUOTES=\"\"\n" +
	"EMPTY_BACKTICKS=``\n" +
	"SINGLE_QUOTES='single_quotes'\n" +
	"SINGLE_QUOTES_SPACED='    single quotes    '\n" +
	"DOUBLE_QUOTES=\"double_quotes\"\n" +
	"DOUBLE_QUOTES_SPACED=\"    double quotes    \"\n" +
	"DOUBLE_QUOTES_INSIDE_SINGLE='double \"quotes\" work inside single quotes'\n" +
	"DOUBLE_QUOTES_WITH_NO_SPACE_BRACKET=\"{ port: $MONGOLAB_PORT}\"\n" +
	"SINGLE_QUOTES_INSIDE_DOUBLE=\"single 'quotes' work inside double quotes\"\n" +
	"BACKTICKS_INSIDE_SINGLE='`backticks` work inside single quotes'\n" +
	"BACKTICKS_INSIDE_DOUBLE=\"`backticks` work inside double quotes\"\n" +
	"BACKTICKS=`backticks`\n" +
	"BACKTICKS_SPACED=`    backticks    `\n" +
	"DOUBLE_QUOTES_INSIDE_BACKTICKS=`double \"quotes\" work inside backticks`\n" +
	"SINGLE_QUOTES_INSIDE_BACKTICKS=`single 'quotes' work inside backticks`\n" +
	"DOUBLE_AND_SINGLE_QUOTES_INSIDE_BACKTICKS=`double \"quotes\" and single 'quotes' work inside backticks`\n" +
	"EXPAND_NEWLINES=\"expand\\nnew\\nlines\"\n" +
	"DONT_EXPAND_UNQUOTED=dontexpand\\nnewlines\n" +
	"DONT_EXPAND_SQUOTED='dontexpand\\nnewlines'\n" +
	"# COMMENTS=work\n" +
	"INLINE_COMMENTS=inline comments # work #very #well\n" +
	"INLINE_COMMENTS_SINGLE_QUOTES='inline comments outside of #singlequotes' # work\n" +
	"INLINE_COMMENTS_DOUBLE_QUOTES=\"inline comments outside of #doublequotes\" # work\n" +
	"INLINE_COMMENTS_BACKTICKS=`inline comments outside of #backticks` # work\n" +
	"INLINE_COMMENTS_SPACE=inline comments start with a#number sign. no space required.\n" +
	"EQUAL_SIGNS=equals==\n" +
	"RETAIN_INNER_QUOTES={\"foo\": \"bar\"}\n" +
	"RETAIN_INNER_QUOTES_AS_STRING='{\"foo\": \"bar\"}'\n" +
	"RETAIN_INNER_QUOTES_AS_BACKTICKS=`{\"foo\": \"bar's\"}`\n" +
	"TRIM_SPACE_FROM_UNQUOTED=    some spaced out string\n" +
	"USERNAME=therealnerdybeast@example.tld\n" +
	"    SPACED_KEY = parsed\n" +
	"export EXPORTED=yes\n" +
	"COLON: style\n" +
	"MULTI_DOUBLE_QUOTED=\"THIS\nIS\nA\nMULTILINE\nSTRING\"\n" +
	"MULTI_SINGLE_QUOTED='THIS\nIS\nA\nMULTILINE\nSTRING'\n"

func TestParseDotenvFixture(t *testing.T) {
	want := map[string]string{
		"BASIC":                                     "basic",
		"AFTER_LINE":                                "after_line",
		"EMPTY":                                     "",
		"EMPTY_SINGLE_QUOTES":                       "",
		"EMPTY_DOUBLE_QUOTES":                       "",
		"EMPTY_BACKTICKS":                           "",
		"SINGLE_QUOTES":                             "single_quotes",
		"SINGLE_QUOTES_SPACED":                      "    single quotes    ",
		"DOUBLE_QUOTES":                             "double_quotes",
		"DOUBLE_QUOTES_SPACED":                      "    double quotes    ",
		"DOUBLE_QUOTES_INSIDE_SINGLE":               `double "quotes" work inside single quotes`,
		"DOUBLE_QUOTES_WITH_NO_SPACE_BRACKET":       "{ port: $MONGOLAB_PORT}",
		"SINGLE_QUOTES_INSIDE_DOUBLE":               "single 'quotes' work inside double quotes",
		"BACKTICKS_INSIDE_SINGLE":                   "`backticks` work inside single quotes",
		"BACKTICKS_INSIDE_DOUBLE":                   "`backticks` work inside double quotes",
		"BACKTICKS":                                 "backticks",
		"BACKTICKS_SPACED":                          "    backticks    ",
		"DOUBLE_QUOTES_INSIDE_BACKTICKS":            `double "quotes" work inside backticks`,
		"SINGLE_QUOTES_INSIDE_BACKTICKS":            "single 'quotes' work inside backticks",
		"DOUBLE_AND_SINGLE_QUOTES_INSIDE_BACKTICKS": `double "quotes" and single 'quotes' work inside backticks`,
		"EXPAND_NEWLINES":                           "expand\nnew\nlines",
		"DONT_EXPAND_UNQUOTED":                      `dontexpand\nnewlines`,
		"DONT_EXPAND_SQUOTED":                       `dontexpand\nnewlines`,
		"INLINE_COMMENTS":                           "inline comments",
		"INLINE_COMMENTS_SINGLE_QUOTES":             "inline comments outside of #singlequotes",
		"INLINE_COMMENTS_DOUBLE_QUOTES":             "inline comments outside of #doublequotes",
		"INLINE_COMMENTS_BACKTICKS":                 "inline comments outside of #backticks",
		"INLINE_COMMENTS_SPACE":                     "inline comments start with a",
		"EQUAL_SIGNS":                               "equals==",
		"RETAIN_INNER_QUOTES":                       `{"foo": "bar"}`,
		"RETAIN_INNER_QUOTES_AS_STRING":             `{"foo": "bar"}`,
		"RETAIN_INNER_QUOTES_AS_BACKTICKS":          `{"foo": "bar's"}`,
		"TRIM_SPACE_FROM_UNQUOTED":                  "some spaced out string",
		"USERNAME":                                  "therealnerdybeast@example.tld",
		"SPACED_KEY":                                "parsed",
		"EXPORTED":                                  "yes",
		"COLON":                                     "style",
		"MULTI_DOUBLE_QUOTED":                       "THIS\nIS\nA\nMULTILINE\nSTRING",
		"MULTI_SINGLE_QUOTED":                       "THIS\nIS\nA\nMULTILINE\nSTRING",
	}
	got := ParseDotenv(dotenvFixture)
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["COMMENTS"]; ok {
		t.Error("commented line was parsed")
	}
	if len(got) != len(want) {
		t.Errorf("parsed %d keys, want %d", len(got), len(want))
	}
}

func TestParseDotenvLineEndings(t *testing.T) {
	want := map[string]string{"SERVER": "localhost", "PASSWORD": "password", "DB": "tests"}
	for _, src := range []string{
		"SERVER=localhost\rPASSWORD=password\rDB=tests\r",
		"SERVER=localhost\nPASSWORD=password\nDB=tests\n",
		"SERVER=localhost\r\nPASSWORD=password\r\nDB=tests\r\n",
	} {
		if got := ParseDotenv(src); !maps.Equal(got, want) {
			t.Errorf("%q => %v", src, got)
		}
	}
}

func TestSerializeRoundTrip(t *testing.T) {
	env := map[string]string{
		"PLAIN":         "value",
		"EMPTY":         "",
		"HASH":          "a#b",
		"NEWLINE":       "line1\nline2",
		"SPACES":        "  padded  ",
		"DQ":            `say "hi"`,
		"LEADING_DQ":    `"quoted"`,
		"LEADING_SQ":    `'quoted'`,
		"BACKSLASH_N":   `literal \n stays`,
		"BACKSLASH_DQ":  `a\nb "c"`,
		"MIXED":         `it's "x"`,
		"ALL_BUT_TICK":  "it's \"x\" #1",
		"CR":            "a\rb",
		"JSON":          `{"a":1}`,
		"URL":           "postgresql://u:p%40ss@host:5432/db?sslmode=disable",
		"REF":           "${{project.DATABASE_URL}}",
		"TAB_END":       "x\t",
		"EQUALS":        "a=b=c",
		"dotted.key-ok": "v",
	}
	out, err := SerializeDotenv(env)
	if err != nil {
		t.Fatal(err)
	}
	got := ParseDotenv(out)
	if !maps.Equal(got, env) {
		for k, v := range env {
			if got[k] != v {
				t.Errorf("%s: %q -> %q", k, v, got[k])
			}
		}
		t.Logf("serialized:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if !strings.HasPrefix(lines[0], "ALL_BUT_TICK=") {
		t.Errorf("keys not sorted: %s", lines[0])
	}
}

func TestSerializeRejectsUnrepresentable(t *testing.T) {
	for _, v := range []string{"'\"`\n", "#a'b\"c`d", "a'b\"c`d\n"} {
		if err := ValidateEnvValue(v); err == nil {
			t.Errorf("%q should be rejected", v)
		}
	}
	if err := ValidateEnvKey("BAD KEY"); err == nil {
		t.Error("key with space accepted")
	}
	if _, err := SerializeDotenv(map[string]string{"A": "'\"`"}); err == nil {
		t.Error("serializer accepted an unrepresentable value")
	}
}

func TestUnescapedInterpolation(t *testing.T) {
	cases := map[string]bool{
		"${{project.X}}": false,
		"${HOME}/x":      true,
		"plain $ sign":   false,
		"trailing ${":    true,
		"${{X}} ${Y}":    true,
	}
	for v, want := range cases {
		if UnescapedInterpolation(v) != want {
			t.Errorf("%q: want %v", v, want)
		}
	}
}

func TestIsUndecryptable(t *testing.T) {
	if !IsUndecryptable("enc:v1:abc:def") || IsUndecryptable("A=enc") {
		t.Fatal("ciphertext detection is wrong")
	}
}
