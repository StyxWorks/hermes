package all

import (
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/internal/testguard"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/providers/internal/render"
)

// These pin the internal identifiers that released nested modules use. A host
// that updates the root module alone builds a released nested module against
// the new internals, so a changed signature would break that host's build.
//
// Every identifier here is additive-only, in signature and in the behaviour
// relied on: to change one, add a new identifier. A nested module must not use
// an identifier that is not listed; add it here, in a released root, first.
// The behaviour is covered by each package's own tests.
var (
	_ func(string, any) (string, error)           = render.Render
	_ func(string, string, string, string) string = render.SelectTemplate
	_ func(notify.Message) map[string]any         = render.TemplateData
	_ string                                      = render.MinimalTemplate
	_ string                                      = render.DetailedTemplate
	_ string                                      = render.DefaultUserAgent

	_ func(string, string, error) error              = regconfig.Invalid
	_ func(notify.Description, map[string]any) error = regconfig.CheckTypes
	_ func(notify.Description, map[string]any) error = regconfig.CheckFormerKeys
	_ func(map[string]any, string) string            = regconfig.StringField
	_ func(bool) []notify.Setting                    = regconfig.TemplateSettings

	// Used by nested modules' tests only.
	_ func(*testing.M) = testguard.Run
)
