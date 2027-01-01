// Package all blank-imports every provider package shipped in this module,
// registering all of them into the root notify package's registry as a
// side effect. Import this package for its side effects only —
//
//	import _ "github.com/styxworks/hermes/providers/all"
//
// — when you want every built-in provider type available to notify.New
// without importing each provider package individually. This is the
// closest equivalent Go offers to true runtime auto-discovery: Go has no
// mechanism to discover and load packages that were not compiled into the
// binary, so *some* single import is unavoidable — providers/all exists so
// that import is exactly one line, added once, rather than one line per
// provider that must be kept in sync by hand as the provider list grows.
//
// Tradeoff: importing this package links every provider package's
// transitive dependencies into your binary, even ones you never configure.
// A consumer that wants tighter control over what's linked should
// hand-pick individual provider imports instead (e.g.
// import _ "github.com/styxworks/hermes/providers/discord") —
// both styles are equally supported by the registry; neither requires a
// different notify.Register/New API.
package all

import (
	_ "github.com/styxworks/hermes/providers/apprise"
	_ "github.com/styxworks/hermes/providers/discord"
	_ "github.com/styxworks/hermes/providers/email"
	_ "github.com/styxworks/hermes/providers/gotify"
	_ "github.com/styxworks/hermes/providers/matrix"
	_ "github.com/styxworks/hermes/providers/notifiarr"
	_ "github.com/styxworks/hermes/providers/ntfy"
	_ "github.com/styxworks/hermes/providers/pinglet"
	_ "github.com/styxworks/hermes/providers/pushover"
	_ "github.com/styxworks/hermes/providers/slack"
	_ "github.com/styxworks/hermes/providers/telegram"
	_ "github.com/styxworks/hermes/providers/trigv"
	_ "github.com/styxworks/hermes/providers/twilio"
	_ "github.com/styxworks/hermes/providers/webhook"
	_ "github.com/styxworks/hermes/providers/webpush"
	_ "github.com/styxworks/hermes/providers/zulip"
)
