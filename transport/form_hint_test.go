package transport

import (
	neturl "net/url"
	"strconv"
	"strings"
	"testing"
)

const formType = "application/x-www-form-urlencoded"

// formRequest is a request carrying body as a form.
func formRequest(body string) Request {
	return Request{
		URL:     "https://api.example.test/h",
		Headers: map[string]string{"Content-Type": formType},
		Body:    []byte(body),
	}
}

func TestHintPlusIsReadAsSpace(t *testing.T) {
	req := secretsRequest("correct horse battery")
	wantDropped(t, "plus for space", req, "bad correct+horse+battery")
	wantDropped(t, "plus beside an escape", req, "bad correct+horse%20battery")
	wantDropped(t, "short secret", secretsRequest("a b"), "bad a+b here")

	literal := secretsRequest("tok+en+value1")
	wantDropped(t, "literal plus as written", literal, "bad tok+en+value1")
	wantDropped(t, "literal plus escaped", literal, "bad tok%2Ben%2Bvalue1")

	// Only the run comparison sees a part of a secret.
	header := Request{URL: req.URL, Headers: map[string]string{"Authorization": "Bearer se cr et"}}
	wantDropped(t, "run with plus", header, "bad se+cr+et")
}

func TestHintDroppedForFormBodyEchoes(t *testing.T) {
	const token = "tok+en/1=&x9"
	req := formRequest("message=disk+is+full&token=" + neturl.QueryEscape(token) +
		"&data=" + neturl.QueryEscape(`{"key":"nested-secret-value","list":["ab&cd123"]}`))

	wantDropped(t, "raw", req, "bad token "+token)
	wantDropped(t, "encoded", req, "bad token "+neturl.QueryEscape(token))
	wantDropped(t, "part", req, "bad token tok+en/1=")
	wantDropped(t, "word in JSON text", req, "unknown nested-secret-value")
	wantDropped(t, "JSON-escaped word", req, `unknown ab\u0026cd123`)
	wantDropped(t, "plain word", req, "unknown ab&cd123")
}

func TestHintFormPairsAndNumbers(t *testing.T) {
	wantDropped(t, "pair without a value", formRequest("a=1&zyxwvutsrq"), "bad zyxwvutsrq")
	wantDropped(t, "top-level number", formRequest("account=1234567890"), "no account 1234567890")
	wantDropped(t, "word of a value", formRequest("note=use+abcdefgh12345678+now"), "bad abcdefgh12345678")
	// Every word is short, so only the value as sent can match.
	wantDropped(t, "value as sent", formRequest("note=my+pw+ab12"), "bad my+pw+ab12")
	// A top-level value echoed as encoding/json writes it.
	req := formRequest("token=" + neturl.QueryEscape(`pa"ss"wo"rd"1`))
	wantDropped(t, "JSON-escaped value", req, `bad pa\"ss\"wo\"rd\"1`)
}

func TestHintKeptForOrdinaryFormText(t *testing.T) {
	req := formRequest("recipient_name=bob&message=the+disk+request+failed&short=abc1234&data=" +
		neturl.QueryEscape(`{"service name":"db"}`))
	wantShown(t, "field name", req, "missing recipient_name")
	wantShown(t, "JSON key", req, "missing service name")
	wantShown(t, "seven characters", req, "no such abc1234")
	wantShown(t, "unrelated", req, "Bad Request: chat not found")
	wantShown(t, "prose overlap", req, "request failed")
}

func TestHintFormContentType(t *testing.T) {
	const body = "token=abcdefgh12345678"
	for name, value := range map[string]string{
		"plain":               formType,
		"parameters":          formType + "; charset=utf-8",
		"other case":          "Application/X-WWW-Form-URLEncoded",
		"malformed parameter": formType + " ; charset",
	} {
		req := formRequest(body)
		req.Headers = map[string]string{"content-type": value}
		wantDropped(t, name+" in Headers", req, "bad abcdefgh12345678")

		req.Headers = map[string]string{"Content-Type": "application/json"}
		req.CustomHeaders = map[string]string{"content-type": value}
		wantDropped(t, name+" in CustomHeaders", req, "bad abcdefgh12345678")
	}

	other := formRequest(body)
	other.Headers = map[string]string{"Content-Type": "text/plain"}
	wantShown(t, "another type", other, "bad abcdefgh12345678")
}

func TestHintFormBadEscapeAndManyPairs(t *testing.T) {
	var body strings.Builder
	body.WriteString("bad=100%+%zz&mixed=%zz%74oken-after-escape&")
	// A fixed count, well under MaxRequestBodyBytes.
	for i := range 10001 {
		body.WriteString("k=" + strconv.Itoa(i) + "&")
	}
	body.WriteString("last=abcdefgh12345678")
	req := formRequest(body.String())

	wantDropped(t, "beside a bad escape", req, "bad token-after-escape")
	wantDropped(t, "after many pairs", req, "bad abcdefgh12345678")
}

func TestHintJSONBodySentAsForm(t *testing.T) {
	req := formRequest(`{"a":"x&y","token":"abcdefgh12345678"}`)
	wantDropped(t, "JSON string word", req, "bad abcdefgh12345678")
}
