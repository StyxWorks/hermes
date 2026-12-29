package headerrule

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// forbidden is every rejected name, in mixed case.
var forbidden = []string{
	"hOST", "content-LENGTH", "Transfer-encoding", "TRAILER",
	"connection", "keep-ALIVE", "Te", "tE", "UPGRADE", "proxy-CONNECTION",
	"Proxy-authenticate", "PROXY-AUTHORIZATION",
	"EXPECT", "accept-ENCODING", "content-Encoding",
	"METADATA", "metadata-FLAVOR", "X-GOOGLE-metadata-request",
	"x-AWS-ec2-metadata-token", "X-Aws-Ec2-Metadata-Token-TTL-Seconds",
	"x-aliyun-ECS-metadata-token", "X-Aliyun-Ecs-Metadata-Token-Ttl-SECONDS",
	"metadata-TOKEN", "Metadata-Token-Expiry-SECONDS", "x-IDENTITY-header",
}

func TestCheckRejectsForbiddenNames(t *testing.T) {
	for _, name := range forbidden {
		_, _, err := Check(name, "v")
		if err == nil || err.Error() != "header is not allowed" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestCheckRejectsBadNames(t *testing.T) {
	for _, name := range []string{
		"", " ", "X Key", " X-Key", "X-Key ", "X:Key", ":authority", "X-Key\r", "X-Key\nInjected",
		"X-Key\x00", "X-Ké", "X-Key\x7f", "X(Key)", "X/Key", `X"Key`, "X@Key", "X,Key",
	} {
		_, _, err := Check(name, "v")
		if err == nil || err.Error() != "header name is invalid" {
			t.Errorf("%q: err = %v", name, err)
		}
	}
}

func TestCheckRejectsBadValues(t *testing.T) {
	cases := map[string]string{
		"":             "header value is empty",
		"   ":          "header value is empty",
		"\r\n\t":       "header value is empty",
		"a\rb":         "header value holds a control character",
		"a\nb":         "header value holds a control character",
		"a\r\nX-Y: z":  "header value holds a control character",
		"a\x00b":       "header value holds a control character",
		"\x00a":        "header value holds a control character",
		"a\x1fb":       "header value holds a control character",
		"a\x7fb":       "header value holds a control character",
		"a\x7f":        "header value holds a control character",
		"a\x01":        "header value holds a control character",
		"before\x1b[m": "header value holds a control character",
	}
	for value, want := range cases {
		_, _, err := Check("X-Key", value)
		if err == nil || err.Error() != want {
			t.Errorf("%q: err = %v, want %q", value, err, want)
		}
	}
}

func TestCheckCanonicalisesAndTrims(t *testing.T) {
	cases := []struct{ name, value, wantName, wantValue string }{
		{"x-API-KEY", "  token\r\n", "X-Api-Key", "token"},
		{"authorization", "\nBearer not-a-real-token ", "Authorization", "Bearer not-a-real-token"},
		{"cookie", "a=1; b=2", "Cookie", "a=1; b=2"},
		{"X-Key", "a\tb", "X-Key", "a\tb"},
		{"X-Key", "é", "X-Key", "é"},
		{"!#$%&'*+-.^_`|~09az", "v", "!#$%&'*+-.^_`|~09az", "v"},
	}
	for _, tc := range cases {
		name, value, err := Check(tc.name, tc.value)
		if err != nil || value != tc.wantValue || !strings.EqualFold(name, tc.wantName) {
			t.Errorf("Check(%q, %q) = %q, %q, %v", tc.name, tc.value, name, value, err)
		}
		if tc.name[0] != '!' && name != tc.wantName {
			t.Errorf("name = %q, want %q", name, tc.wantName)
		}
	}
}

// numbered returns n headers with distinct names.
func numbered(n int) map[string]string {
	headers := make(map[string]string, n)
	for i := range n {
		headers[fmt.Sprintf("X-Key-%02d", i)] = "v"
	}
	return headers
}

func TestCheckAll(t *testing.T) {
	input := map[string]string{"x-api-key": " k\n", "accept": "text/plain"}
	before := maps.Clone(input)
	got, err := CheckAll(input)
	want := map[string]string{"X-Api-Key": "k", "Accept": "text/plain"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
	if !maps.Equal(input, before) {
		t.Errorf("input was modified: %v", input)
	}
	for _, empty := range []map[string]string{nil, {}} {
		if got, err := CheckAll(empty); err != nil || len(got) != 0 {
			t.Errorf("empty: got %v, %v", got, err)
		}
	}
}

func TestCheckAllLimits(t *testing.T) {
	// The name is 5 bytes, so these are at and just past 8192 in total.
	atSize := strings.Repeat("a", 8192-5)
	cases := map[string]struct {
		headers map[string]string
		want    string
	}{
		"count at the limit":  {numbered(32), ""},
		"count past":          {numbered(33), "too many headers"},
		"size at the limit":   {map[string]string{"X-Key": atSize}, ""},
		"size past":           {map[string]string{"X-Key": atSize + "a"}, "headers are too large"},
		"size of several":     {map[string]string{"X-Key": atSize[:5000], "X-Two": atSize[:5000]}, "headers are too large"},
		"trimmed before size": {map[string]string{"X-Key": atSize + "\n"}, ""},
		"repeated by case":    {map[string]string{"X-Key": "a", "x-key": "b"}, "header name is repeated"},
		"a bad header":        {map[string]string{"X-Key": "a", "Host": "b"}, "header is not allowed"},
		// The first bad name in sorted order is reported.
		"sorted order": {map[string]string{"Host": "a", "B c": "b"}, "header name is invalid"},
	}
	for name, tc := range cases {
		for range 5 {
			got, err := CheckAll(tc.headers)
			switch {
			case tc.want == "" && (err != nil || len(got) != len(tc.headers)):
				t.Errorf("%s: got %d headers, err = %v", name, len(got), err)
			case tc.want != "" && (err == nil || err.Error() != tc.want || got != nil):
				t.Errorf("%s: got %d headers, err = %v, want %q", name, len(got), err, tc.want)
			}
		}
	}
}

func TestErrorsNeverQuoteInput(t *testing.T) {
	const marker = "Mk1-secret"
	for _, headers := range []map[string]string{
		{marker + " x": "v"},
		{marker: ""},
		{marker: "a\n" + marker},
		{"Host": marker},
		{marker: marker, strings.ToLower(marker): marker},
		{marker: strings.Repeat(marker, 1000)},
	} {
		_, err := CheckAll(headers)
		if err == nil || strings.Contains(strings.ToLower(err.Error()), "mk1") {
			t.Errorf("err = %v", err)
		}
	}
}
