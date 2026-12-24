package transport

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// secretsRequest has a URL, headers and body that hold none of secrets, so that
// only Request.Secrets can withhold an excerpt.
func secretsRequest(secrets ...string) Request {
	return Request{URL: "https://api.example.test/h", Secrets: secrets}
}

func TestSecretsWithholdTheExcerpt(t *testing.T) {
	long := secretsRequest("FAKE-Secret-Value")
	wantDropped(t, "alone", long, "FAKE-Secret-Value")
	wantDropped(t, "between letters", long, "badFAKE-Secret-Valuehere")
	wantDropped(t, "ignoring case", long, "bad fake-SECRET-value")
	wantDropped(t, "percent-encoded", long, "bad FAKE%2DSecret%2dValue")
	wantDropped(t, "percent-encoded beside a bad escape", long, "100% %zz FAKE%2DSecret-Value %4")
	wantShown(t, "part of the value", long, "bad FAKE-Secret")

	wantDropped(t, "eight characters between letters", secretsRequest("abcd1234"), "xxabcd1234yy")
	wantDropped(t, "second value", secretsRequest("first-secret", "second-secret"), "bad second-secret")
	wantDropped(t, "value as written", secretsRequest("se%63ret-value"), "bad se%63ret-value")
}

func TestSecretsShortValueNeedsABoundary(t *testing.T) {
	short := secretsRequest("ab1")
	for name, hint := range map[string]string{
		"alone":           "ab1",
		"at the start":    "ab1 is unknown",
		"at the end":      "unknown ab1",
		"after =":         "key=ab1",
		"between slashes": "no route /bot/ab1/send",
		"underscores":     "bad _ab1_",
		"ignoring case":   "bad AB1.",
		"percent-encoded": "key%3Dab1",
		"later match":     "cab1 is not ab1",
	} {
		wantDropped(t, name, short, hint)
	}
	for name, hint := range map[string]string{
		"letter before":          "the cab1 left",
		"letter after":           "ab1e bodied",
		"digit before":           "code 2ab1",
		"digit after":            "code ab12",
		"non-ASCII letter":       "éab1",
		"non-ASCII letter after": "ab1é",
		"non-ASCII digit":        "ab1\u0663",
	} {
		wantShown(t, name, short, hint)
	}

	// The second match starts inside the first.
	wantDropped(t, "overlapping match", secretsRequest("a-a"), "xa-a-a")
	// Seven characters are more than eight bytes.
	wantShown(t, "seven non-ASCII characters", secretsRequest("абвгдеж"), "xабвгдежx")
	wantDropped(t, "eight non-ASCII characters", secretsRequest("абвгдежз"), "xабвгдежзx")
}

func TestSecretsIgnoreEmptyStrings(t *testing.T) {
	wantShown(t, "empty value", secretsRequest(""), "chat not found")
	wantDropped(t, "empty value beside another", secretsRequest("", "ab1"), "bad ab1")
}

func TestSecretsReadTheWholeMessage(t *testing.T) {
	req := secretsRequest("FAKE-Secret-Value", "ab1")
	// Seven characters of the secret come before the cut at 100.
	wantDropped(t, "split by the cut", req, strings.Repeat("x", 93)+"FAKE-Secret-Value")
	wantDropped(t, "after the cut", req, strings.Repeat("x", 150)+" FAKE-Secret-Value")
	wantDropped(t, "encoded after the cut", req, strings.Repeat("x", 150)+" FAKE%2DSecret%2DValue")
	wantDropped(t, "short value after the cut", req, strings.Repeat("x", 150)+" ab1")

	// The cut ends the excerpt right after "ab1", but the message goes on with a
	// letter.
	start := strings.Repeat("y", 96) + " ab1"
	got := sendForHint(t, req, hintBody(t, "message", start+"cdef"))
	if want := statusOnly + ": " + start + "..."; got != want {
		t.Errorf("boundary beyond the cut: got %q, want %q", got, want)
	}
}

// Only Request.Secrets is compared with the whole message: the run check of what
// the request holds still reads the excerpt alone.
func TestSecretsLeaveTheRunCheckOnTheExcerpt(t *testing.T) {
	req := Request{URL: hintURL, Secrets: []string{"an-unrelated-secret"}}
	got := sendForHint(t, req, hintBody(t, "message", strings.Repeat("x", 93)+hintToken))
	want := statusOnly + ": " + strings.Repeat("x", 93) + hintToken[:7] + "..."
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The error of building the request can quote the URL, so it is not passed on.
func TestSendCreateRequestErrorIsFixed(t *testing.T) {
	// A nil context is the one way left to make building the request fail.
	var ctx context.Context
	_, err := newTestWrapper(WithURLValidator(passthroughValidator)).Send(ctx, Request{URL: hintURL})
	if err == nil || err.Error() != "create outbound request failed" {
		t.Fatalf("got %v", err)
	}
	if errors.Unwrap(err) != nil {
		t.Errorf("unexpected wrapped error %v", errors.Unwrap(err))
	}
}

// Repeated pieces must not repeat the work of reading a large reply.
func TestDistinctSecrets(t *testing.T) {
	var secrets []string
	for range 1000 {
		secrets = append(secrets, "bb", "", "A", "a", "Bb")
	}
	if got, want := distinctSecrets(secrets), []string{"a", "bb"}; !slices.Equal(got, want) {
		t.Errorf("got %d values %.40q, want %q", len(got), got, want)
	}
	if got := distinctSecrets([]string{""}); len(got) != 0 {
		t.Errorf("empty values: got %q", got)
	}
}
