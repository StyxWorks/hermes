package secretparts

import (
	"slices"
	"testing"
)

// check compares the parts as a set: their order and repeats do not matter.
func check(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	slices.Sort(got)
	got = slices.Compact(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", name, got, want)
	}
}

func TestURL(t *testing.T) {
	check(t, "path and query", URL("https://host.example/aa/bb?k=cc&dd=ee"), "aa", "bb", "cc", "ee")
	check(t, "as written and decoded", URL("https://host.example/a%40b/c%2Fd?k=e%40f+g"),
		"a%40b", "a@b", "c%2Fd", "c/d", "e%40f+g", "e@f g")
	check(t, "pair without =", URL("https://host.example/?lone&k=v=w&empty="), "lone", "v=w")
	check(t, "route and option words", URL("https://host.example/api/Hook/HOOKS/webhook/webhooks/services/"+
		"send/message/messages/notify/v1/V23?a=yes&b=no&c=TRUE&d=false&e=v4"))
	check(t, "words that only look like them", URL("https://host.example/v/v1a/apis/nov"), "v", "v1a", "apis", "nov")
	check(t, "spaces around", URL("  https://host.example/aa  "), "aa")
	check(t, "no path", URL("https://host.example"))
	check(t, "not a URL", URL("://aa/bb"))
	check(t, "empty", URL(""))
}

func TestDiscordWebhook(t *testing.T) {
	const base = "https://discord.com/api"
	check(t, "token only", DiscordWebhook(base+"/webhooks/123/TOKEN"), "TOKEN")
	check(t, "suffix and query", DiscordWebhook(base+"/webhooks/123/TOKEN/slack?thread_id=456"), "TOKEN")
	check(t, "versioned", DiscordWebhook(base+"/v10/webhooks/123/TO%4BEN"), "TO%4BEN", "TOKEN")
	check(t, "ID not a number", DiscordWebhook(base+"/webhooks/abc/TOKEN"), "abc", "TOKEN")
	check(t, "no token", DiscordWebhook(base+"/webhooks/123/"), "123")
	check(t, "other shape", DiscordWebhook("https://discord.com/x/TOKEN?k=cc"), "x", "TOKEN", "cc")
	check(t, "not a URL", DiscordWebhook("://x"))
}

func TestLastSegment(t *testing.T) {
	check(t, "last", LastSegment("https://hooks.slack.com/services/T00/B00/TOKEN"), "TOKEN")
	check(t, "encoded", LastSegment("https://host.example/aa/T%4BN/"), "T%4BN", "TKN")
	check(t, "no path", LastSegment("https://host.example/"))
	check(t, "not a URL", LastSegment("://x"))
}

func TestApprise(t *testing.T) {
	check(t, "separators", Apprise("mailto://user:pass@host.example:25/aa?bb&cc=dd,ee"),
		"user", "pass", "host.example", "25", "aa", "bb", "dd", "ee")
	check(t, "parameter names left out", Apprise("tgram://bot/chat?to=who&user=me&flag&x=a:b"),
		"bot", "chat", "who", "me", "flag", "a", "b")
	check(t, "value ending in =", Apprise("x://h?token=Ab1="), "h", "Ab1")
	check(t, "value ending in ==", Apprise("x://h?pass=Secr3tX==&to=who"), "h", "Secr3tX", "who")
	check(t, "value containing =", Apprise("x://h?k=aa=bb=cc&j=dd"), "h", "aa", "bb", "cc", "dd")
	check(t, "value containing other separators", Apprise("x://h?k=aa:bb=cc@dd=ee,ff=?gg="),
		"h", "aa", "bb", "cc", "dd", "ee", "ff", "gg")
	check(t, "empty parameters", Apprise("x://h?&&to=who&=vv"), "h", "who", "vv")
	check(t, "= before the query", Apprise("x://aa=bb/cc"), "aa", "bb", "cc")
	check(t, "as written and decoded", Apprise("x://p%40q/r+s"), "p%40q", "p@q", "r+s")
	check(t, "bad escape", Apprise("x://p%zz"), "p%zz")
	check(t, "not parsed as a URL", Apprise("x://[aa/b b/%"), "[aa", "b b", "%")
	check(t, "route and option words", Apprise("json://api/webhook/v2?x=yes&y=notify"))
	check(t, "no scheme", Apprise(" aa/bb "), "aa", "bb")
	check(t, "empty", Apprise(""))
}
