package regconfig

import (
	"reflect"
	"testing"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/render"
)

// withoutHelp checks that every setting has help text and returns the settings
// with it cleared, so that the rest can be compared exactly.
func withoutHelp(t *testing.T, settings ...notify.Setting) []notify.Setting {
	t.Helper()
	for i := range settings {
		if settings[i].Help == "" {
			t.Errorf("%s has no help text", settings[i].Key)
		}
		settings[i].Help = ""
	}
	return settings
}

func TestTransportSetting(t *testing.T) {
	got := withoutHelp(t, TransportSetting())
	want := []notify.Setting{{
		Key:          "transport",
		Label:        "Transport",
		Type:         notify.InputObject,
		Required:     true,
		HostProvided: true,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
}

func TestTemplateSettings(t *testing.T) {
	for _, destination := range []bool{false, true} {
		got := withoutHelp(t, TemplateSettings(destination)...)
		want := []notify.Setting{
			{
				Key:         "template",
				Label:       "Template",
				Type:        notify.InputSelect,
				Advanced:    true,
				Destination: destination,
				Choices: []notify.Choice{
					{Value: "minimal", Label: "Minimal"},
					{Value: "detailed", Label: "Detailed"},
					{Value: "custom", Label: "Custom"},
				},
			},
			{
				Key:         "custom_template",
				Label:       "Custom template",
				Type:        notify.InputMultiline,
				Advanced:    true,
				Destination: destination,
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("destination=%v: got %#v\nwant %#v", destination, got, want)
		}
	}
}

// Each choice must be a selector that the template engine treats as described.
func TestTemplateSettings_ChoicesMatchTheEngine(t *testing.T) {
	want := map[string]string{"minimal": "MIN", "detailed": "DET", "custom": "OWN"}
	choices := TemplateSettings(false)[0].Choices
	if len(choices) != len(want) {
		t.Fatalf("got %d choices, want %d", len(choices), len(want))
	}
	for _, c := range choices {
		if got := render.SelectTemplate(c.Value, "OWN", "MIN", "DET"); got != want[c.Value] {
			t.Errorf("choice %q selects %q, want %q", c.Value, got, want[c.Value])
		}
	}
}

func TestTemplateSettings_ReturnsFreshValues(t *testing.T) {
	first := TemplateSettings(false)
	first[0].Choices[0].Value = "changed"
	first[1].Key = "changed"

	second := TemplateSettings(false)
	if second[0].Choices[0].Value != "minimal" || second[1].Key != "custom_template" {
		t.Errorf("settings are shared between calls: %#v", second)
	}
}
